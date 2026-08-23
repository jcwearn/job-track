// Command job-track is the job search tracker: one binary serving the web UI
// over a Postgres database.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jcwearn/job-track/internal/config"
	"github.com/jcwearn/job-track/internal/seed"
	"github.com/jcwearn/job-track/internal/store"
	"github.com/jcwearn/job-track/internal/web"
)

func main() {
	// migrate-only exists so the deployment can run migrations from an init
	// container. One replica running them at startup would work today, but it
	// stops working silently the first time replicas goes to 2.
	migrateOnly := flag.Bool("migrate", false, "apply migrations and exit")
	seedFile := flag.String("seed", "", "import leads from a JSON file and exit")
	flag.Parse()

	if err := run(*migrateOnly, *seedFile); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run(migrateOnly bool, seedFile string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)

	// Signals are wired up before anything slow so that a Ctrl-C during a
	// database connect is honoured rather than ignored until it times out.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if migrateOnly {
		// Generous, because this waits for the database as well as migrating
		// it. On a first deployment the operator has a volume to provision and
		// an initdb to run before anything is listening, which took most of a
		// minute the first time this shipped.
		migrateCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		if err := store.Migrate(migrateCtx, cfg.DatabaseURL); err != nil {
			return err
		}
		log.Info("migrations applied")
		return nil
	}

	// Also generous, and for the same reason: the web process starts alongside
	// its database, not after it.
	connectCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	db, err := store.New(connectCtx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	if seedFile != "" {
		res, err := seed.Apply(ctx, db, seedFile, log)
		if err != nil {
			return err
		}
		log.Info("seed applied",
			"leads_created", res.LeadsCreated,
			"leads_skipped", res.LeadsSkipped,
			"tasks_created", res.TasksCreated,
			"tasks_skipped", res.TasksSkipped)
		return nil
	}

	srv := &http.Server{
		Addr:    cfg.Addr,
		Handler: web.New(web.Options{Store: db, Logger: log}).Routes(),
		// A generous read timeout and a short header timeout: the bodies here
		// are small forms, but a slow client should not hold a connection open
		// indefinitely before sending its request line.
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancelShutdown()
	return srv.Shutdown(shutdownCtx)
}
