package store_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// mustBeATestDatabase refuses to run against anything not obviously disposable.
//
// This is here because it already went wrong once: `make test-all` and
// `make dev` pointed at the same database, every test truncates, and a test run
// quietly deleted a real backlog and left the example fixtures in its place.
// The tests cannot tell whose data they are about to destroy, so the name has
// to say.
func mustBeATestDatabase(t *testing.T, dsn string) {
	t.Helper()

	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("JOBTRACK_TEST_DATABASE_URL is not a URL: %v", err)
	}
	name := strings.TrimPrefix(u.Path, "/")

	if !strings.HasSuffix(name, "_test") {
		t.Fatalf(
			"refusing to run: JOBTRACK_TEST_DATABASE_URL points at %q, and these tests "+
				"TRUNCATE every table before each one.\n"+
				"Name the database with a _test suffix, or use `make test-all`, which "+
				"points at jobtrack_test.", name)
	}
}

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
