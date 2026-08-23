// Package store is the Postgres layer: a connection pool, the embedded
// migrations, and hand-written queries over them.
//
// The queries are written out rather than generated. There are a few dozen of
// them against five tables, and a code generator would add a build step, a
// codegen drift check in CI, and a second file to read for every query -- to
// save boilerplate that pgx's RowTo helpers already remove most of.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// ErrNotFound is returned when a lookup by ID matches no row.
var ErrNotFound = errors.New("not found")

// ErrDuplicate is returned when a write violates a unique index -- most often
// a lead for a company and title that is already tracked.
var ErrDuplicate = errors.New("already exists")

// Store owns the connection pool.
type Store struct {
	pool *pgxpool.Pool
}

// New opens a pool against dsn and waits until it can be reached.
//
// It does not migrate. Migration is a separate call because the deployment runs
// it from an init container while the web process runs this, and conflating the
// two is how two replicas race each other through the same migration.
//
// The wait is the point. This process starts alongside its database rather than
// after it -- on a fresh deployment the operator is still provisioning a volume
// and running initdb -- and there is nothing listening for the first half
// minute. Giving up on the first refused connection turns an ordinary cold
// start into a crash-loop.
func New(ctx context.Context, dsn string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse dsn: %w", err)
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open pool: %w", err)
	}

	if err := waitFor(ctx, "database", pool.Ping); err != nil {
		pool.Close()
		return nil, err
	}

	return &Store{pool: pool}, nil
}

// retryInterval is how long to wait between attempts. Fixed rather than
// exponential: the thing being waited on takes tens of seconds and then becomes
// available all at once, so backing off only adds latency to the success case.
const retryInterval = time.Second

// waitFor retries fn until it succeeds or ctx is done.
//
// The error it returns on timeout wraps both the deadline and the last failure,
// because "connection refused" and "password authentication failed" want
// completely different fixes and only one of them is worth waiting through.
// Wrapping both keeps errors.Is working for either.
func waitFor(ctx context.Context, what string, fn func(context.Context) error) error {
	var last error
	for attempt := 1; ; attempt++ {
		err := fn(ctx)
		if err == nil {
			if attempt > 1 {
				slog.Info("connected", "target", what, "attempts", attempt)
			}
			return nil
		}
		last = err

		// ctx.Err() rather than the returned error: a failure caused by the
		// deadline expiring mid-attempt should stop here, not sleep and retry.
		if ctx.Err() != nil {
			return fmt.Errorf("waiting for %s: %w (last error: %w)", what, ctx.Err(), last)
		}

		slog.Debug("waiting", "target", what, "attempt", attempt, "error", err)

		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for %s: %w (last error: %w)", what, ctx.Err(), last)
		case <-time.After(retryInterval):
		}
	}
}

// Close releases the pool.
func (s *Store) Close() { s.pool.Close() }

// Migrate applies every pending migration.
//
// goose wants a database/sql handle, so this opens one through pgx's stdlib
// shim and closes it again rather than holding a second pool for the lifetime
// of the process.
func Migrate(ctx context.Context, dsn string) error {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("parse dsn: %w", err)
	}

	db := stdlib.OpenDB(*cfg)
	// Close failing here would mean a connection that could not be returned,
	// after the migrations have already committed. Nothing useful to do with
	// it, and reporting it would mask the migration's own error.
	defer func() { _ = db.Close() }()

	// Same wait as New, and for the same reason: the init container that runs
	// this starts at the same moment as the database it migrates.
	if err := waitFor(ctx, "database", db.PingContext); err != nil {
		return err
	}

	goose.SetBaseFS(migrationsFS)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("set dialect: %w", err)
	}

	if err := goose.UpContext(ctx, db, "migrations"); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// Health reports whether the database answers.
func (s *Store) Health(ctx context.Context) error { return s.pool.Ping(ctx) }

// wrapErr turns the two Postgres conditions the handlers care about into
// sentinel errors, and leaves everything else alone.
func wrapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	var pgErr *pgconn.PgError
	// 23505 is unique_violation. It is the only constraint code this program
	// can say anything useful to a user about; a CHECK failure means the
	// handler let through something it should have rejected, and that is a bug
	// rather than a message.
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrDuplicate
	}
	return err
}
