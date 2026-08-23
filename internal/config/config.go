// Package config reads the environment.
//
// Two ways to spell the database connection are supported, because the two
// places this runs spell it differently. Locally it is one DATABASE_URL from
// compose. In the cluster, CloudNativePG hands over a secret with a username,
// a password and a database name as separate keys, and the host is a service
// name -- so assembling the DSN from parts avoids templating a URL into a
// manifest just to take it apart again.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
	"time"
)

// Config is the resolved environment.
type Config struct {
	Addr            string
	DatabaseURL     string
	LogLevel        slog.Level
	ShutdownTimeout time.Duration
}

// Load reads the environment and validates it.
func Load() (Config, error) {
	c := Config{
		Addr:            env("JOBTRACK_ADDR", ":8080"),
		LogLevel:        parseLevel(env("JOBTRACK_LOG_LEVEL", "info")),
		ShutdownTimeout: 10 * time.Second,
	}

	dsn, err := databaseURL()
	if err != nil {
		return Config{}, err
	}
	c.DatabaseURL = dsn

	return c, nil
}

func databaseURL() (string, error) {
	if v := strings.TrimSpace(os.Getenv("JOBTRACK_DATABASE_URL")); v != "" {
		return v, nil
	}

	host := env("JOBTRACK_DB_HOST", "")
	user := env("JOBTRACK_DB_USER", "")
	pass := env("JOBTRACK_DB_PASSWORD", "")
	name := env("JOBTRACK_DB_NAME", "")

	var missing []string
	for k, v := range map[string]string{
		"JOBTRACK_DB_HOST": host, "JOBTRACK_DB_USER": user,
		"JOBTRACK_DB_PASSWORD": pass, "JOBTRACK_DB_NAME": name,
	} {
		if v == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return "", fmt.Errorf(
			"database not configured: set JOBTRACK_DATABASE_URL, or all of JOBTRACK_DB_HOST, "+
				"JOBTRACK_DB_USER, JOBTRACK_DB_PASSWORD and JOBTRACK_DB_NAME (missing %d)",
			len(missing))
	}

	// url.UserPassword escapes the password, which matters: CloudNativePG
	// generates them and a literal '@' or '/' in one would otherwise produce a
	// DSN that parses into a different host.
	if p := env("JOBTRACK_DB_PORT", ""); p != "" {
		host = net.JoinHostPort(host, p)
	}

	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, pass),
		Host:     host,
		Path:     "/" + name,
		RawQuery: "sslmode=" + env("JOBTRACK_DB_SSLMODE", "prefer"),
	}
	return u.String(), nil
}

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// parseLevel maps a level name to slog's level, defaulting to info for anything
// unrecognised rather than failing to start over a typo in a log setting.
func parseLevel(s string) slog.Level {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	}
	return slog.LevelInfo
}
