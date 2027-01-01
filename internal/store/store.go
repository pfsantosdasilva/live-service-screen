// Package store keeps the data that must survive a restart in a SQLite file.
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

//go:embed migrations/*.sql
var embedded embed.FS

// Each connection has its own page cache and the container has little memory.
const maxConns = 4

// Store is the open database.
type Store struct {
	db   *sql.DB
	lock *os.File // shared, so that no restore replaces the file meanwhile
}

// Open opens the database at path, creating it and its directory if needed,
// and applies the pending migrations.
func Open(ctx context.Context, path string) (*Store, error) {
	migrations, err := fs.Sub(embedded, "migrations")
	if err != nil {
		return nil, fmt.Errorf("reading migrations: %w", err)
	}
	return open(ctx, path, migrations)
}

func open(ctx context.Context, path string, migrations fs.FS) (*Store, error) {
	db, held, err := openDB(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("opening database %q: %w", path, err)
	}
	if err := migrate(ctx, db, migrations); err != nil {
		return nil, errors.Join(fmt.Errorf("migrating database %q: %w", path, err), db.Close(), held.Close())
	}
	return &Store{db: db, lock: held}, nil
}

func openDB(ctx context.Context, path string) (*sql.DB, *os.File, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving path: %w", err)
	}
	if err := prepareFile(abs); err != nil {
		return nil, nil, err
	}
	held, err := lock(abs, false)
	if err != nil {
		return nil, nil, err
	}
	db, err := sql.Open("sqlite", dsn(abs))
	if err != nil {
		return nil, nil, errors.Join(err, held.Close())
	}
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(maxConns)
	// sql.Open is lazy: connect now, so a bad file fails here.
	if err := db.PingContext(ctx); err != nil {
		return nil, nil, errors.Join(err, db.Close(), held.Close())
	}
	return db, held, nil
}

// prepareFile makes sure only the owner can read the database. SQLite gives
// the -wal and -shm files it creates the same mode as the database.
func prepareFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("creating directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // the path is the operator's own setting
	if err == nil {
		return f.Close()
	}
	if !errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("creating file: %w", err)
	}
	// The file is not opened again here: closing any descriptor of a database
	// drops the locks this process holds on it.
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("checking file: %w", err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%q is not a regular file", name)
		}
		if info.Mode().Perm()&0o077 != 0 {
			if err := os.Chmod(name, 0o600); err != nil {
				return fmt.Errorf("restricting file: %w", err)
			}
		}
	}
	return nil
}

// dsn puts the settings in the data source name, so that every connection of
// the pool gets them. The path is escaped: "?" and "#" would end it.
func dsn(path string) string {
	q := url.Values{
		"_pragma": {"busy_timeout(5000)", "foreign_keys(1)", "journal_mode(WAL)", "synchronous(NORMAL)"},
		// A transaction that reads and then writes cannot wait for the write
		// lock halfway, so take it at the start.
		"_txlock": {"immediate"},
	}
	return fileURI(path, q)
}

func fileURI(path string, q url.Values) string {
	// On Windows, C:\x becomes /C:/x, the form SQLite wants in a URI.
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}).String()
}

// Ping reports whether the database can be read.
func (s *Store) Ping(ctx context.Context) error {
	var n int
	// A query on a table reads the file, which a plain ping does not.
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM schema_migrations").Scan(&n); err != nil {
		return fmt.Errorf("querying database: %w", err)
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error {
	// The lock goes last, after the database is closed.
	err := s.db.Close()
	// Closing twice is harmless, as it is for the database.
	if lockErr := s.lock.Close(); !errors.Is(lockErr, os.ErrClosed) {
		err = errors.Join(err, lockErr)
	}
	if err != nil {
		return fmt.Errorf("closing database: %w", err)
	}
	return nil
}
