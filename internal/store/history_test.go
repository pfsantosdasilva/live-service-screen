package store

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/history"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

func addEntry(t *testing.T, s *Store, day, service, item string, second int, keepFrom string) {
	t.Helper()
	err := s.AddHistory(context.Background(), history.Entry{
		Day: day, ServiceID: service, ServiceTitle: "Culto " + service, ServiceDate: day,
		ItemID: item, Kind: worship.KindSong, Title: item, SongID: "song-" + item,
		ShownAt: time.Unix(int64(second), 0),
	}, keepFrom)
	if err != nil {
		t.Fatal(err)
	}
}

// summary writes each element of a list as "day service items".
func summary(t *testing.T, s *Store, limit, offset int) []string {
	t.Helper()
	list, err := s.ListHistory(context.Background(), limit, offset)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, v := range list {
		line := v.Day + " " + v.ServiceID
		for _, i := range v.Items {
			line += " " + i.Title
		}
		out = append(out, line)
	}
	return out
}

func TestHistory(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "live.db"))
	addEntry(t, s, "2026-01-04", "s", "b", 10, "")
	addEntry(t, s, "2026-01-04", "s", "a", 20, "")
	addEntry(t, s, "2026-01-04", "s", "b", 30, "") // going back adds nothing
	addEntry(t, s, "2026-01-04", "t", "c", 40, "")
	addEntry(t, s, "2026-01-11", "s", "a", 50, "") // another day does

	all := []string{"2026-01-11 s a", "2026-01-04 t c", "2026-01-04 s b a"}
	if got := summary(t, s, 10, 0); !slices.Equal(got, all) {
		t.Fatalf("history = %q", got)
	}
	if got := summary(t, s, 1, 2); !slices.Equal(got, all[2:]) {
		t.Errorf("third page = %q", got)
	}
	list, _ := s.ListHistory(context.Background(), 10, 0)
	if got := list[2]; got.Title != "Culto s" || got.Date != "2026-01-04" || got.Items[0].SongID != "song-b" ||
		got.Items[0].ShownAt.Unix() != 10 {
		t.Errorf("first shown = %+v", got)
	}

	addEntry(t, s, "2028-01-11", "s", "a", 60, "2026-01-11")
	if got := summary(t, s, 10, 0); !slices.Equal(got, []string{"2028-01-11 s a", all[0]}) {
		t.Errorf("after retention = %q", got)
	}
}

func TestCopyService(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, filepath.Join(t.TempDir(), "live.db"))
	execSQL(t, s, `INSERT INTO songs
		(id, title, author, lyrics, public_domain, version, updated_at, search_title, search)
		VALUES ('a', 'A inventada', '', 'um', 1, 1, 0, 'a inventada', 'um')`)
	p := worship.New(s)
	old, err := p.Create(ctx, "Culto", "2026-01-04")
	if err != nil {
		t.Fatal(err)
	}
	old, err = p.Update(ctx, old.ID, 1, "Culto", "2026-01-04", []worship.Entry{
		{SongID: "a"}, {Reference: "Salmo 23"},
		{Announcement: &worship.Announcement{Title: "Ensaio", Text: "sábado"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Choose(ctx, old.ID); err != nil {
		t.Fatal(err)
	}

	got, err := p.Copy(ctx, old.ID, "Outro", "2026-01-11")
	if err != nil || got.ID == old.ID || got.Title != "Outro" || got.Date != "2026-01-11" || got.Version != 1 ||
		got.Current || len(got.Items) != 3 {
		t.Fatalf("copy = %+v, %v", got, err)
	}
	for i, item := range got.Items {
		was := old.Items[i]
		if item.ID == was.ID || item.Kind != was.Kind || item.SongID != was.SongID ||
			item.Reference != was.Reference || item.Title != was.Title || item.Text != was.Text {
			t.Errorf("item %d = %+v, was %+v", i, item, was)
		}
	}
	if _, err := p.Update(ctx, got.ID, 1, "Outro", "2026-01-11", nil); err != nil {
		t.Fatal(err)
	}
	after, err := p.Get(ctx, old.ID)
	if err != nil || after.Version != old.Version || !after.Current || !slices.Equal(itemIDs(after), itemIDs(old)) {
		t.Errorf("old one = %+v, %v", after, err)
	}

	if _, err := p.Copy(ctx, "x", "Outro", "2026-01-11"); !errors.Is(err, worship.ErrNotFound) {
		t.Errorf("unknown = %v", err)
	}
	full := worship.Service{ID: "new", Title: "t", Date: "2026-01-11", Version: 1}
	if _, err := s.CopyService(ctx, old.ID, full, 2); !errors.Is(err, worship.ErrFull) {
		t.Errorf("full = %v", err)
	}
}

// A database from before the history keeps its services when it is upgraded.
func TestHistoryMigrationKeepsServices(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "live.db")
	old := fstest.MapFS{}
	names, err := embedded.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range names {
		if strings.HasPrefix(e.Name(), "0007") {
			break
		}
		body, err := embedded.ReadFile("migrations/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		old[e.Name()] = &fstest.MapFile{Data: body}
	}
	s, err := open(ctx, path, old)
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, s, `
		INSERT INTO services VALUES ('s', 'Culto', '2026-01-04', 2, 0);
		INSERT INTO service_items VALUES ('s', 'i', 0, 'bible', NULL, 'Salmo 23', NULL, NULL);
		INSERT INTO current_service VALUES (1, 's');`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s = openStore(t, path)
	got, err := worship.New(s).Get(ctx, "s")
	if err != nil || !got.Current || !slices.Equal(itemIDs(got), []string{"i"}) {
		t.Fatalf("after the upgrade = %+v, %v", got, err)
	}
	addEntry(t, s, "2026-01-04", "s", "i", 1, "")
	if got := summary(t, s, 10, 0); len(got) != 1 {
		t.Errorf("history = %q", got)
	}
}

// Ids are never used again, or a row could pass for one already sent.
func TestHistorySent(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "live.db"))
	ctx := context.Background()
	unsent := func() ([]history.Entry, int64) {
		t.Helper()
		entries, last, err := s.UnsentHistory(ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		return entries, last
	}
	addEntry(t, s, "2026-01-04", "s", "a", 10, "")
	addEntry(t, s, "2026-01-04", "s", "b", 20, "")
	entries, last := unsent()
	if len(entries) != 2 || entries[0].ItemID != "a" || entries[0].ShownAt.Unix() != 10 || entries[1].SongID != "song-b" {
		t.Fatalf("unsent = %+v", entries)
	}
	if err := s.HistorySent(ctx, last); err != nil {
		t.Fatal(err)
	}
	// Retention removes all, the newest too.
	addEntry(t, s, "2029-01-07", "s", "c", 30, "2027-01-07")
	if entries, _ := unsent(); len(entries) != 1 || entries[0].ItemID != "c" {
		t.Fatalf("after retention, unsent = %+v", entries)
	}
}
