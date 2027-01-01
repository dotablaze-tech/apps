package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"libs/go/meowbot/util"
	"net/url"
	"strings"
	"time"

	_ "github.com/lib/pq"
)

var DB *sql.DB

// connString returns the driver's connection string and, for error messages, a
// description of the same target without the credentials.
func connString(cfg util.AppConfig) (connStr, target string) {
	if cfg.DatabaseURL == "" {
		// Lets a developer run against a local database with no settings.
		return "postgres://default_user:default_password@127.0.0.1:5432/meowbot?sslmode=disable",
			`host "127.0.0.1", port "5432", database "meowbot"`
	}
	// Only the credentials are encoded. Host, port and name are read as written,
	// so settings that rely on that (a bracketed IPv6 host, an empty port,
	// options after the name) keep working.
	connStr = fmt.Sprintf(
		"postgres://%s@%s:%s/%s",
		url.UserPassword(cfg.DatabaseUser, cfg.DatabasePassword), cfg.DatabaseHost, cfg.DatabasePort, cfg.DatabaseName,
	)
	// The host and name settings can carry credentials too: "user:password@host"
	// and "name?password=value" both reach the driver.
	host := cfg.DatabaseHost[strings.LastIndex(cfg.DatabaseHost, "@")+1:]
	name, _, _ := strings.Cut(cfg.DatabaseName, "?")
	return connStr, fmt.Sprintf("host %q, port %q, database %q", host, cfg.DatabasePort, name)
}

// A URL parse error quotes the whole input, password included.
func withoutAddress(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}

// InitDB initializes the database connection and handles connection pooling and context management.
func InitDB(ctx context.Context) error {
	connStr, target := connString(util.Cfg)

	// Open the database connection
	var err error
	DB, err = sql.Open("postgres", connStr)
	if err != nil {
		return fmt.Errorf("failed to open DB connection (%s): %w", target, withoutAddress(err))
	}

	// Set connection pool options
	DB.SetMaxOpenConns(10)                  // Maximum number of open connections to the database
	DB.SetMaxIdleConns(5)                   // Maximum number of idle connections in the pool
	DB.SetConnMaxLifetime(30 * time.Minute) // Maximum amount of time a connection may be reused

	// Attempt to ping the database to ensure the connection is live
	if err := DB.PingContext(ctx); err != nil {
		return fmt.Errorf("failed to ping DB (%s): %w", target, withoutAddress(err))
	}

	// Connection is successful
	return nil
}

// CloseDB ensures that the DB connection is properly closed when the application shuts down.
func CloseDB() error {
	if DB != nil {
		if err := DB.Close(); err != nil {
			return fmt.Errorf("failed to close DB connection: %w", err)
		}
	}
	return nil
}
