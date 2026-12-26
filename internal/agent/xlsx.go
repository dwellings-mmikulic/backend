package agent

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	sharedStringsPath = "xl/sharedStrings.xml"
	firstSheetPath    = "xl/worksheets/sheet1.xml"
	firstColumn       = "A"
	cellTypeShared    = "s"
	cellTypeInline    = "inlineStr"
	// maxSheetBytes bounds how much of one unzipped part is read, so a small
	// upload cannot expand into a huge document.
	maxSheetBytes = 32 << 20
)

// errNotSpreadsheet means the upload is not an .xlsx workbook.
var errNotSpreadsheet = errors.New("the file is not an .xlsx spreadsheet")

type sharedStrings struct {
	Items []richText `xml:"si"`
}

// richText is a string stored whole (t) or in formatted runs (r/t).
type richText struct {
	Text string   `xml:"t"`
	Runs []string `xml:"r>t"`
}

func (text richText) String() string {
	return text.Text + strings.Join(text.Runs, "")
}

type sheet struct {
	Rows []sheetRow `xml:"sheetData>row"`
}

type sheetRow struct {
	Cells []sheetCell `xml:"c"`
}

type sheetCell struct {
	Reference string   `xml:"r,attr"`
	Type      string   `xml:"t,attr"`
	Value     string   `xml:"v"`
	Inline    richText `xml:"is"`
}

// firstColumnValues returns the non-empty values of column A of the first
// sheet of an .xlsx workbook, top to bottom.
func firstColumnValues(workbook []byte) ([]string, error) {
	archive, err := zip.NewReader(bytes.NewReader(workbook), int64(len(workbook)))
	if err != nil {
		return nil, errNotSpreadsheet
	}
	var shared sharedStrings
	if err := readPart(archive, sharedStringsPath, &shared); err != nil && !errors.Is(err, errNotSpreadsheet) {
		return nil, err
	}
	var first sheet
	if err := readPart(archive, firstSheetPath, &first); err != nil {
		return nil, err
	}
	var values []string
	for _, row := range first.Rows {
		for _, cell := range row.Cells {
			if strings.TrimRight(cell.Reference, "0123456789") != firstColumn {
				continue
			}
			value := strings.TrimSpace(cellText(cell, shared))
			if value != "" {
				values = append(values, value)
			}
		}
	}
	return values, nil
}

// cellText resolves a cell to its text: shared strings are stored by index.
func cellText(cell sheetCell, shared sharedStrings) string {
	switch cell.Type {
	case cellTypeShared:
		index, err := strconv.Atoi(cell.Value)
		if err != nil || index < 0 || index >= len(shared.Items) {
			return ""
		}
		return shared.Items[index].String()
	case cellTypeInline:
		return cell.Inline.String()
	default:
		return cell.Value
	}
}

// readPart decodes one XML part of the workbook; a missing part is
// errNotSpreadsheet.
func readPart(archive *zip.Reader, path string, into any) error {
	part, err := archive.Open(path)
	if err != nil {
		return errNotSpreadsheet
	}
	defer part.Close()
	if err := xml.NewDecoder(io.LimitReader(part, maxSheetBytes)).Decode(into); err != nil {
		return fmt.Errorf("%w: %s is unreadable", errNotSpreadsheet, path)
	}
	return nil
}
