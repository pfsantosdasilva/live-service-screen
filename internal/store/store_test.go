package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

func openStore(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func files(sql ...string) fstest.MapFS {
	names := []string{"0001_one.sql", "0002_two.sql", "0003_three.sql", "0004_four.sql", "0005_five.sql", "0006_six.sql", "0007_seven.sql", "0008_eight.sql", "0009_nine.sql", "0010_ten.sql", "0011_eleven.sql", "0012_twelve.sql"}
	m := fstest.MapFS{}
	for i, s := range sql {
		m[names[i]] = &fstest.MapFile{Data: []byte(s)}
	}
	return m
}

func queryStrings(t *testing.T, s *Store, query string) []string {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOpenMigratesOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "live.db")
	const applied = "SELECT version || ' ' || name || ' ' || applied_at FROM schema_migrations ORDER BY version"

	s := openStore(t, path)
	first := queryStrings(t, s, applied)
	if len(first) != 11 || !strings.HasPrefix(first[0], "1 application_id ") {
		t.Fatalf("applied = %q", first)
	}
	if got := queryStrings(t, s, "PRAGMA application_id"); !slices.Equal(got, []string{"1279874629"}) {
		t.Errorf("application_id = %q", got)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if again := queryStrings(t, openStore(t, path), applied); !slices.Equal(again, first) {
		t.Errorf("after reopening applied = %q, want %q", again, first)
	}
}

func TestMigrationsRunInOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live.db")
	all := []string{
		"CREATE TABLE log (step TEXT); INSERT INTO log VALUES ('one');",
		"INSERT INTO log VALUES ('two');",
		"INSERT INTO log VALUES ('three');",
	}
	// An upgrade: first two migrations, then a binary that knows a third.
	for _, n := range []int{2, 3, 3} {
		s, err := open(context.Background(), path, files(all[:n]...))
		if err != nil {
			t.Fatalf("open with %d migrations: %v", n, err)
		}
		got := queryStrings(t, s, "SELECT step FROM log ORDER BY rowid")
		if want := []string{"one", "two", "three"}[:n]; !slices.Equal(got, want) {
			t.Errorf("steps = %q, want %q", got, want)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFailedMigrationRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live.db")
	broken := files("CREATE TABLE kept (x);", "CREATE TABLE half (x); PRAGMA application_id = 7; INSERT INTO missing VALUES (1);")
	_, err := open(context.Background(), path, broken)
	if err == nil || !strings.Contains(err.Error(), "0002_two") {
		t.Fatalf("error = %v, want one naming 0002_two", err)
	}

	s, err := open(context.Background(), path, files("CREATE TABLE kept (x);"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	got := queryStrings(t, s, "SELECT name FROM sqlite_schema WHERE type = 'table' ORDER BY name")
	if want := []string{"kept", "schema_migrations"}; !slices.Equal(got, want) {
		t.Errorf("tables = %q, want %q", got, want)
	}
	if got := queryStrings(t, s, "PRAGMA application_id"); !slices.Equal(got, []string{"0"}) {
		t.Errorf("application_id = %q, want it rolled back", got)
	}
}

func TestNewerDatabaseIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live.db")
	s, err := open(context.Background(), path, files("SELECT 1;", "SELECT 2;", "SELECT 3;", "SELECT 4;", "SELECT 5;", "SELECT 6;", "SELECT 7;", "SELECT 8;", "SELECT 9;", "SELECT 10;", "SELECT 11;", "SELECT 12;"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), path); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("error = %v, want the database refused as newer", err)
	}
}

func TestBadMigrationNames(t *testing.T) {
	tests := map[string][]string{
		"no number":       {"init.sql"},
		"does not start":  {"0002_two.sql"},
		"gap":             {"0001_one.sql", "0003_three.sql"},
		"repeated number": {"0001_one.sql", "0001_other.sql"},
	}
	for name, names := range tests {
		t.Run(name, func(t *testing.T) {
			fsys := fstest.MapFS{}
			for _, n := range names {
				fsys[n] = &fstest.MapFile{Data: []byte("SELECT 1;")}
			}
			if _, err := loadMigrations(fsys); err == nil {
				t.Fatal("loadMigrations = nil, want an error")
			}
		})
	}
}

func TestSettingsOnEveryConnection(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "live.db"))
	want := map[string]string{"journal_mode": "wal", "foreign_keys": "1", "busy_timeout": "5000", "synchronous": "1"}
	// Holding each connection forces the pool to open a new one.
	for range maxConns {
		conn, err := s.db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		for pragma, value := range want {
			var got string
			if err := conn.QueryRowContext(context.Background(), "PRAGMA "+pragma).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != value {
				t.Errorf("%s = %s, want %s", pragma, got, value)
			}
		}
	}
}

func TestConcurrentWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live.db")
	// Two stores, so writers also compete across separate pools.
	stores := []*Store{openStore(t, path), openStore(t, path)}
	if _, err := stores[0].db.ExecContext(context.Background(), "CREATE TABLE counter (n INTEGER); INSERT INTO counter VALUES (0)"); err != nil {
		t.Fatal(err)
	}

	// Read, then write: a deferred transaction would fail here.
	increment := func(s *Store) error {
		tx, err := s.db.BeginTx(context.Background(), nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		var n int
		if err := tx.QueryRowContext(context.Background(), "SELECT n FROM counter").Scan(&n); err != nil {
			return err
		}
		if _, err := tx.ExecContext(context.Background(), "UPDATE counter SET n = ?", n+1); err != nil {
			return err
		}
		return tx.Commit()
	}

	const writers, rounds = 8, 25
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			for range rounds {
				if err := increment(stores[i%len(stores)]); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	if got := queryStrings(t, stores[0], "SELECT n FROM counter"); !slices.Equal(got, []string{"200"}) {
		t.Errorf("counter = %q, want 200", got)
	}
}

func TestDataSurvivesReopen(t *testing.T) {
	// Characters that mean something in a data source name.
	for _, name := range []string{"live.db", "a b.db", "a?mode=ro.db", "a#b.db", "100%25.db"} {
		t.Run(name, func(t *testing.T) {
			folder := "d ?#%"
			if runtime.GOOS == "windows" { // no "?" in names there
				name, folder = strings.ReplaceAll(name, "?", ""), "d #%"
			}
			dir := filepath.Join(t.TempDir(), folder)
			path := filepath.Join(dir, name)
			s := openStore(t, path)
			if _, err := s.db.ExecContext(context.Background(), "CREATE TABLE t (v TEXT); INSERT INTO t VALUES ('kept')"); err != nil {
				t.Fatal(err)
			}
			for _, f := range []string{path, path + "-wal", path + "-shm"} {
				info, err := os.Stat(f)
				if err != nil {
					t.Fatal(err)
				}
				if perm := info.Mode().Perm(); perm != 0o600 && runtime.GOOS != "windows" {
					t.Errorf("%s mode = %o, want 600", filepath.Base(f), perm)
				}
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if got := queryStrings(t, openStore(t, path), "SELECT v FROM t"); !slices.Equal(got, []string{"kept"}) {
				t.Errorf("rows = %q", got)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if !strings.HasPrefix(e.Name(), name) {
					t.Errorf("unexpected file %q", e.Name())
				}
			}
		})
	}
}

func TestOpenRestrictsExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live.db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // a too open file is the case under test
		t.Fatal(err)
	}
	openStore(t, path)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 && runtime.GOOS != "windows" {
		t.Errorf("mode = %o, want 600", perm)
	}
}

func TestOpenErrors(t *testing.T) {
	dir := t.TempDir()
	corrupt := filepath.Join(dir, "corrupt.db")
	if err := os.WriteFile(corrupt, []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, path string }{
		{"path is a directory", dir},
		{"corrupt file", corrupt},
		{"parent is a file", filepath.Join(corrupt, "live.db")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := Open(context.Background(), tt.path)
			if err == nil {
				_ = s.Close()
				t.Fatal("Open = nil, want an error")
			}
		})
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() == 0o600 {
		t.Errorf("directory mode changed to %v", info.Mode())
	}
}

func TestPing(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	s := openStore(t, filepath.Join(t.TempDir(), "live.db"))

	if err := s.Ping(context.Background()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if err := s.Ping(cancelled); !errors.Is(err, context.Canceled) {
		t.Errorf("Ping with a cancelled context = %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Ping(context.Background()); err == nil {
		t.Error("Ping after Close = nil, want an error")
	}
}
