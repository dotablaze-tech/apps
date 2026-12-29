package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
)

// fakeDB stands in for Postgres where no server is available. It knows only the
// statements the migration runner issues; anything else counts as the body of a
// migration. Writes made in a transaction are kept only if it commits.
type fakeDB struct {
	applied map[string]string // version to checksum, as committed
	ran     []string          // every migration body executed
	fails   string            // body that returns an error
	locked  bool

	tx map[string]string
}

func (f *fakeDB) Connect(context.Context) (driver.Conn, error) { return f, nil }
func (f *fakeDB) Driver() driver.Driver                        { return nil }
func (f *fakeDB) Prepare(string) (driver.Stmt, error)          { return nil, errors.New("unused") }
func (f *fakeDB) Close() error                                 { return nil }
func (f *fakeDB) Begin() (driver.Tx, error)                    { f.tx = map[string]string{}; return f, nil }
func (f *fakeDB) Rollback() error                              { f.tx = nil; return nil }

func (f *fakeDB) Commit() error {
	maps.Copy(f.applied, f.tx)
	f.tx = nil
	return nil
}

func (f *fakeDB) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch {
	case strings.Contains(query, "pg_advisory_lock"):
		f.locked = true
	case strings.Contains(query, "pg_advisory_unlock"):
		f.locked = false
	case strings.HasPrefix(query, "INSERT INTO blazebot.schema_migrations"):
		f.tx[args[0].Value.(string)] = args[1].Value.(string)
	default:
		if !f.locked || f.tx == nil {
			return nil, errors.New("migration ran outside the lock or a transaction")
		}
		f.ran = append(f.ran, query)
		if query == f.fails {
			return nil, errors.New("syntax error")
		}
	}
	return driver.ResultNoRows, nil
}

func (f *fakeDB) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "to_regclass") {
		return &fakeRows{cols: []string{"tracked"}, rows: [][]driver.Value{{len(f.applied) > 0}}}, nil
	}
	rows := &fakeRows{cols: []string{"version", "checksum"}}
	for v, sum := range f.applied {
		rows.rows = append(rows.rows, []driver.Value{v, sum})
	}
	return rows, nil
}

type fakeRows struct {
	cols []string
	rows [][]driver.Value
}

func (r *fakeRows) Columns() []string { return r.cols }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if len(r.rows) == 0 {
		return io.EOF
	}
	copy(dest, r.rows[0])
	r.rows = r.rows[1:]
	return nil
}

func openFake(t *testing.T, f *fakeDB) *sql.DB {
	t.Helper()
	if f.applied == nil {
		f.applied = map[string]string{}
	}
	db := sql.OpenDB(f)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

var steps = []migration{
	{version: "0001_a", sql: "a", checksum: "1"},
	{version: "0002_b", sql: "b", checksum: "2"},
	{version: "0003_c", sql: "c", checksum: "3"},
}

func TestMigrateAppliesEveryShippedFileInOrderOnce(t *testing.T) {
	all, err := loadMigrations(migrationFiles)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeDB{}
	db := openFake(t, f)
	for range 2 {
		if err := Migrate(t.Context(), db); err != nil {
			t.Fatal(err)
		}
	}
	var want []string
	for _, m := range all {
		want = append(want, m.sql)
		if f.applied[m.version] != m.checksum {
			t.Errorf("%s recorded as %q", m.version, f.applied[m.version])
		}
	}
	if !slices.Equal(f.ran, want) {
		t.Fatalf("ran %d files, want %d in filename order", len(f.ran), len(want))
	}
	if f.locked {
		t.Fatal("the advisory lock was left held")
	}
}

// A later file may build on the one that failed, so nothing after it may run.
func TestFailedMigrationStopsTheRunAndResumesFromThere(t *testing.T) {
	f := &fakeDB{fails: "b"}
	db := openFake(t, f)

	err := apply(t.Context(), db, steps)
	if err == nil || !strings.Contains(err.Error(), "0002_b") {
		t.Fatalf("err %v", err)
	}
	if !slices.Equal(f.ran, []string{"a", "b"}) {
		t.Fatalf("ran %q", f.ran)
	}
	if !maps.Equal(f.applied, map[string]string{"0001_a": "1"}) || f.locked {
		t.Fatalf("applied %v, locked %v", f.applied, f.locked)
	}

	f.fails, f.ran = "", nil
	if err := apply(t.Context(), db, steps); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.ran, []string{"b", "c"}) {
		t.Fatalf("ran %q", f.ran)
	}
}

func TestEditedMigrationRunsNothing(t *testing.T) {
	f := &fakeDB{applied: map[string]string{"0001_a": "old"}}
	err := apply(t.Context(), openFake(t, f), steps)
	if err == nil || !strings.Contains(err.Error(), "0001_a") {
		t.Fatalf("err %v", err)
	}
	if len(f.ran) != 0 || f.locked {
		t.Fatalf("ran %q, locked %v", f.ran, f.locked)
	}
}
