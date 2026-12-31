package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/replica"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

// shown is the ids of the items that may reach the screens.
func shown(t *testing.T, p *worship.Planner) []string {
	t.Helper()
	order, err := p.Orders().Current(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, item := range order.Items {
		ids = append(ids, item.ID)
	}
	return ids
}

// Songs from before the rule are kept, none of them confirmed, and a laptop
// copies the library again.
func TestPublicDomainMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "live.db")
	old := fstest.MapFS{}
	for _, name := range []string{
		"0001_application_id.sql", "0002_accounts_sessions.sql", "0003_songs.sql", "0004_services.sql",
		"0005_bible_items.sql", "0006_announcement_items.sql", "0007_history.sql", "0008_replica.sql",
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
		INSERT INTO songs VALUES ('a', 'A inventada', 'Autoria', 'um', 1, 0, 'a inventada', 'um');
		INSERT INTO services VALUES ('s', 'Culto', '2026-01-04', 2, 0);
		INSERT INTO service_items (service_id, id, position, kind, song_id) VALUES ('s', 'i', 0, 'song', 'a');
		INSERT INTO service_items (service_id, id, position, kind, reference) VALUES ('s', 'j', 1, 'bible', 'Salmo 23');
		INSERT INTO current_service VALUES (1, 's');
		INSERT INTO replica VALUES (1, '"old"');
		INSERT INTO history VALUES (7, '2026-01-04', 's', 'Culto', '2026-01-04', 'i', 'song', 'A', 'a', '', 1);`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s = openStore(t, path)
	song, err := s.Song(ctx, "a")
	want := library.Fields{Title: "A inventada", Author: "Autoria", Lyrics: "um"}
	if err != nil || song.Fields != want {
		t.Fatalf("song = %+v, %v", song, err)
	}
	p := worship.New(s)
	got, err := p.Get(ctx, "s")
	if err != nil || len(got.Items) != 2 || got.Items[0].PublicDomain {
		t.Fatalf("service = %+v, %v", got, err)
	}
	if ids := shown(t, p); len(ids) != 1 || ids[0] != "j" {
		t.Fatalf("order = %v", ids)
	}
	if applied, err := s.ReplicaApplied(ctx); err != nil || applied != "" {
		t.Fatalf("applied = %q, %v", applied, err)
	}
	// The history is made again by a later migration, and keeps its rows.
	if entries, last, err := s.UnsentHistory(ctx, 10); err != nil || len(entries) != 1 || last != 7 {
		t.Fatalf("history = %+v, %d, %v", entries, last, err)
	}
}

func TestUnconfirmedSongInServices(t *testing.T) {
	ctx := context.Background()
	s, l := newLibrary(t)
	p := worship.New(s)
	free, other := addSong(t, l, "Livre", "Autoria", "um"), addSong(t, l, "Outra", "", "dois")
	service := addService(t, p, "Culto", "2026-01-04", free.ID)
	_, err := p.Update(ctx, service.ID, service.Version, "Culto", "2026-01-04",
		[]worship.Entry{{ID: service.Items[0].ID, SongID: free.ID}, {SongID: other.ID}})
	if !errors.Is(err, worship.ErrNotPublicDomain) {
		t.Fatalf("adding = %v", err)
	}
	if err := p.Choose(ctx, service.ID); err != nil {
		t.Fatal(err)
	}
	if ids := shown(t, p); len(ids) != 1 {
		t.Fatalf("order = %v", ids)
	}

	f := free.Fields
	f.PublicDomain = false
	if _, _, err := l.Update(ctx, free.ID, 1, f); err != nil {
		t.Fatal(err)
	}
	if ids := shown(t, p); len(ids) != 0 {
		t.Fatalf("order after removing the confirmation = %v", ids)
	}
	// Repeating the old service still works, and shows no more than it.
	copied, err := p.Copy(ctx, service.ID, "Outro", "2026-01-11")
	if err != nil || len(copied.Items) != 1 || copied.Items[0].PublicDomain {
		t.Fatalf("copy = %+v, %v", copied, err)
	}
	if err := p.Choose(ctx, copied.ID); err != nil {
		t.Fatal(err)
	}
	if ids := shown(t, p); len(ids) != 0 {
		t.Fatalf("order of the copy = %v", ids)
	}
}

func TestReplicaKeepsConfirmation(t *testing.T) {
	online, laptop := onlineLibrary(t), emptyStore(t)
	snapshot, etag := snapshotOf(t, online)
	snapshot.Songs[0].Translator = "Tradução inventada"

	body, err := replica.Encode(snapshot, replica.MaxSize)
	if err != nil {
		t.Fatal(err)
	}
	var sent replica.Snapshot
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatal(err)
	}
	if err := laptop.ApplyReplica(t.Context(), sent, etag); err != nil {
		t.Fatal(err)
	}
	got, err := laptop.Song(t.Context(), sent.Songs[0].ID)
	if err != nil || !got.PublicDomain || got.Source == "" || got.Translator != "Tradução inventada" {
		t.Fatalf("copied = %+v, %v", got, err)
	}
	if ids := shown(t, worship.New(laptop)); len(ids) != 3 {
		t.Fatalf("order = %v", ids)
	}

	// The same rules as for what people write.
	sent.Songs[0].Source = ""
	if err := laptop.ApplyReplica(t.Context(), sent, etag); !errors.Is(err, library.ErrInvalid) {
		t.Fatalf("confirmed with no source = %v", err)
	}

	// From a server that does not send the fields.
	sent.Songs[0].PublicDomain, sent.Songs[0].Translator = false, ""
	old, err := json.Marshal(sent)
	if err != nil {
		t.Fatal(err)
	}
	var older replica.Snapshot
	if err := json.Unmarshal(old, &older); err != nil {
		t.Fatal(err)
	}
	if err := laptop.ApplyReplica(t.Context(), older, etag); err != nil {
		t.Fatal(err)
	}
	if got, err := laptop.Song(t.Context(), sent.Songs[0].ID); err != nil || got.PublicDomain {
		t.Fatalf("from an older server = %+v, %v", got, err)
	}
	if ids := shown(t, worship.New(laptop)); len(ids) != 2 {
		t.Fatalf("order = %v", ids)
	}
}
