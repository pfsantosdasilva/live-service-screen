package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
)

func execSQL(t *testing.T, s *Store, query string) {
	t.Helper()
	if _, err := s.db.ExecContext(context.Background(), query); err != nil {
		t.Fatal(err)
	}
}

// newLive makes a closed database holding one row with the value.
func newLive(t *testing.T, value string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "live.db")
	s := openStore(t, path)
	execSQL(t, s, "CREATE TABLE marker (v TEXT); INSERT INTO marker VALUES ('"+value+"')")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func snapshot(t *testing.T, path string) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := Snapshot(context.Background(), path, &out); err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	return out.Bytes()
}

// markers reads a database file as SQLite would, log included.
func markers(t *testing.T, path string) []string {
	t.Helper()
	db, err := sql.Open("sqlite", fileURI(path, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	return queryStrings(t, &Store{db: db}, "SELECT v FROM marker ORDER BY rowid")
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // a file of this test
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeFile(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestSnapshotDuringWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live.db")
	s := openStore(t, path)
	execSQL(t, s, "CREATE TABLE marker (v TEXT)")

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			// Always in pairs: an odd count is half a transaction.
			if _, err := s.db.ExecContext(context.Background(),
				"BEGIN IMMEDIATE; INSERT INTO marker VALUES ('a'); INSERT INTO marker VALUES ('b'); COMMIT"); err != nil {
				t.Error(err)
				return
			}
		}
	})
	defer wg.Wait()
	defer close(stop)

	for i := range 10 {
		copied := filepath.Join(t.TempDir(), "copy.db")
		writeFile(t, copied, snapshot(t, path))
		if err := validate(context.Background(), copied); err != nil {
			t.Fatalf("snapshot %d: %v", i, err)
		}
		if n := len(markers(t, copied)); n%2 != 0 {
			t.Fatalf("snapshot %d has %d rows", i, n)
		}
	}
	if got := names(t, filepath.Dir(path)); slices.ContainsFunc(got, func(n string) bool { return strings.Contains(n, snapshotSuffix) }) {
		t.Errorf("temporary files left: %q", got)
	}
}

// modeWriter records the permissions of the files present during the copy.
type modeWriter struct {
	t   *testing.T
	dir string
}

func (w modeWriter) Write(p []byte) (int, error) {
	for _, n := range names(w.t, w.dir) {
		info, err := os.Stat(filepath.Join(w.dir, n))
		if err != nil {
			w.t.Error(err)
		} else if info.Mode().Perm() != 0o600 {
			w.t.Errorf("%s mode = %o, want 600", n, info.Mode().Perm())
		}
		if strings.Contains(n, snapshotSuffix) {
			w.t.Errorf("snapshot %s still has a name while it is written out", n)
		}
	}
	return len(p), nil
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestSnapshotFiles(t *testing.T) {
	path := newLive(t, "one")
	dir := filepath.Dir(path)
	if err := Snapshot(context.Background(), path, modeWriter{t, dir}); err != nil {
		t.Fatal(err)
	}
	if err := Snapshot(context.Background(), path, failingWriter{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("error = %v, want the write error", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Snapshot(cancelled, path, io.Discard); err == nil {
		t.Error("Snapshot with a cancelled context = nil, want an error")
	}
	if got, want := names(t, dir), []string{"live.db", "live.db.lock"}; !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

func TestSnapshotRefusals(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "live.db")
	if err := Snapshot(context.Background(), missing, io.Discard); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing database: error = %v", err)
	}
	if got := names(t, dir); len(got) != 0 {
		t.Errorf("files created: %q", got)
	}

	writeFile(t, missing, nil) // not yet a database of this program
	var out bytes.Buffer
	if err := Snapshot(context.Background(), missing, &out); err == nil || out.Len() != 0 {
		t.Errorf("empty database: error = %v, %d bytes written", err, out.Len())
	}
}

func TestRestore(t *testing.T) {
	good := snapshot(t, newLive(t, "old"))
	other := newLive(t, "x")
	newer := newLive(t, "x")
	// Changed outside the store, to make inputs this program would not write.
	for path, query := range map[string]string{
		other: "PRAGMA application_id = 7",
		newer: "INSERT INTO schema_migrations VALUES (99, 'future', 'now')",
	} {
		s := openStore(t, path)
		execSQL(t, s, query)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	damaged := slices.Clone(good)
	for i := 4096; i < len(damaged); i++ {
		damaged[i] = 0xff
	}

	tests := []struct {
		name  string
		input io.Reader
		want  string // part of the error, "" for success
	}{
		{name: "valid", input: bytes.NewReader(good)},
		{name: "truncated", input: bytes.NewReader(good[:len(good)-1]), want: "incomplete"},
		{name: "truncated at a page", input: bytes.NewReader(good[:len(good)-4096]), want: "incomplete"},
		{name: "empty", input: bytes.NewReader(nil), want: "empty"},
		{name: "not SQLite", input: strings.NewReader(strings.Repeat("not a database ", 100)), want: "not a SQLite database"},
		{name: "damaged pages", input: bytes.NewReader(damaged), want: "snapshot refused"},
		{name: "other application_id", input: bytes.NewReader(readFile(t, other)), want: "application_id is 7"},
		{name: "newer version", input: bytes.NewReader(readFile(t, newer)), want: "newer"},
		{name: "read fails", input: iotest.ErrReader(io.ErrUnexpectedEOF), want: "receiving"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := newLive(t, "current")
			before := readFile(t, path)
			previous, err := Restore(context.Background(), path, tt.input)
			files := names(t, filepath.Dir(path))
			if tt.want != "" {
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("error = %v, want one with %q", err, tt.want)
				}
				if !bytes.Equal(readFile(t, path), before) {
					t.Error("the database changed")
				}
				if want := []string{"live.db", "live.db.lock"}; !slices.Equal(files, want) {
					t.Errorf("files = %q, want %q", files, want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if want := []string{"live.db", "live.db.before-restore", "live.db.lock"}; !slices.Equal(files, want) {
				t.Errorf("files = %q, want %q", files, want)
			}
			if !bytes.Equal(readFile(t, previous), before) {
				t.Error("the kept copy differs from the replaced database")
			}
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("mode = %v, %v", info.Mode(), err)
			}
			if got := queryStrings(t, openStore(t, path), "SELECT v FROM marker"); !slices.Equal(got, []string{"old"}) {
				t.Errorf("rows = %q, want the snapshot's", got)
			}
		})
	}
}

func TestRestoreWhileInUse(t *testing.T) {
	path := newLive(t, "current")
	good := snapshot(t, path)
	s := openStore(t, path)
	if _, err := Restore(context.Background(), path, bytes.NewReader(good)); !errors.Is(err, ErrInUse) {
		t.Fatalf("error = %v, want ErrInUse", err)
	}
	if got := queryStrings(t, s, "SELECT v FROM marker"); !slices.Equal(got, []string{"current"}) {
		t.Errorf("rows = %q", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(context.Background(), path, bytes.NewReader(good)); err != nil {
		t.Fatalf("after Close: %v", err)
	}
}

// waitingReader holds a restore in the middle until it is released.
type waitingReader struct{ started, release chan struct{} }

func (r waitingReader) Read([]byte) (int, error) {
	close(r.started)
	<-r.release
	return 0, io.EOF
}

func TestOpenDuringRestore(t *testing.T) {
	path := newLive(t, "current")
	r := waitingReader{make(chan struct{}), make(chan struct{})}
	done := make(chan error)
	go func() {
		_, err := Restore(context.Background(), path, r)
		done <- err
	}()
	<-r.started
	if s, err := Open(context.Background(), path); !errors.Is(err, ErrInUse) {
		if err == nil {
			_ = s.Close()
		}
		t.Errorf("Open = %v, want ErrInUse", err)
	}
	close(r.release)
	if err := <-done; err == nil {
		t.Error("Restore of nothing = nil, want an error")
	}
}

// A server that was killed leaves changes that are only in the write-ahead log.
func TestRestoreWithStaleLog(t *testing.T) {
	source := filepath.Join(t.TempDir(), "live.db")
	s := openStore(t, source)
	execSQL(t, s, "CREATE TABLE marker (v TEXT); INSERT INTO marker VALUES ('old')")
	old := snapshot(t, source)
	execSQL(t, s, "INSERT INTO marker VALUES ('only in the log')")

	// The files as a crash would leave them: the store is still open.
	dir := t.TempDir()
	path := filepath.Join(dir, "live.db")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		writeFile(t, path+suffix, readFile(t, source+suffix))
	}
	// Logs of an earlier copy, which must not be joined to the new one.
	writeFile(t, path+previousSuffix, []byte("earlier"))
	writeFile(t, path+previousSuffix+"-journal", []byte("earlier"))

	previous, err := Restore(context.Background(), path, bytes.NewReader(old))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"live.db", "live.db.before-restore", "live.db.before-restore-wal", "live.db.lock"}
	if got := names(t, dir); !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
	if got := markers(t, path); !slices.Equal(got, []string{"old"}) {
		t.Errorf("restored rows = %q", got)
	}
	if got := markers(t, previous); !slices.Equal(got, []string{"old", "only in the log"}) {
		t.Errorf("kept rows = %q", got)
	}
}

func TestRestoreOverDamage(t *testing.T) {
	good := snapshot(t, newLive(t, "old"))
	junk := []byte(strings.Repeat("damaged ", 1000))
	tests := []struct {
		name  string
		files map[string][]byte // suffix to content
		kept  []string
	}{
		{name: "corrupt database and log", files: map[string][]byte{"": junk, "-wal": junk, "-shm": junk},
			kept: []string{"live.db.before-restore", "live.db.before-restore-wal"}},
		{name: "no database"},
		{name: "log without a database", files: map[string][]byte{"-wal": junk}},
		{name: "temporary file of a killed restore", files: map[string][]byte{restoreSuffix + "123": junk}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "data")
			path := filepath.Join(dir, "live.db")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			for suffix, b := range tt.files {
				writeFile(t, path+suffix, b)
			}
			if _, err := Restore(context.Background(), path, bytes.NewReader(good)); err != nil {
				t.Fatal(err)
			}
			want := append(append([]string{"live.db"}, tt.kept...), "live.db.lock")
			if got := names(t, dir); !slices.Equal(got, want) {
				t.Errorf("files = %q, want %q", got, want)
			}
			for _, n := range tt.kept {
				if !bytes.Equal(readFile(t, filepath.Join(dir, n)), junk) {
					t.Errorf("%s was changed", n)
				}
			}
			if got := queryStrings(t, openStore(t, path), "SELECT v FROM marker"); !slices.Equal(got, []string{"old"}) {
				t.Errorf("rows = %q", got)
			}
		})
	}
}
