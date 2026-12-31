package store

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/replica"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

// onlineLibrary is a store with a song in the current service, which also has
// a passage and an announcement.
func onlineLibrary(t *testing.T) *Store {
	t.Helper()
	db, l := newLibrary(t)
	song := addSong(t, l, "Música de exemplo", "Autora", "Linha de exemplo")
	p := worship.New(db)
	service := addService(t, p, "Culto", "2026-01-04")
	if _, err := p.Update(t.Context(), service.ID, service.Version, "Culto", "2026-01-04", []worship.Entry{
		{SongID: song.ID}, {Reference: "João 3:16"},
		{Announcement: &worship.Announcement{Title: "Aviso", Text: "Texto de exemplo"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := p.Choose(t.Context(), service.ID); err != nil {
		t.Fatal(err)
	}
	return db
}

func snapshotOf(t *testing.T, s *Store) (replica.Snapshot, string) {
	t.Helper()
	snapshot, etag, err := s.ReplicaSnapshot(t.Context(), replica.MaxSize)
	if err != nil {
		t.Fatal(err)
	}
	cheap, err := s.ReplicaETag(t.Context())
	if err != nil || cheap != etag {
		t.Fatalf("ReplicaETag = %s, %v, want %s", cheap, err, etag)
	}
	return snapshot, etag
}

func emptyStore(t *testing.T) *Store {
	t.Helper()
	db, err := Open(t.Context(), filepath.Join(t.TempDir(), "laptop.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestReplicaCopy(t *testing.T) {
	online, laptop := onlineLibrary(t), emptyStore(t)
	snapshot, etag := snapshotOf(t, online)

	// What the laptop has of its own must survive.
	l := library.New(laptop)
	gone := addSong(t, l, "Só aqui", "", "Linha de exemplo")
	addService(t, worship.New(laptop), "Só aqui", "2026-01-01")
	execSQL(t, laptop, "INSERT INTO accounts VALUES ('lider', 'h', 1)")
	execSQL(t, laptop, "INSERT INTO sessions VALUES (x'00', 'lider', 1, 2)")
	addEntry(t, laptop, "2026-01-04", "old", "item", 1, "2000-01-01")

	if err := laptop.ApplyReplica(t.Context(), snapshot, etag); err != nil {
		t.Fatal(err)
	}
	got, gotTag := snapshotOf(t, laptop)
	if gotTag != etag || !reflect.DeepEqual(got, snapshot) {
		t.Fatalf("copy = %+v (%s), want %+v (%s)", got, gotTag, snapshot, etag)
	}
	if applied, err := laptop.ReplicaApplied(t.Context()); err != nil || applied != etag {
		t.Fatalf("applied = %s, %v", applied, err)
	}
	if _, _, err := l.Get(t.Context(), gone.ID); !errors.Is(err, library.ErrNotFound) {
		t.Fatalf("a song deleted online is still here: %v", err)
	}
	// Searched without accents, so the index was made.
	if found, _, err := l.Search(t.Context(), "musica", 10, 0); err != nil || len(found) != 1 {
		t.Fatalf("search = %v, %v", found, err)
	}
	for _, table := range []string{"accounts", "sessions", "history"} {
		var n int
		if err := laptop.db.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("%s: %d rows, %v", table, n, err)
		}
	}
}

func TestReplicaRefused(t *testing.T) {
	online, laptop := onlineLibrary(t), onlineLibrary(t)
	_, before := snapshotOf(t, laptop)

	tests := map[string]func(s *replica.Snapshot){
		"empty":                   func(s *replica.Snapshot) { *s = replica.Snapshot{} },
		"song with no lyrics":     func(s *replica.Snapshot) { s.Songs[0].Lyrics = "" },
		"song with a bad id":      func(s *replica.Snapshot) { s.Songs[0].ID = "a b" },
		"repeated song":           func(s *replica.Snapshot) { s.Songs = append(s.Songs, s.Songs[0]) },
		"version zero":            func(s *replica.Snapshot) { s.Services[0].Version = 0 },
		"bad date":                func(s *replica.Snapshot) { s.Services[0].Date = "soon" },
		"unknown kind":            func(s *replica.Snapshot) { s.Services[0].Items[0].Kind = "video" },
		"unknown song":            func(s *replica.Snapshot) { s.Songs = nil },
		"bad passage":             func(s *replica.Snapshot) { s.Services[0].Items[1].Reference = "nowhere" },
		"repeated item":           func(s *replica.Snapshot) { s.Services[0].Items[1].ID = s.Services[0].Items[0].ID },
		"unknown current service": func(s *replica.Snapshot) { s.Current = "other" },
	}
	for name, spoil := range tests {
		t.Run(name, func(t *testing.T) {
			snapshot, etag := snapshotOf(t, online)
			spoil(&snapshot)
			if err := laptop.ApplyReplica(t.Context(), snapshot, etag); err == nil {
				t.Fatal("accepted")
			}
			if _, after := snapshotOf(t, laptop); after != before {
				t.Fatal("the copy changed")
			}
		})
	}

	// A failure halfway through changes nothing either.
	execSQL(t, laptop, "CREATE TRIGGER stop BEFORE INSERT ON service_items BEGIN SELECT RAISE(ABORT, 'stop'); END")
	snapshot, etag := snapshotOf(t, online)
	if err := laptop.ApplyReplica(t.Context(), snapshot, etag); err == nil {
		t.Fatal("no error from the failing insert")
	}
	if _, after := snapshotOf(t, laptop); after != before {
		t.Fatal("half a snapshot was applied")
	}

	if err := emptyStore(t).ApplyReplica(t.Context(), replica.Snapshot{}, `"e"`); err != nil {
		t.Fatalf("an empty library onto an empty copy: %v", err)
	}
}

func TestReplicaLimits(t *testing.T) {
	online := onlineLibrary(t)
	if _, _, err := online.ReplicaSnapshot(t.Context(), 20); !errors.Is(err, replica.ErrTooLarge) {
		t.Fatalf("error = %v, want too large", err)
	}
	snapshot, _ := snapshotOf(t, online)
	if _, err := replica.Encode(snapshot, 100); !errors.Is(err, replica.ErrTooLarge) {
		t.Fatalf("error = %v, want too large", err)
	}
	// A reader takes no write lock.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	tx, err := online.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, _, err := online.ReplicaSnapshot(ctx, replica.MaxSize); err != nil {
		t.Fatalf("reading while another writes: %v", err)
	}
}
