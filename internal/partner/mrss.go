package partner

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dwellingtw/backend/internal/property"
)

const (
	mrssVersion     = "2.0"
	mediaNamespace  = "http://search.yahoo.com/mrss/"
	videoMimeType   = "video/mp4"
	videoMedium     = "video"
	channelTitle    = "Dwellings.TV listings"
	channelAbout    = "Homes for sale, one video per listing."
	thousandsGroup  = 3
	thousandsSep    = ","
	factsSeparator  = " · "
	decimalBaseTen  = 10
	bathroomsFormat = 'f'
)

// rss is an MRSS 2.0 document.
type rss struct {
	XMLName xml.Name `xml:"rss"`
	Version string   `xml:"version,attr"`
	Media   string   `xml:"xmlns:media,attr"`
	Channel channel  `xml:"channel"`
}

type channel struct {
	Title         string `xml:"title"`
	Link          string `xml:"link"`
	Description   string `xml:"description"`
	LastBuildDate string `xml:"lastBuildDate,omitempty"`
	Items         []item `xml:"item"`
}

type item struct {
	GUID        guid       `xml:"guid"`
	Title       string     `xml:"title"`
	Link        string     `xml:"link,omitempty"`
	Description string     `xml:"description"`
	PubDate     string     `xml:"pubDate"`
	Content     content    `xml:"media:content"`
	Thumbnail   *thumbnail `xml:"media:thumbnail"`
	Category    string     `xml:"media:category,omitempty"`
}

type guid struct {
	IsPermaLink bool   `xml:"isPermaLink,attr"`
	Value       string `xml:",chardata"`
}

type content struct {
	URL      string `xml:"url,attr"`
	Type     string `xml:"type,attr"`
	Medium   string `xml:"medium,attr"`
	Duration int    `xml:"duration,attr,omitempty"`
}

type thumbnail struct {
	URL string `xml:"url,attr"`
}

// buildFeed renders listings as an MRSS document; siteURL is the channel's link.
func buildFeed(listings []property.Property, siteURL string) ([]byte, error) {
	feed := rss{
		Version: mrssVersion,
		Media:   mediaNamespace,
		Channel: channel{Title: channelTitle, Link: siteURL, Description: channelAbout},
	}
	var newest time.Time
	for index := range listings {
		listing := &listings[index]
		published := publishedAt(listing)
		if published.After(newest) {
			newest = published
		}
		feed.Channel.Items = append(feed.Channel.Items, toItem(listing, published))
	}
	if !newest.IsZero() {
		feed.Channel.LastBuildDate = newest.UTC().Format(time.RFC1123Z)
	}
	body, err := xml.MarshalIndent(feed, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode mrss: %w", err)
	}
	return append([]byte(xml.Header), body...), nil
}

func toItem(listing *property.Property, published time.Time) item {
	entry := item{
		GUID:        guid{Value: listing.ZPID},
		Title:       fullAddress(listing),
		Link:        listing.DetailURL,
		Description: describe(listing),
		PubDate:     published.UTC().Format(time.RFC1123Z),
		Content: content{
			URL: listing.VideoURL, Type: videoMimeType, Medium: videoMedium,
			Duration: listing.VideoDurationSecs,
		},
	}
	if len(listing.ImageURLs) > 0 && listing.ImageURLs[0] != "" {
		entry.Thumbnail = &thumbnail{URL: listing.ImageURLs[0]}
	}
	if listing.PropertyType != nil {
		entry.Category = *listing.PropertyType
	}
	return entry
}

// publishedAt is when the listing's video was rendered, or when the listing
// was stored for rows without a render time.
func publishedAt(listing *property.Property) time.Time {
	if listing.VideoRenderedAt != nil {
		return *listing.VideoRenderedAt
	}
	return listing.CreatedAt
}

// fullAddress is "123 Main St, Katy, TX 77494", leaving out missing parts.
func fullAddress(listing *property.Property) string {
	stateAndZip := strings.TrimSpace(listing.State + " " + listing.Zip)
	var parts []string
	for _, part := range []string{listing.Address, listing.City, stateAndZip} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, ", ")
}

// describe is the facts line ("$450,000 · 3 bd · 2 ba · 1,800 sqft") followed
// by the listing's own description when it has one.
func describe(listing *property.Property) string {
	var facts []string
	if listing.SalePrice > 0 {
		facts = append(facts, "$"+groupThousands(listing.SalePrice))
	}
	if listing.Bedrooms > 0 {
		facts = append(facts, strconv.Itoa(listing.Bedrooms)+" bd")
	}
	if listing.Bathrooms > 0 {
		facts = append(facts, strconv.FormatFloat(listing.Bathrooms, bathroomsFormat, -1, 64)+" ba")
	}
	if listing.HomeSizeSqft > 0 {
		facts = append(facts, groupThousands(int64(listing.HomeSizeSqft))+" sqft")
	}
	text := strings.Join(facts, factsSeparator)
	if listing.Description != nil && *listing.Description != "" {
		text = strings.TrimSpace(text + "\n" + *listing.Description)
	}
	return text
}

// groupThousands formats 1234567 as "1,234,567".
func groupThousands(number int64) string {
	digits := strconv.FormatInt(number, decimalBaseTen)
	var groups []string
	for len(digits) > thousandsGroup {
		cut := len(digits) - thousandsGroup
		groups = append([]string{digits[cut:]}, groups...)
		digits = digits[:cut]
	}
	groups = append([]string{digits}, groups...)
	return strings.Join(groups, thousandsSep)
}
