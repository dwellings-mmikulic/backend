package property

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// syndicationColumns are what a partner's MRSS feed needs per listing.
const syndicationColumns = `id, zpid, COALESCE(sale_price,0), address, COALESCE(city,''),
       COALESCE(state,''), COALESCE(zip,''), COALESCE(bedrooms,0),
       COALESCE(bathrooms,0), COALESCE(home_size_sqft,0), property_type,
       description, COALESCE(detail_url,''), image_urls, COALESCE(video_url,''),
       COALESCE(video_duration_secs,0), video_rendered_at, created_at`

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
