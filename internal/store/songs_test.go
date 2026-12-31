package store

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/pfsantosdasilva/live-service-screen/internal/library"
)

func newLibrary(t *testing.T) (*Store, *library.Service) {
	t.Helper()
	s := openStore(t, filepath.Join(t.TempDir(), "live.db"))
	return s, library.New(s)
}

// fields is a song confirmed as public domain, as a service needs it, unless it
// has no author.
func fields(title, author, lyrics string) library.Fields {
	f := library.Fields{Title: title, Author: author, Lyrics: lyrics}
	if author != "" {
		f.Source, f.PublicDomain = "fonte inventada", true
	}
	return f
}

func addSong(t *testing.T, l *library.Service, title, author, lyrics string) library.Song {
	t.Helper()
	song, _, err := l.Create(context.Background(), fields(title, author, lyrics))
	if err != nil {
		t.Fatal(err)
	}
	return song
}

func TestSongs(t *testing.T) {
	ctx := context.Background()
	s, l := newLibrary(t)
	song := addSong(t, l, "Hino inventado", "Autoria", "a\nb")

	got, slides, err := l.Get(ctx, song.ID)
	if err != nil || got != song || len(slides) != 1 {
		t.Fatalf("Get = %+v, %v, %v; want %+v", got, slides, err, song)
	}
	updated, _, err := l.Update(ctx, song.ID, 1, fields("Outro", "", "c"))
	if err != nil || updated.Version != 2 {
		t.Fatalf("Update = %+v, %v", updated, err)
	}
	current, slides, err := l.Update(ctx, song.ID, 1, fields("Terceiro", "", "d"))
	if !errors.Is(err, library.ErrStale) || current != updated || len(slides) != 1 {
		t.Fatalf("stale Update = %+v, %v", current, err)
	}
	// The search index follows the change.
	for word, want := range map[string]int{"inventado": 0, "outro": 1, "terceiro": 0} {
		found, _, err := l.Search(ctx, word, 10, 0)
		if err != nil || len(found) != want {
			t.Errorf("Search(%s) = %v, %v; want %d", word, found, err, want)
		}
	}
	if err := l.Delete(ctx, song.ID); err != nil {
		t.Fatal(err)
	}
	_, _, getErr := l.Get(ctx, song.ID)
	_, _, updateErr := l.Update(ctx, song.ID, 2, fields("x", "", "x"))
	for _, err := range []error{getErr, updateErr, l.Delete(ctx, song.ID)} {
		if !errors.Is(err, library.ErrNotFound) {
			t.Errorf("error = %v, want not found", err)
		}
	}

	if err := s.CreateSong(ctx, library.Song{ID: "one"}, library.Index{}, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSong(ctx, library.Song{ID: "two"}, library.Index{}, 1); !errors.Is(err, library.ErrFull) {
		t.Fatalf("over the limit: error = %v", err)
	}
}

func TestConcurrentSongUpdates(t *testing.T) {
	ctx := context.Background()
	_, l := newLibrary(t)
	song := addSong(t, l, "Hino", "", "a")

	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { _, _, errs[i] = l.Update(ctx, song.ID, 1, fields("Novo", "", "b")) })
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, library.ErrStale):
			t.Errorf("error = %v", err)
		}
	}
	if won != 1 {
		t.Fatalf("%d updates won, want 1", won)
	}
}

func TestSongSearch(t *testing.T) {
	ctx := context.Background()
	s, l := newLibrary(t)
	addSong(t, l, "Águas", "", "a graça chegou")
	addSong(t, l, "Zelo", "Maria", "outra letra, 100% inventada")
	addSong(t, l, "Graça e paz", "", "linha_um")
	addSong(t, l, "Antes", "José", "sem a palavra")

	titles := func(query string, limit, offset int) ([]string, bool) {
		t.Helper()
		songs, more, err := l.Search(ctx, query, limit, offset)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, song := range songs {
			out = append(out, song.Title)
		}
		return out, more
	}
	for query, want := range map[string][]string{
		"":            {"Águas", "Antes", "Graça e paz", "Zelo"},
		"graca":       {"Graça e paz", "Águas"}, // the title match first
		"GRAÇA chego": {"Águas"},
		"jose":        {"Antes"},
		"100%":        {"Zelo"},
		"linha_um":    {"Graça e paz"},
		"%":           {},
		"_":           {},
		"nada":        {},
	} {
		if got, _ := titles(query, 10, 0); !slices.Equal(got, want) {
			t.Errorf("Search(%q) = %q, want %q", query, got, want)
		}
	}
	if got, more := titles("", 3, 0); len(got) != 3 || !more {
		t.Errorf("first page = %q, %v", got, more)
	}
	if got, more := titles("", 3, 3); !slices.Equal(got, []string{"Zelo"}) || more {
		t.Errorf("second page = %q, %v", got, more)
	}
	// The store escapes what LIKE would read as a wildcard.
	for _, word := range []string{"%", "_", `\`} {
		songs, err := s.SearchSongs(ctx, []string{word}, 10, 0)
		if err != nil || len(songs) != 0 {
			t.Errorf("SearchSongs(%q) = %v, %v", word, songs, err)
		}
	}
}
