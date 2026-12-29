package store

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

func addService(t *testing.T, p *worship.Planner, title, date string, songs ...string) worship.Service {
	t.Helper()
	s, err := p.Create(context.Background(), title, date)
	if err != nil {
		t.Fatal(err)
	}
	entries := make([]worship.Entry, len(songs))
	for i, id := range songs {
		entries[i] = worship.Entry{SongID: id}
	}
	s, err = p.Update(context.Background(), s.ID, s.Version, title, date, entries)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func itemIDs(s worship.Service) []string {
	var ids []string
	for _, i := range s.Items {
		ids = append(ids, i.ID)
	}
	return ids
}

func TestServiceReorderKeepsIDs(t *testing.T) {
	ctx := context.Background()
	s, l := newLibrary(t)
	p := worship.New(s)
	a, b := addSong(t, l, "A inventada", "", "um"), addSong(t, l, "B inventada", "", "dois\n\ntrês")
	service := addService(t, p, "Culto", "2026-01-04", a.ID, b.ID, a.ID)
	ids := itemIDs(service)
	if len(ids) != 3 || ids[0] == ids[2] || service.Version != 2 {
		t.Fatalf("service = %+v", service)
	}

	moved, err := p.Update(ctx, service.ID, 2, "Culto", "2026-01-04", []worship.Entry{
		{ID: ids[2], SongID: a.ID}, {ID: ids[1], SongID: b.ID}, {SongID: b.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := itemIDs(moved)
	if len(got) != 3 || got[0] != ids[2] || got[1] != ids[1] || slices.Contains(ids, got[2]) {
		t.Fatalf("ids = %q after %q", got, ids)
	}

	// A corrected lyric is seen at once.
	if _, _, err := l.Update(ctx, b.ID, 1, "B nova", "", "quatro"); err != nil {
		t.Fatal(err)
	}
	read, err := p.Get(ctx, service.ID)
	if err != nil || read.Items[1].Title != "B nova" || len(read.Items[1].Slides) != 1 ||
		read.Items[2].Slides[0].Text != "quatro" {
		t.Fatalf("Get = %+v, %v", read, err)
	}

	// A refused change changes nothing.
	for _, entries := range [][]worship.Entry{
		{{SongID: a.ID}, {SongID: "missing"}},
		{{ID: ids[0], SongID: a.ID}}, // removed above
		{{ID: got[0], SongID: a.ID}, {ID: got[0], SongID: a.ID}},
	} {
		if _, err := p.Update(ctx, service.ID, 3, "Outro", "2026-01-04", entries); !errors.Is(err, library.ErrInvalid) {
			t.Errorf("Update(%v) = %v, want invalid input", entries, err)
		}
	}
	after, err := p.Get(ctx, service.ID)
	if err != nil || after.Version != 3 || after.Title != "Culto" || !slices.Equal(itemIDs(after), got) {
		t.Fatalf("after refusals = %+v, %v", after, err)
	}

	// An item id belongs to one service.
	other := addService(t, p, "Outro", "2026-01-11", a.ID)
	if _, err := p.Update(ctx, other.ID, 2, "Outro", "2026-01-11",
		[]worship.Entry{{ID: got[0], SongID: a.ID}}); !errors.Is(err, library.ErrInvalid) {
		t.Errorf("foreign id = %v", err)
	}
}

func TestServiceConcurrentUpdates(t *testing.T) {
	ctx := context.Background()
	s, l := newLibrary(t)
	p := worship.New(s)
	song := addSong(t, l, "A inventada", "", "um")
	service := addService(t, p, "Culto", "2026-01-04")

	var wg sync.WaitGroup
	results := make([]error, 8)
	for i := range results {
		wg.Go(func() {
			_, results[i] = p.Update(ctx, service.ID, 2, "Culto", "2026-01-04", []worship.Entry{{SongID: song.ID}})
		})
	}
	wg.Wait()
	won := 0
	for _, err := range results {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, worship.ErrStale):
			t.Errorf("error = %v", err)
		}
	}
	got, err := p.Get(ctx, service.ID)
	if won != 1 || err != nil || got.Version != 3 || len(got.Items) != 1 {
		t.Fatalf("winners = %d, service = %+v, %v", won, got, err)
	}
}

func TestServiceCurrentAndDelete(t *testing.T) {
	ctx := context.Background()
	s, l := newLibrary(t)
	p := worship.New(s)
	song := addSong(t, l, "A inventada", "", "um")
	old := addService(t, p, "Antigo", "2026-01-04", song.ID)
	newer := addService(t, p, "Novo", "2026-01-11")

	if _, err := s.CurrentService(ctx); !errors.Is(err, worship.ErrNotFound) {
		t.Fatalf("current = %v, want none", err)
	}
	for _, id := range []string{newer.ID, old.ID} {
		if err := p.Choose(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Choose(ctx, "missing"); !errors.Is(err, worship.ErrNotFound) {
		t.Errorf("Choose(missing) = %v", err)
	}
	current, err := s.CurrentService(ctx)
	if err != nil || current.ID != old.ID || !current.Current || len(current.Items) != 1 {
		t.Fatalf("current = %+v, %v", current, err)
	}
	list, more, err := p.List(ctx, 1, 0)
	if err != nil || !more || len(list) != 1 || list[0].ID != newer.ID || list[0].Current {
		t.Fatalf("List = %+v, %v, %v", list, more, err)
	}

	if err := p.Delete(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CurrentService(ctx); !errors.Is(err, worship.ErrNotFound) {
		t.Errorf("current after delete = %v, want none", err)
	}
	if got := queryStrings(t, s, "SELECT COUNT(*) FROM service_items"); !slices.Equal(got, []string{"0"}) {
		t.Errorf("items left = %q", got)
	}
	if err := p.Delete(ctx, old.ID); !errors.Is(err, worship.ErrNotFound) {
		t.Errorf("second Delete = %v", err)
	}
	// Nothing uses the song any more.
	if err := l.Delete(ctx, song.ID); err != nil {
		t.Errorf("deleting the song = %v", err)
	}
}

func TestSongInUse(t *testing.T) {
	ctx := context.Background()
	s, l := newLibrary(t)
	p := worship.New(s)
	song := addSong(t, l, "A inventada", "", "um")
	addService(t, p, "Culto", "2026-01-04", song.ID)
	if err := l.Delete(ctx, song.ID); !errors.Is(err, library.ErrInUse) {
		t.Fatalf("Delete = %v, want in use", err)
	}

	// An add and a delete at the same time: exactly one of them wins.
	for range 20 {
		song := addSong(t, l, "B inventada", "", "dois")
		service := addService(t, p, "Culto", "2026-01-04")
		var addErr, deleteErr error
		var wg sync.WaitGroup
		wg.Go(func() {
			_, addErr = p.Update(ctx, service.ID, 2, "Culto", "2026-01-04", []worship.Entry{{SongID: song.ID}})
		})
		wg.Go(func() { deleteErr = l.Delete(ctx, song.ID) })
		wg.Wait()
		added := addErr == nil && errors.Is(deleteErr, library.ErrInUse)
		deleted := deleteErr == nil && errors.Is(addErr, library.ErrInvalid)
		if !added && !deleted {
			t.Fatalf("add = %v, delete = %v", addErr, deleteErr)
		}
	}
}

func TestServicesFull(t *testing.T) {
	s, _ := newLibrary(t)
	service := worship.Service{ID: "a", Title: "t", Date: "2026-01-04", Version: 1}
	if err := s.CreateService(context.Background(), service, 1); err != nil {
		t.Fatal(err)
	}
	service.ID = "b"
	if err := s.CreateService(context.Background(), service, 1); !errors.Is(err, worship.ErrFull) {
		t.Errorf("error = %v, want full", err)
	}
}
