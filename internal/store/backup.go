package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	// Set by the first migration: "LIVE" in ASCII.
	applicationID = 1279874629

	lockSuffix     = ".lock"
	snapshotSuffix = ".snapshot-"
	restoreSuffix  = ".restore-"
	previousSuffix = ".before-restore"

	// No snapshot takes this long, so an older temporary file was left by a
	// process that was killed.
	staleAfter = time.Hour
)

// ErrInUse means that another process holds the database.
var ErrInUse = errors.New("database is in use")

// Both replace or remove open files in ways that Windows refuses. Backups are
// taken on the server; a church laptop holds only a copy.
var errNotOnWindows = errors.New("backup and restore do not run on Windows")

// lock takes a file lock beside the database: shared by everything that reads
// or writes it, exclusive for a restore, which replaces the file. The kernel
// drops it when the process ends, however it ends, so it cannot go stale. It
// also works between containers that share the volume. The lock is on its own
// file because SQLite keeps its own locks on the database.
func lock(path string, exclusive bool) (*os.File, error) {
	f, err := os.OpenFile(path+lockSuffix, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // the path is the operator's own setting
	if err != nil {
		return nil, fmt.Errorf("opening lock file: %w", err)
	}
	if err := lockFile(f, exclusive); err != nil {
		return nil, errors.Join(fmt.Errorf("locking %q: %w", path, err), f.Close())
	}
	return f, nil
}

// Snapshot writes a consistent copy of the database at path to w, while other
// processes keep using it. It never creates or migrates the database.
func Snapshot(ctx context.Context, path string, w io.Writer) (err error) {
	if runtime.GOOS == "windows" {
		return errNotOnWindows
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolving path: %w", err)
	}
	if _, err := os.Stat(abs); err != nil {
		return fmt.Errorf("no database to back up: %w", err)
	}
	held, err := lock(abs, false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, held.Close()) }()

	if err := removeLeftovers(abs+snapshotSuffix, staleAfter); err != nil {
		return err
	}
	// Beside the database, not in /tmp, which is held in memory. CreateTemp
	// makes it readable by the owner only, and VACUUM INTO keeps that mode.
	tmp, err := os.CreateTemp(filepath.Dir(abs), filepath.Base(abs)+snapshotSuffix+"*")
	if err != nil {
		return fmt.Errorf("creating temporary file: %w", err)
	}
	defer func() {
		if rmErr := os.Remove(tmp.Name()); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			err = errors.Join(err, rmErr)
		}
		_ = tmp.Close() // only read from
	}()

	if err := vacuumInto(ctx, abs, tmp.Name()); err != nil {
		return err
	}
	// A backup that could not be restored must fail now, not on the day it is needed.
	if err := validate(ctx, tmp.Name()); err != nil {
		return fmt.Errorf("checking the snapshot: %w", err)
	}
	// The open descriptor still reads the file, so remove the name first: then
	// nothing is left behind if this process is killed while writing.
	if err := os.Remove(tmp.Name()); err != nil {
		return fmt.Errorf("removing temporary file: %w", err)
	}
	if _, err := io.Copy(w, tmp); err != nil {
		return fmt.Errorf("writing the snapshot: %w", err)
	}
	return nil
}

func vacuumInto(ctx context.Context, path, target string) (err error) {
	// mode=rw: fail instead of creating a database.
	db, err := sql.Open("sqlite", fileURI(path, url.Values{"mode": {"rw"}, "_pragma": {"busy_timeout(5000)"}}))
	if err != nil {
		return fmt.Errorf("opening database: %w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", target); err != nil {
		return fmt.Errorf("copying database: %w", err)
	}
	return nil
}

// Restore replaces the database at path with the snapshot read from r. The
// snapshot is checked first: on any error the database is as it was. The
// database being replaced is kept, and its new name is returned ("" if there
// was none). It fails with ErrInUse while a server has the database open.
func Restore(ctx context.Context, path string, r io.Reader) (previous string, err error) {
	if runtime.GOOS == "windows" {
		return "", errNotOnWindows
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolving path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return "", fmt.Errorf("creating directory: %w", err)
	}
	held, err := lock(abs, true)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, held.Close()) }()

	// Under the exclusive lock, no other restore owns one of these.
	if err := removeLeftovers(abs+restoreSuffix, 0); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), filepath.Base(abs)+restoreSuffix+"*")
	if err != nil {
		return "", fmt.Errorf("creating temporary file: %w", err)
	}
	// After the rename there is nothing left under this name.
	defer func() { _ = os.Remove(tmp.Name()) }()

	_, err = io.Copy(tmp, r)
	if err := errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return "", fmt.Errorf("receiving the snapshot: %w", err)
	}
	if err := validate(ctx, tmp.Name()); err != nil {
		return "", fmt.Errorf("snapshot refused: %w", err)
	}

	previous, err = setAside(abs)
	if err != nil {
		return "", fmt.Errorf("keeping the current database: %w", err)
	}
	if err := os.Rename(tmp.Name(), abs); err != nil {
		return previous, fmt.Errorf("replacing the database: %w", err)
	}
	return previous, syncDir(filepath.Dir(abs))
}

// setAside keeps the database at path under a second name, with its write-ahead
// log. The files are not opened, so this also works on a damaged database, and
// no log is left that SQLite would apply to the file that takes its place.
func setAside(path string) (string, error) {
	// The index of the log: SQLite builds it again from the log.
	if err := remove(path + "-shm"); err != nil {
		return "", err
	}
	logs := []string{"-wal", "-journal"}
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		// A log without its database is of no use.
		for _, s := range logs {
			if err := remove(path + s); err != nil {
				return "", err
			}
		}
		return "", nil
	}
	if err != nil {
		return "", err
	}

	previous := path + previousSuffix
	// An older copy, and its logs, which must not be applied to the new one.
	for _, s := range []string{"", "-wal", "-shm", "-journal"} {
		if err := remove(previous + s); err != nil {
			return "", err
		}
	}
	// A link, not a rename: there is a database at path at every moment, so a
	// server can never start on a new, empty one.
	if err := os.Link(path, previous); err != nil {
		return "", err
	}
	for _, s := range logs {
		if err := os.Rename(path+s, previous+s); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return previous, nil
}

// validate checks that the file is a whole, undamaged database of this program
// that this version can read.
func validate(ctx context.Context, path string) (err error) {
	if err := checkSize(path); err != nil {
		return err
	}
	// immutable: read this file alone and create nothing beside it.
	db, err := sql.Open("sqlite", fileURI(path, url.Values{"mode": {"ro"}, "immutable": {"1"}}))
	if err != nil {
		return fmt.Errorf("opening: %w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()

	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&result); err != nil {
		return fmt.Errorf("integrity check: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("integrity check: %s", result)
	}
	var id int
	if err := db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return fmt.Errorf("reading application_id: %w", err)
	}
	if id != applicationID {
		return fmt.Errorf("application_id is %d, not %d: this is another program's database", id, applicationID)
	}
	version, err := schemaVersion(ctx, db)
	if err != nil {
		return err
	}
	known, err := knownVersion()
	if err != nil {
		return err
	}
	if version > known {
		return fmt.Errorf("database is at version %d, newer than version %d known by this program", version, known)
	}
	return nil
}

// knownVersion is the newest schema version this program can read.
func knownVersion() (int, error) {
	migrations, err := fs.Sub(embedded, "migrations")
	if err != nil {
		return 0, fmt.Errorf("reading migrations: %w", err)
	}
	all, err := loadMigrations(migrations)
	return len(all), err
}

// checkSize compares the file with the size recorded in its header, which
// SQLite does not always do for a file that was cut short.
func checkSize(path string) (err error) {
	f, err := os.Open(path) //nolint:gosec // a temporary file of this package
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return errors.New("input is empty")
	}
	header := make([]byte, 100)
	if _, err := io.ReadFull(f, header); err != nil || !strings.HasPrefix(string(header), "SQLite format 3\x00") {
		return errors.New("not a SQLite database")
	}
	pageSize := int64(binary.BigEndian.Uint16(header[16:18]))
	if pageSize == 1 { // how the format writes 65536
		pageSize = 65536
	}
	if want := pageSize * int64(binary.BigEndian.Uint32(header[28:32])); info.Size() != want {
		return fmt.Errorf("file has %d bytes, its header says %d: incomplete or damaged", info.Size(), want)
	}
	return nil
}

// removeLeftovers removes the files whose path starts with prefix and that
// were last changed more than age ago.
func removeLeftovers(prefix string, age time.Duration) error {
	dir, base := filepath.Split(prefix)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("listing %q: %w", dir, err)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), base) {
			continue
		}
		// An error here means that it was removed in the meantime.
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) >= age {
			if err := remove(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// remove is os.Remove that accepts a file that is already gone.
func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// syncDir makes a rename survive a power cut.
func syncDir(dir string) error {
	f, err := os.Open(dir) //nolint:gosec // the directory of the database
	if err != nil {
		return fmt.Errorf("opening directory: %w", err)
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return fmt.Errorf("syncing directory: %w", err)
	}
	return nil
}
