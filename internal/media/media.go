// Package media keeps the photos of the services as files in one directory,
// beside the database.
package media

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// MaxPhotos bounds how many are kept.
	MaxPhotos = 500
	// MaxBytes bounds their size together.
	MaxBytes = 300 << 20

	suffix    = ".jpg"
	tmpPrefix = "upload-"
	tmpSuffix = ".tmp"
	// What rand.Text returns.
	idLen = 26
)

var (
	// ErrFull says that no more photos fit.
	ErrFull = errors.New("media: the photo store is full")
	// ErrNotFound says that there is no photo with that id.
	ErrNotFound = errors.New("media: no such photo")
)

// Store is the directory of photos. Only one process may write to it.
type Store struct {
	dir       string
	maxPhotos int
	maxBytes  int64

	// Held from the writing of a file until something refers to it, and while
	// files that nothing refers to are removed, so that a photo that is being
	// added is not taken for an orphan.
	mu sync.Mutex
}

// Open returns the store in dir, creating the directory if needed.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("media: creating the directory: %w", err)
	}
	// It may have been made by hand with a wider mode.
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // a directory needs the x bit
		return nil, fmt.Errorf("media: restricting the directory: %w", err)
	}
	return &Store{dir: dir, maxPhotos: MaxPhotos, maxBytes: MaxBytes}, nil
}

// ValidID reports whether id has the shape of a photo id. Nothing else is ever
// made into a file name.
func ValidID(id string) bool {
	if len(id) != idLen {
		return false
	}
	for _, c := range []byte(id) {
		if (c < 'A' || c > 'Z') && (c < '2' || c > '7') {
			return false
		}
	}
	return true
}

func (s *Store) path(id string) string { return filepath.Join(s.dir, id+suffix) }

// Add stores a JPEG under a new id and calls commit, which makes something
// refer to it. If commit fails, no file stays behind and its error is returned.
func (s *Store) Add(ctx context.Context, data []byte, commit func(id string) error) (err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	count, size, err := s.usage()
	if err != nil {
		return err
	}
	if count >= s.maxPhotos || size+int64(len(data)) > s.maxBytes {
		return ErrFull
	}
	id := rand.Text()
	if err := s.write(id, data); err != nil {
		return fmt.Errorf("media: writing a photo: %w", err)
	}
	committed := false
	// Deferred, so that a panic in commit leaves no file either.
	defer func() {
		if !committed {
			err = errors.Join(err, os.Remove(s.path(id)))
		}
	}()
	if err := commit(id); err != nil {
		return err
	}
	committed = true
	return nil
}

// write puts the whole file in place or nothing.
func (s *Store) write(id string, data []byte) (err error) {
	// CreateTemp makes it readable by the owner only.
	f, err := os.CreateTemp(s.dir, tmpPrefix+"*"+tmpSuffix)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = f.Close() // it may be closed already
			err = errors.Join(err, os.Remove(f.Name()))
		}
	}()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.path(id))
}

// usage counts the photos and their bytes.
func (s *Store) usage() (count int, size int64, err error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return 0, 0, fmt.Errorf("media: listing photos: %w", err)
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), suffix)
		if !ok || !ValidID(id) {
			continue
		}
		info, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, 0, fmt.Errorf("media: checking a photo: %w", err)
		}
		count, size = count+1, size+info.Size()
	}
	return count, size, nil
}

// Sweep removes the photos that used does not name, and what an interrupted
// upload left. Files that the store did not make are left alone.
func (s *Store) Sweep(ctx context.Context, used func(context.Context) ([]string, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids, err := used(ctx)
	if err != nil {
		return fmt.Errorf("media: reading the photos in use: %w", err)
	}
	keep := make(map[string]bool, len(ids))
	for _, id := range ids {
		keep[id] = true
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return fmt.Errorf("media: listing photos: %w", err)
	}
	var failed []error
	for _, e := range entries {
		name := e.Name()
		id, photo := strings.CutSuffix(name, suffix)
		orphan := photo && ValidID(id) && !keep[id]
		leftover := strings.HasPrefix(name, tmpPrefix) && strings.HasSuffix(name, tmpSuffix)
		if !orphan && !leftover {
			continue
		}
		if err := os.Remove(filepath.Join(s.dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// Photo opens a photo to be read, with the time it was stored. The caller
// closes it.
func (s *Store) Photo(id string) (io.ReadSeekCloser, time.Time, error) {
	if !ValidID(id) {
		return nil, time.Time{}, ErrNotFound
	}
	f, err := os.Open(s.path(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, time.Time{}, ErrNotFound
	}
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("media: opening a photo: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, errors.Join(fmt.Errorf("media: checking a photo: %w", err), f.Close())
	}
	return f, info.ModTime(), nil
}
