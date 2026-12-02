// Package store owns the Postgres pool and the embedded schema migrations. All
// tables live in the blazebot schema.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"time"

	_ "github.com/lib/pq" // registers the postgres driver

	"libs/go/blazebot/config"
)

// Schema is the Postgres schema holding every blazebot table. Connections from
// Open have it as their search_path.
const Schema = "blazebot"

// Open connects to cfg.DatabaseURL and verifies the connection. Each
// connection attempt is limited to ten seconds unless the URL sets
// connect_timeout.
func Open(ctx context.Context, cfg config.App) (*sql.DB, error) {
	dsn, err := withDefaults(cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return db, nil
}

func withDefaults(dsn string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		// url.Parse errors quote the input, which holds the password.
		return "", errors.New("database URL is not a valid postgres:// DSN")
	}
	q := u.Query()
	q.Set("search_path", Schema)
	// The driver's handshake ignores context cancellation; only this bounds it.
	if !q.Has("connect_timeout") {
		q.Set("connect_timeout", "10")
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
