package store

import (
	"context"
	"strings"

	"github.com/jcwearn/job-track/internal/track"
)

const settingsColumns = `
	comp_floor, currency, preferred_cities, remote_ok, exclude_distant_onsite,
	exclude_titles, preferred_stack, preferred_companies, updated_at`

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
			&c.ExcludeDistantOnsite, &c.ExcludeTitles, &c.PreferredStack,
			&c.PreferredCompanies, &c.UpdatedAt)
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
//
// Normalisation happens here rather than in the callers, because there are two
// of them -- the settings form and the config file -- and a currency that comes
// out "USD" when typed and "usd" when imported is the kind of difference that
// only surfaces much later, in a comparison that quietly never matches.
func (s *Store) SaveCriteria(ctx context.Context, c track.Criteria) (track.Criteria, error) {
	c.Currency = strings.ToUpper(strings.TrimSpace(c.Currency))
	if c.Currency == "" {
		c.Currency = "USD"
	}
	c.PreferredCities = cleanStrings(c.PreferredCities)
	c.ExcludeTitles = cleanStrings(c.ExcludeTitles)
	c.PreferredStack = cleanStrings(c.PreferredStack)
	c.PreferredCompanies = cleanStrings(c.PreferredCompanies)

	const q = `
		UPDATE settings SET
			comp_floor = $1, currency = $2, preferred_cities = $3, remote_ok = $4,
			exclude_distant_onsite = $5, exclude_titles = $6, preferred_stack = $7,
			preferred_companies = $8, updated_at = now()
		WHERE id`

	_, err := s.pool.Exec(ctx, q, c.CompFloor, c.Currency,
		nonNilSlice(c.PreferredCities), c.RemoteOK, c.ExcludeDistantOnsite,
		nonNilSlice(c.ExcludeTitles), nonNilSlice(c.PreferredStack),
		nonNilSlice(c.PreferredCompanies))
	if err != nil {
		return track.Criteria{}, wrapErr(err)
	}
	return s.Criteria(ctx)
}

// cleanStrings trims each entry and drops the empties, so a trailing comma in
// the form and a stray blank in a hand-edited config file both come out the
// same as neither.
func cleanStrings(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// SetGrade writes a grade and its reasons onto a lead.
func (s *Store) SetGrade(ctx context.Context, leadID, grade string, reasons []string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE lead SET grade = $2, grade_reasons = $3, updated_at = now() WHERE id = $1`,
		leadID, grade, nonNilSlice(reasons))
	return wrapErr(err)
}
