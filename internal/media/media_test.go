package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func encoded(t *testing.T, kind string, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	var err error
	if kind == "image/png" {
		err = png.Encode(&b, img)
	} else {
		err = jpeg.Encode(&b, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withEXIF puts an APP1 segment, as a camera writes it, after the start of a JPEG.
func withEXIF(data []byte) []byte {
	body := []byte("Exif\x00\x00made up GPS position")
	segment := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(body)+2)) //nolint:gosec // it is short
	return bytes.Join([][]byte{data[:2], segment, body, data[2:]}, nil)
}

// pngHeader is a PNG that claims a size and has no pixels: only a reader that
// stops at the header can say anything but that it is broken.
func pngHeader(width, height uint32) []byte {
	ihdr := []byte("IHDR")
	ihdr = binary.BigEndian.AppendUint32(ihdr, width)
	ihdr = binary.BigEndian.AppendUint32(ihdr, height)
	ihdr = append(ihdr, 8, 2, 0, 0, 0)
	out := binary.BigEndian.AppendUint32([]byte("\x89PNG\r\n\x1a\n"), 13)
	out = append(out, ihdr...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(ihdr))
}

func TestReencode(t *testing.T) {
	small := image.NewRGBA(image.Rect(0, 0, 40, 30))
	good := encoded(t, "image/jpeg", small)
	tests := []struct {
		name, kind string
		data       []byte
		want       error
	}{
		{"jpeg", "image/jpeg", good, nil},
		{"png", "image/png", encoded(t, "image/png", small), nil},
		{"jpeg with EXIF", "image/jpeg", withEXIF(good), nil},
		{"png sent as jpeg", "image/jpeg", encoded(t, "image/png", small), ErrInvalidImage},
		{"text", "image/jpeg", []byte("this is not a photo"), ErrInvalidImage},
		{"empty", "image/jpeg", nil, ErrInvalidImage},
		{"truncated", "image/jpeg", good[:len(good)/2], ErrInvalidImage},
		{"16 bit", "image/png", encoded(t, "image/png", image.NewRGBA64(image.Rect(0, 0, 2, 2))), ErrInvalidImage},
		{"too many pixels", "image/png", pngHeader(2500, 1601), ErrImageTooLarge},
		{"too long a side", "image/png", pngHeader(2561, 1), ErrImageTooLarge},
		{"huge", "image/png", pngHeader(100_000, 100_000), ErrImageTooLarge},
		{"other type", "image/gif", good, ErrInvalidImage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Reencode(tt.data, tt.kind)
			if !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			if tt.want != nil {
				return
			}
			if bytes.Contains(got, []byte{0xff, 0xe1}) || bytes.Contains(got, []byte("GPS")) {
				t.Error("the metadata survived")
			}
			c, err := jpeg.DecodeConfig(bytes.NewReader(got))
			if err != nil || c.Width != 40 || c.Height != 30 {
				t.Errorf("result = %+v, %v", c, err)
			}
		})
	}
}

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "media"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func files(t *testing.T, s *Store) []string {
	t.Helper()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func add(s *Store, data string) (id string, err error) {
	err = s.Add(context.Background(), []byte(data), func(made string) error {
		id = made
		return nil
	})
	return id, err
}

func TestAddAndRead(t *testing.T) {
	s := testStore(t)
	id, err := add(s, "bytes")
	if err != nil || !ValidID(id) {
		t.Fatalf("Add = %q, %v", id, err)
	}
	f, _, err := s.Photo(id)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err != nil || string(got) != "bytes" {
		t.Fatalf("read %q, %v", got, err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	for path, want := range map[string]os.FileMode{s.dir: 0o700, s.path(id): 0o600} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: mode %v, %v; want %v", path, info.Mode().Perm(), err, want)
		}
	}
}

func TestPhotoRefusesOtherNames(t *testing.T) {
	s := testStore(t)
	// A file outside the directory that a traversal would reach.
	if err := os.WriteFile(filepath.Join(s.dir, "..", "live.jpg"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{
		"", "..", "../live", `..\live`, strings.Repeat("A", 25), strings.Repeat("a", 26),
		"../" + strings.Repeat("A", 23), strings.Repeat("A", 26),
	} {
		if _, _, err := s.Photo(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Photo(%q) = %v", id, err)
		}
	}
}

func TestFailedCommitLeavesNoFile(t *testing.T) {
	s := testStore(t)
	boom := errors.New("boom")
	if err := s.Add(context.Background(), []byte("x"), func(string) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("Add = %v", err)
	}
	if got := files(t, s); len(got) != 0 {
		t.Fatalf("left %v", got)
	}
}

func TestFull(t *testing.T) {
	tests := []struct {
		name  string
		count int
		bytes int64
	}{
		{"photos", 2, MaxBytes},
		{"bytes", MaxPhotos, 11},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := testStore(t)
			s.maxPhotos, s.maxBytes = tt.count, tt.bytes
			for range 2 {
				if _, err := add(s, "12345"); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := add(s, "12345"); !errors.Is(err, ErrFull) {
				t.Fatalf("Add to a full store = %v", err)
			}
			if got := files(t, s); len(got) != 2 {
				t.Fatalf("files = %v", got)
			}
		})
	}
}

func TestSweep(t *testing.T) {
	s := testStore(t)
	kept, err := add(s, "kept")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := add(s, "orphan"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"upload-123.tmp", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(s.dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	boom := errors.New("boom")
	err = s.Sweep(context.Background(), func(context.Context) ([]string, error) { return nil, boom })
	if !errors.Is(err, boom) || len(files(t, s)) != 4 {
		t.Fatalf("a sweep that cannot tell = %v, files %v", err, files(t, s))
	}
	err = s.Sweep(context.Background(), func(context.Context) ([]string, error) { return []string{kept}, nil })
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(files(t, s), " "); len(files(t, s)) != 2 || !strings.Contains(got, kept) ||
		!strings.Contains(got, "notes.txt") {
		t.Fatalf("files = %v", got)
	}
}

// A sweep that starts while a photo is being added waits for it.
func TestSweepDuringUpload(t *testing.T) {
	s := testStore(t)
	var used []string
	swept := make(chan error, 1)
	err := s.Add(context.Background(), []byte("x"), func(id string) error {
		go func() {
			swept <- s.Sweep(context.Background(), func(context.Context) ([]string, error) { return used, nil })
		}()
		used = []string{id}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-swept; err != nil {
		t.Fatal(err)
	}
	if got := files(t, s); len(got) != 1 {
		t.Fatalf("files = %v", got)
	}
}
