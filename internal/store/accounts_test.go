package store

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"
)

func TestAccountsMigrationOnExistingDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "live.db")
	first, err := fs.ReadFile(embedded, "migrations/0001_application_id.sql")
	if err != nil {
		t.Fatal(err)
	}
	old, err := open(ctx, path, fstest.MapFS{"0001_application_id.sql": {Data: first}})
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	s := openStore(t, path)
	if err := s.SetPassword(ctx, "lider", "hash", time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, err := s.PasswordHash(ctx, "lider"); err != nil || got != "hash" {
		t.Fatalf("PasswordHash = %q, %v", got, err)
	}
}

func TestSessions(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, filepath.Join(t.TempDir(), "live.db"))
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, name := range []string{"lider", "reserva"} {
		if err := s.SetPassword(ctx, name, "hash", now); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetPassword(ctx, "admin", "hash", now); err == nil {
		t.Fatal("a third account was accepted")
	}
	create := func(account, token string, at time.Time) {
		t.Helper()
		ok, err := s.CreateSession(ctx, account, "hash", []byte(token), at, at.Add(time.Hour), 3)
		if err != nil || !ok {
			t.Fatalf("CreateSession = %v, %v", ok, err)
		}
	}
	check := func(token string, at time.Time, want string) {
		t.Helper()
		got, _, err := s.SessionAccount(ctx, []byte(token), at)
		if err != nil || got != want {
			t.Fatalf("SessionAccount(%s) = %q, %v; want %q", token, got, err, want)
		}
	}

	create("reserva", "other", now)
	for i := range 4 {
		create("lider", fmt.Sprint(i), now.Add(time.Duration(i)*time.Second))
	}
	// The oldest of the account is dropped; the other account keeps its own.
	check("0", now, "")
	check("1", now, "lider")
	check("3", now, "lider")
	check("other", now, "reserva")
	check("other", now.Add(time.Hour-time.Nanosecond), "reserva")
	check("other", now.Add(time.Hour), "")

	if err := s.DeleteSession(ctx, []byte("3")); err != nil {
		t.Fatal(err)
	}
	check("3", now, "")
	if err := s.RenewSession(ctx, []byte("3"), now.Add(9*time.Hour)); err != nil {
		t.Fatal(err)
	}
	check("3", now, "") // a session that ended does not come back

	create("lider", "later", now.Add(2*time.Hour))
	if n := queryStrings(t, s, "SELECT COUNT(*) FROM sessions"); n[0] != "1" {
		t.Fatalf("%s sessions, want the expired ones removed", n[0])
	}

	if err := s.SetPassword(ctx, "lider", "new", now); err != nil {
		t.Fatal(err)
	}
	check("later", now, "")
	ok, err := s.CreateSession(ctx, "lider", "hash", []byte("stale"), now, now.Add(time.Hour), 3)
	if err != nil || ok {
		t.Fatalf("session for a replaced password = %v, %v", ok, err)
	}
	check("stale", now, "")
}
