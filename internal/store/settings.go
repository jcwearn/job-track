package store

import (
	"context"

	"github.com/jcwearn/job-track/internal/track"
)

const settingsColumns = `
	comp_floor, currency, preferred_cities, remote_ok, exclude_distant_onsite,
	exclude_titles, preferred_stack, updated_at`

// Criteria returns the single settings row.
//
// The row is created by the migration and never deleted, so this cannot
// legitimately return ErrNotFound -- a missing row means someone has been in
// the database by hand.
func (s *Store) Criteria(ctx context.Context) (track.Criteria, error) {
	var (
		c     track.Criteria
		floor *int32
	)
	err := s.pool.QueryRow(ctx, `SELECT`+settingsColumns+` FROM settings WHERE id`).
		Scan(&floor, &c.Currency, &c.PreferredCities, &c.RemoteOK,
			&c.ExcludeDistantOnsite, &c.ExcludeTitles, &c.PreferredStack, &c.UpdatedAt)
	if err != nil {
		return track.Criteria{}, wrapErr(err)
	}
	if floor != nil {
		v := int(*floor)
		c.CompFloor = &v
	}
	return c, nil
}

// SaveCriteria overwrites the settings row.
func (s *Store) SaveCriteria(ctx context.Context, c track.Criteria) (track.Criteria, error) {
	if c.Currency == "" {
		c.Currency = "USD"
	}

	const q = `
		UPDATE settings SET
			comp_floor = $1, currency = $2, preferred_cities = $3, remote_ok = $4,
			exclude_distant_onsite = $5, exclude_titles = $6, preferred_stack = $7,
			updated_at = now()
		WHERE id`

	_, err := s.pool.Exec(ctx, q, c.CompFloor, c.Currency,
		nonNilSlice(c.PreferredCities), c.RemoteOK, c.ExcludeDistantOnsite,
		nonNilSlice(c.ExcludeTitles), nonNilSlice(c.PreferredStack))
	if err != nil {
		return track.Criteria{}, wrapErr(err)
	}
	return s.Criteria(ctx)
}
