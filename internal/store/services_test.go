package store

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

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
	a, b := addSong(t, l, "A inventada", "Autoria", "um"), addSong(t, l, "B inventada", "Autoria", "dois\n\ntrês")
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
	if _, _, err := l.Update(ctx, b.ID, 1, fields("B nova", "", "quatro")); err != nil {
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
	song := addSong(t, l, "A inventada", "Autoria", "um")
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
	song := addSong(t, l, "A inventada", "Autoria", "um")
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
	song := addSong(t, l, "A inventada", "Autoria", "um")
	addService(t, p, "Culto", "2026-01-04", song.ID)
	if err := l.Delete(ctx, song.ID); !errors.Is(err, library.ErrInUse) {
		t.Fatalf("Delete = %v, want in use", err)
	}

	// An add and a delete at the same time: exactly one of them wins.
	for range 20 {
		song := addSong(t, l, "B inventada", "Autoria", "dois")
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

func TestPassageItems(t *testing.T) {
	ctx := context.Background()
	s, l := newLibrary(t)
	p := worship.New(s)
	song := addSong(t, l, "A inventada", "Autoria", "um")
	service := addService(t, p, "Culto", "2026-01-04", song.ID)
	saved, err := p.Update(ctx, service.ID, 2, "Culto", "2026-01-04", []worship.Entry{
		{Reference: "sl 23:1"}, {ID: service.Items[0].ID, SongID: song.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := queryStrings(t, s, "SELECT reference FROM service_items WHERE kind = 'bible'"); !slices.Equal(got,
		[]string{"Salmo 23:1"}) || saved.Items[0].Title != "Salmo 23:1" || len(saved.Items[0].Slides) != 1 {
		t.Fatalf("stored %q, service = %+v", got, saved)
	}

	// The database refuses an item that is neither one thing nor the other.
	for _, values := range []string{
		"'bible', NULL, NULL",
		"'bible', '" + song.ID + "', 'Salmo 23'",
		"'song', '" + song.ID + "', 'Salmo 23'",
		"'song', NULL, NULL",
	} {
		_, err := s.db.ExecContext(ctx, "INSERT INTO service_items (service_id, id, position, kind, song_id, reference) "+ //nolint:gosec
			"VALUES ('"+service.ID+"', 'x', 9, "+values+")")
		if err == nil || !strings.Contains(err.Error(), "CHECK") {
			t.Errorf("insert %s = %v, want a failed check", values, err)
		}
	}
}

func TestAnnouncementItems(t *testing.T) {
	ctx := context.Background()
	s, l := newLibrary(t)
	p := worship.New(s)
	song := addSong(t, l, "A inventada", "Autoria", "um")
	service := addService(t, p, "Culto", "2026-01-04", song.ID)
	words := &worship.Announcement{Title: "Ensaio", Text: "sábado\n\nàs 19h"}
	saved, err := p.Update(ctx, service.ID, 2, "Culto", "2026-01-04",
		[]worship.Entry{{Announcement: words}, {ID: service.Items[0].ID, SongID: song.ID}})
	if err != nil {
		t.Fatal(err)
	}
	id := saved.Items[0].ID
	if got := saved.Items[0]; got.Kind != worship.KindAnnouncement || got.Title != "Ensaio" || got.Text != words.Text ||
		len(got.Slides) != 2 || saved.Items[1].Title != "A inventada" {
		t.Fatalf("service = %+v", saved)
	}

	// The words may change under the same id, the kind may not.
	edited, err := p.Update(ctx, service.ID, 3, "Culto", "2026-01-04",
		[]worship.Entry{{ID: id, Announcement: &worship.Announcement{Title: "Novo", Text: "domingo"}}})
	if err != nil || edited.Items[0].ID != id || edited.Items[0].Title != "Novo" || len(edited.Items[0].Slides) != 1 {
		t.Fatalf("edited = %+v, %v", edited, err)
	}
	for _, entry := range []worship.Entry{{ID: id, SongID: song.ID}, {ID: id, Reference: "Sl 23"}} {
		_, err := p.Update(ctx, service.ID, 4, "Culto", "2026-01-04", []worship.Entry{entry})
		if !errors.Is(err, library.ErrInvalid) || !strings.Contains(err.Error(), "change the kind of an id at position 1") {
			t.Errorf("Update(%+v) = %v", entry, err)
		}
	}

	// The database keeps the words with announcements and nowhere else.
	for _, values := range []string{
		"'announcement', NULL, NULL, NULL, NULL",
		"'announcement', NULL, NULL, 't', NULL",
		"'announcement', NULL, NULL, NULL, 'x'",
		"'announcement', '" + song.ID + "', NULL, 't', 'x'",
		"'announcement', NULL, 'Salmo 23', 't', 'x'",
		"'song', '" + song.ID + "', NULL, 't', NULL",
		"'song', '" + song.ID + "', NULL, NULL, 'x'",
		"'bible', NULL, 'Salmo 23', 't', 'x'",
	} {
		_, err := s.db.ExecContext(ctx, "INSERT INTO service_items (service_id, id, position, kind, song_id, reference, title, text) "+ //nolint:gosec
			"VALUES ('"+service.ID+"', 'x', 9, "+values+")")
		if err == nil || !strings.Contains(err.Error(), "CHECK") {
			t.Errorf("insert %s = %v, want a failed check", values, err)
		}
	}
}

// A database with songs and passages keeps them when announcements arrive.
func TestAnnouncementMigrationKeepsItems(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "live.db")
	old := fstest.MapFS{}
	for _, name := range []string{
		"0001_application_id.sql", "0002_accounts_sessions.sql", "0003_songs.sql", "0004_services.sql",
		"0005_bible_items.sql",
	} {
		body, err := embedded.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: body}
	}
	s, err := open(ctx, path, old)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO songs VALUES ('a', 'A inventada', '', 'um', 1, 0, 'a inventada', 'um');
		INSERT INTO services VALUES ('s', 'Culto', '2026-01-04', 2, 0);
		INSERT INTO service_items VALUES ('s', 'i', 0, 'song', 'a', NULL), ('s', 'j', 1, 'bible', NULL, 'Salmo 23');
		INSERT INTO current_service VALUES (1, 's');`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s = openStore(t, path)
	got, err := worship.New(s).Get(ctx, "s")
	if err != nil || !got.Current || !slices.Equal(itemIDs(got), []string{"i", "j"}) ||
		got.Items[0].Title != "A inventada" || got.Items[1].Title != "Salmo 23" || len(got.Items[1].Slides) != 6 {
		t.Fatalf("after the upgrade = %+v, %v", got, err)
	}
	if bad := queryStrings(t, s, "SELECT 'broken' FROM pragma_foreign_key_check"); len(bad) != 0 {
		t.Error("foreign keys are broken")
	}
}

// A database from before passages keeps its services when it is upgraded.
func TestPassageMigrationKeepsItems(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "live.db")
	old := fstest.MapFS{}
	for _, name := range []string{
		"0001_application_id.sql", "0002_accounts_sessions.sql", "0003_songs.sql", "0004_services.sql",
	} {
		body, err := embedded.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: body}
	}
	s, err := open(ctx, path, old)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO songs VALUES ('a', 'A inventada', '', 'um', 1, 0, 'a inventada', 'um');
		INSERT INTO services VALUES ('s', 'Culto', '2026-01-04', 2, 0);
		INSERT INTO service_items VALUES ('s', 'i', 0, 'song', 'a'), ('s', 'j', 1, 'song', 'a');
		INSERT INTO current_service VALUES (1, 's');`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s = openStore(t, path)
	got, err := worship.New(s).Get(ctx, "s")
	if err != nil || !got.Current || !slices.Equal(itemIDs(got), []string{"i", "j"}) ||
		got.Items[1].Kind != worship.KindSong || got.Items[1].Title != "A inventada" {
		t.Fatalf("after the upgrade = %+v, %v", got, err)
	}
	if bad := queryStrings(t, s, "SELECT 'broken' FROM pragma_foreign_key_check"); len(bad) != 0 {
		t.Error("foreign keys are broken")
	}
	// The references between the tables still hold.
	if _, err := s.db.ExecContext(ctx, "DELETE FROM songs WHERE id = 'a'"); err == nil {
		t.Error("a song in a service was deleted")
	}
}
