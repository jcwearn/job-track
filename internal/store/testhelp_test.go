package store_test

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// truncate empties every table between tests.
//
// It opens its own short-lived connection rather than taking one from the
// store's pool, because the store deliberately exposes no way to run arbitrary
// SQL -- and a test helper is not a reason to widen the package's API.
func truncate(ctx context.Context, dsn string) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()

	// CASCADE covers activity and task; contact is listed because a lead's
	// contact_id is ON DELETE SET NULL rather than a cascade. `settings` is
	// deliberately NOT truncated -- it holds exactly one row, created by the
	// migration, and removing it would break every later test rather than
	// isolate anything.
	if _, err := conn.Exec(ctx, `TRUNCATE lead, contact RESTART IDENTITY CASCADE`); err != nil {
		return err
	}
	_, err = conn.Exec(ctx, `
		UPDATE settings SET comp_floor = NULL, currency = 'USD',
			preferred_cities = '{}', remote_ok = true, exclude_distant_onsite = true,
			exclude_titles = '{}', preferred_stack = '{}'`)
	return err
}
