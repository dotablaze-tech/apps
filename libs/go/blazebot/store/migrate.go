package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

var migrationName = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.sql$`)

// Serialises migration runs across processes; the value only has to be unique
// among advisory locks taken in this database.
const migrationLock int64 = 0x626c617a65 // "blaze"

type migration struct {
	version string // filename without .sql
	sql     string
}

// Migrate applies every embedded migration that schema_migrations does not yet
// record, in filename order, each in its own transaction. It is safe to call
// on every boot and from concurrent processes.
//
// A lower-numbered file can be applied after a higher-numbered one, so a
// migration may depend only on 0001 and on its own feature's earlier files.
func Migrate(ctx context.Context, db *sql.DB) error {
	all, err := loadMigrations(migrationFiles)
	if err != nil {
		return err
	}
	return apply(ctx, db, all)
}

func loadMigrations(fsys fs.FS) ([]migration, error) {
	// fs.Glob returns names in lexical order.
	paths, err := fs.Glob(fsys, "migrations/*.sql")
	if err != nil {
		return nil, fmt.Errorf("list migrations: %w", err)
	}
	seen := map[string]string{}
	out := make([]migration, 0, len(paths))
	for _, p := range paths {
		name := path.Base(p)
		m := migrationName.FindStringSubmatch(name)
		if m == nil {
			return nil, fmt.Errorf("migration %q: name must look like 0002_audit.sql", name)
		}
		if other, dup := seen[m[1]]; dup {
			return nil, fmt.Errorf("migrations %q and %q share number %s", other, name, m[1])
		}
		seen[m[1]] = name
		body, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", name, err)
		}
		out = append(out, migration{version: strings.TrimSuffix(name, ".sql"), sql: string(body)})
	}
	return out, nil
}

func pending(all []migration, applied map[string]bool) []migration {
	var out []migration
	for _, m := range all {
		if !applied[m.version] {
			out = append(out, m)
		}
	}
	return out
}

func apply(ctx context.Context, db *sql.DB, all []migration) (err error) {
	// The advisory lock belongs to a session, so everything runs on one conn.
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("migration connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", migrationLock); err != nil {
		return fmt.Errorf("migration lock: %w", err)
	}
	defer func() {
		// The conn returns to the pool, so a held lock would outlive this call.
		_, uerr := conn.ExecContext(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", migrationLock)
		if uerr != nil && err == nil {
			err = fmt.Errorf("migration unlock: %w", uerr)
		}
	}()

	applied, err := appliedVersions(ctx, conn)
	if err != nil {
		return err
	}
	for _, m := range pending(all, applied) {
		if err := applyOne(ctx, conn, m); err != nil {
			return fmt.Errorf("migration %s: %w", m.version, err)
		}
	}
	return nil
}

func appliedVersions(ctx context.Context, conn *sql.Conn) (map[string]bool, error) {
	applied := map[string]bool{}
	var tracked bool
	err := conn.QueryRowContext(ctx, "SELECT to_regclass('blazebot.schema_migrations') IS NOT NULL").Scan(&tracked)
	if err != nil {
		return nil, fmt.Errorf("check schema_migrations: %w", err)
	}
	if !tracked {
		return applied, nil
	}
	rows, err := conn.QueryContext(ctx, "SELECT version FROM blazebot.schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("read schema_migrations: %w", err)
		}
		applied[v] = true
	}
	return applied, rows.Err()
}

func applyOne(ctx context.Context, conn *sql.Conn, m migration) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// A no-op once the transaction has committed.
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO blazebot.schema_migrations (version) VALUES ($1)", m.version); err != nil {
		return err
	}
	return tx.Commit()
}
