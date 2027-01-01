package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/replica"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

// A database from before photos keeps its services when it is upgraded.
func TestPhotoMigrationKeepsItems(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "live.db")
	entries, err := embedded.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	old := fstest.MapFS{}
	for _, e := range entries[:10] {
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
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO services VALUES ('s', 'Culto', '2026-01-04', 2, 0);
		INSERT INTO service_items (service_id, id, position, kind, reference) VALUES ('s', 'i', 0, 'bible', 'Salmo 23');
		INSERT INTO service_items (service_id, id, position, kind, title, text)
			VALUES ('s', 'j', 1, 'announcement', 'Ensaio', 'sábado');`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s = openStore(t, path)
	got, err := worship.New(s).Get(ctx, "s")
	if err != nil || !slices.Equal(itemIDs(got), []string{"i", "j"}) {
		t.Fatalf("after the upgrade = %+v, %v", got, err)
	}
	for name, query := range map[string]string{
		"a photo without its id": `INSERT INTO service_items (service_id, id, position, kind, caption)
			VALUES ('s', 'k', 2, 'photo', '')`,
		"a photo without a caption": `INSERT INTO service_items (service_id, id, position, kind, photo_id)
			VALUES ('s', 'k', 2, 'photo', 'x')`,
		"an id on another kind": `UPDATE service_items SET photo_id = 'x' WHERE id = 'i'`,
	} {
		if _, err := s.db.ExecContext(ctx, query); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

// A laptop gets photo items whole, without their files.
func TestReplicaOfPhotos(t *testing.T) {
	ctx := context.Background()
	online := emptyStore(t)
	planner := worship.New(online)
	service, err := planner.Create(ctx, "Culto", "2026-01-04")
	if err != nil {
		t.Fatal(err)
	}
	if err := planner.Choose(ctx, service.ID); err != nil {
		t.Fatal(err)
	}
	photo := strings.Repeat("A", 26)
	_, before := snapshotOf(t, online)
	if _, err := online.AddItem(ctx, service.ID, 1,
		worship.Change{ID: "f", Kind: worship.KindPhoto, PhotoID: photo, Caption: "obra", New: true},
		time.Now()); err != nil {
		t.Fatal(err)
	}
	snapshot, etag := snapshotOf(t, online)
	if etag == before {
		t.Error("the tag did not change")
	}
	data, err := replica.Encode(snapshot, replica.MaxSize)
	if err != nil {
		t.Fatal(err)
	}
	var received replica.Snapshot
	if err := json.Unmarshal(data, &received); err != nil {
		t.Fatal(err)
	}

	laptop := emptyStore(t)
	if err := laptop.ApplyReplica(ctx, received, etag); err != nil {
		t.Fatal(err)
	}
	got, err := worship.New(laptop).Get(ctx, service.ID)
	if err != nil || len(got.Items) != 1 || got.Items[0].PhotoID != photo || got.Items[0].Caption != "obra" {
		t.Fatalf("the copy = %+v, %v", got, err)
	}

	received.Services[0].Items[0].Photo = "../x"
	if err := laptop.ApplyReplica(ctx, received, `"other"`); err == nil {
		t.Error("a bad photo id was taken")
	}
	received.Services[0].Items[0] = replica.Item{ID: "f", Kind: "video"}
	if err := laptop.ApplyReplica(ctx, received, `"other"`); err == nil {
		t.Error("an unknown kind was taken")
	}
}
