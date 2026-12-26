package property

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// syndicationColumns are what a partner's MRSS feed needs per listing.
const syndicationColumns = `id, zpid, COALESCE(sale_price,0), address, COALESCE(city,''),
       COALESCE(state,''), COALESCE(zip,''), COALESCE(bedrooms,0),
       COALESCE(bathrooms,0), COALESCE(home_size_sqft,0), property_type,
       description, COALESCE(detail_url,''), image_urls, COALESCE(video_url,''),
       COALESCE(video_duration_secs,0), video_rendered_at, created_at`

// addressPrefixCondition matches addresses that start with $1 as a range on
// idx_properties_address_lower: from the prefix up to the prefix followed by
// the highest code point. Unlike LIKE with a parameter it uses the index
// under a prepared statement, and the typed text is never a pattern.
const addressPrefixCondition = "lower(address) ~>=~ $1 AND lower(address) ~<~ ($1 || chr(1114111))"

// ListSyndication returns the newest published listings matching the filter,
// with the fields a partner feed carries. It reads f.Limit rows and ignores
// the filter's sort and cursor.
func (r *Repository) ListSyndication(ctx context.Context, f Filter) ([]Property, error) {
	where, args := buildWhere(f, false)
	query := "SELECT " + syndicationColumns + " FROM properties" + where +
		" ORDER BY " + orderBy[SortNewest] + fmt.Sprintf(" LIMIT %d", f.Limit)
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list syndication: %w", err)
	}
	listings, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Property, error) {
		var listing Property
		err := row.Scan(
			&listing.ID, &listing.ZPID, &listing.SalePrice, &listing.Address, &listing.City,
			&listing.State, &listing.Zip, &listing.Bedrooms, &listing.Bathrooms,
			&listing.HomeSizeSqft, &listing.PropertyType, &listing.Description,
			&listing.DetailURL, &listing.ImageURLs, &listing.VideoURL,
			&listing.VideoDurationSecs, &listing.VideoRenderedAt, &listing.CreatedAt,
		)
		listing.VideoStatus = VideoReady
		return listing, err
	})
	if err != nil {
		return nil, fmt.Errorf("list syndication: %w", err)
	}
	return listings, nil
}

// SearchByAddress returns up to limit published listings whose street
// address starts with street, ignoring case; a non-empty zip narrows it to
// that ZIP code.
func (r *Repository) SearchByAddress(ctx context.Context, street, zip string, limit int) ([]Property, error) {
	return r.listByAddress(ctx, addressPrefixCondition, strings.ToLower(street), zip, limit)
}

// FindByAddress returns up to limit published listings whose street address
// is exactly street, ignoring case; a non-empty zip narrows it to that ZIP
// code.
func (r *Repository) FindByAddress(ctx context.Context, street, zip string, limit int) ([]Property, error) {
	return r.listByAddress(ctx, "lower(address) = $1", strings.ToLower(street), zip, limit)
}

func (r *Repository) listByAddress(ctx context.Context, addressCondition, addressValue, zip string, limit int) ([]Property, error) {
	query := "SELECT " + listColumns + " FROM properties WHERE " + publishedPredicate +
		" AND " + addressCondition + " AND ($2 = '' OR zip = $2) ORDER BY lower(address), id LIMIT $3"
	rows, err := r.pool.Query(ctx, query, addressValue, zip, limit)
	if err != nil {
		return nil, fmt.Errorf("list by address: %w", err)
	}
	return collectListRows(rows)
}

// ListByIDs returns the published listings among ids, newest first.
func (r *Repository) ListByIDs(ctx context.Context, ids []int64) ([]Property, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	query := "SELECT " + listColumns + " FROM properties WHERE " + publishedPredicate +
		" AND id = ANY($1) ORDER BY " + orderBy[SortNewest]
	rows, err := r.pool.Query(ctx, query, ids)
	if err != nil {
		return nil, fmt.Errorf("list by ids: %w", err)
	}
	return collectListRows(rows)
}

// collectListRows scans rows selected with listColumns.
func collectListRows(rows pgx.Rows) ([]Property, error) {
	listings, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Property, error) {
		var listing Property
		err := row.Scan(
			&listing.ID, &listing.ZPID, &listing.SalePrice, &listing.Address, &listing.City,
			&listing.State, &listing.Zip, &listing.Bedrooms, &listing.Bathrooms,
			&listing.HomeSizeSqft, &listing.PropertyType, &listing.ImageURLs,
			&listing.VideoURL, &listing.CreatedAt,
		)
		listing.VideoStatus = VideoReady
		return listing, err
	})
	if err != nil {
		return nil, fmt.Errorf("scan listings: %w", err)
	}
	return listings, nil
}
