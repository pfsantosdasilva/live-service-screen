// Package library keeps the songs of the church and turns their lyrics into
// slides.
package library

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/pfsantosdasilva/live-service-screen/internal/control"
)

const (
	// MaxSongs is how many songs the library holds.
	MaxSongs = 5000
	// MaxTitleLen bounds a title and an author, in bytes.
	MaxTitleLen = 200
	// MaxQueryLen bounds a search, in bytes.
	MaxQueryLen = 200

	// storeTimeout bounds a call, so that a phone is not left waiting.
	storeTimeout = 3 * time.Second
)

var (
	// ErrNotFound says that there is no song with that id.
	ErrNotFound = errors.New("library: no such song")
	// ErrStale says that the song changed since the version that was edited.
	ErrStale = errors.New("library: the song changed")
	// ErrFull says that no more songs fit.
	ErrFull = errors.New("library: the library is full")
	// ErrInUse says that a service still has the song.
	ErrInUse = errors.New("library: the song is in a service")
	// ErrInvalid matches every InputError.
	ErrInvalid = errors.New("library: invalid input")
	// ErrTooLarge says that the lyrics are longer than MaxLyricsLen.
	ErrTooLarge = errors.New("library: the lyrics are too long")
)

// InputError names the field that was refused and why. It never repeats the
// value.
type InputError struct{ Field, Reason string }

func (e *InputError) Error() string { return e.Field + " " + e.Reason }

// Is makes errors.Is(err, ErrInvalid) true.
func (e *InputError) Is(target error) bool { return target == ErrInvalid }

// Song is one song as it is stored.
type Song struct {
	ID        string
	Title     string
	Author    string
	Lyrics    string // as pasted
	Version   int64  // grows with every change
	UpdatedAt time.Time
}

// Summary is what a list of songs shows.
type Summary struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Author  string `json:"author"`
	Version int64  `json:"version"`
}

// Index is the folded text of a song that searches look in.
type Index struct {
	Title string
	All   string // title, author and lyrics
}

// Store keeps the songs.
type Store interface {
	// CreateSong fails with ErrFull if there are already limit songs.
	CreateSong(ctx context.Context, s Song, ix Index, limit int) error
	Song(ctx context.Context, id string) (Song, error)
	// UpdateSong replaces the song if its version is still expected, and
	// returns it with its new version. Otherwise it fails with ErrStale and
	// returns the current song.
	UpdateSong(ctx context.Context, s Song, ix Index, expected int64) (Song, error)
	DeleteSong(ctx context.Context, id string) error
	// SearchSongs returns the songs that contain every word, those with all
	// words in the title first, then by title.
	SearchSongs(ctx context.Context, words []string, limit, offset int) ([]Summary, error)
}

// Service validates what goes into the store.
type Service struct {
	store Store
}

// New returns a Service.
func New(store Store) *Service {
	return &Service{store: store}
}

// Create saves a new song and returns it with its slides.
func (s *Service) Create(ctx context.Context, title, author, lyrics string) (Song, []control.Slide, error) {
	song, slides, err := check(title, author, lyrics)
	if err != nil {
		return Song{}, nil, err
	}
	// 26 letters and digits, which live.State accepts as an item id.
	song.ID, song.Version, song.UpdatedAt = rand.Text(), 1, time.Now().UTC()
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	if err := s.store.CreateSong(ctx, song, index(song), MaxSongs); err != nil {
		return Song{}, nil, fmt.Errorf("library: saving a song: %w", err)
	}
	return song, slides, nil
}

// Get returns a song and its slides.
func (s *Service) Get(ctx context.Context, id string) (Song, []control.Slide, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	song, err := s.store.Song(ctx, id)
	if err != nil {
		return Song{}, nil, fmt.Errorf("library: reading a song: %w", err)
	}
	return withSlides(song)
}

// Update replaces a song that is still at version. With ErrStale it returns the
// current song and its slides.
func (s *Service) Update(ctx context.Context, id string, version int64, title, author, lyrics string) (Song, []control.Slide, error) {
	song, slides, err := check(title, author, lyrics)
	if err != nil {
		return Song{}, nil, err
	}
	song.ID, song.UpdatedAt = id, time.Now().UTC()
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	saved, err := s.store.UpdateSong(ctx, song, index(song), version)
	switch {
	case errors.Is(err, ErrStale):
		current, currentSlides, slidesErr := withSlides(saved)
		if slidesErr != nil {
			return Song{}, nil, slidesErr
		}
		return current, currentSlides, ErrStale
	case err != nil:
		return Song{}, nil, fmt.Errorf("library: saving a song: %w", err)
	}
	return saved, slides, nil
}

// Delete removes a song.
func (s *Service) Delete(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	if err := s.store.DeleteSong(ctx, id); err != nil {
		return fmt.Errorf("library: deleting a song: %w", err)
	}
	return nil
}

// Search returns up to limit songs that contain every word of query, and
// whether there are more after them.
func (s *Service) Search(ctx context.Context, query string, limit, offset int) ([]Summary, bool, error) {
	if len(query) > MaxQueryLen {
		return nil, false, &InputError{"query", fmt.Sprintf("is longer than %d bytes", MaxQueryLen)}
	}
	words := strings.Fields(fold(query))
	// A query of punctuation alone finds nothing, not everything.
	if len(words) == 0 && strings.TrimSpace(query) != "" {
		return []Summary{}, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	songs, err := s.store.SearchSongs(ctx, words, limit+1, offset)
	if err != nil {
		return nil, false, fmt.Errorf("library: searching: %w", err)
	}
	if len(songs) > limit {
		return songs[:limit], true, nil
	}
	return songs, false, nil
}

func withSlides(song Song) (Song, []control.Slide, error) {
	slides, err := Slides(song.Lyrics)
	if err != nil {
		// Not the caller's input: it must not look like it.
		return Song{}, nil, errors.New("library: stored song " + song.ID + ": " + err.Error())
	}
	return song, slides, nil
}

// check validates the fields and returns the song they make.
func check(title, author, lyrics string) (Song, []control.Slide, error) {
	title, err := OneLine("title", title)
	if err != nil {
		return Song{}, nil, err
	}
	if title == "" {
		return Song{}, nil, &InputError{"title", "is empty"}
	}
	author, err = OneLine("author", author)
	if err != nil {
		return Song{}, nil, err
	}
	slides, err := Slides(lyrics)
	if err != nil {
		return Song{}, nil, err
	}
	if len(slides) == 0 {
		return Song{}, nil, &InputError{"lyrics", "have no text"}
	}
	return Song{Title: title, Author: author, Lyrics: lyrics}, slides, nil
}

// OneLine tidies a one-line field of at most MaxTitleLen bytes, or says why it
// is refused with an InputError.
func OneLine(field, v string) (string, error) {
	v = strings.TrimSpace(v)
	switch {
	case len(v) > MaxTitleLen:
		return "", &InputError{field, fmt.Sprintf("is longer than %d bytes", MaxTitleLen)}
	case !utf8.ValidString(v) || strings.ContainsFunc(v, unicode.IsControl):
		return "", &InputError{field, "has characters that are not allowed"}
	}
	return v, nil
}

func index(s Song) Index {
	return Index{Title: fold(s.Title), All: fold(s.Title + "\n" + s.Author + "\n" + s.Lyrics)}
}

// Adopt checks a song copied from another server, keeping its id, version and
// time, and returns it as stored with what searches look in.
func Adopt(s Song) (Song, Index, error) {
	song, _, err := check(s.Title, s.Author, s.Lyrics)
	if err != nil {
		return Song{}, Index{}, err
	}
	song.ID, song.Version, song.UpdatedAt = s.ID, s.Version, s.UpdatedAt
	return song, index(song), nil
}
