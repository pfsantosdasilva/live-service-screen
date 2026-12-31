package auth

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/store"
)

var (
	good  = strings.Repeat("x", 12)
	wrong = strings.Repeat("y", 12)
)

func newService(t *testing.T) (*Service, *clock) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	c := newClock()
	return New(db, Options{Now: c.now, Params: cheap, HashWait: time.Minute}), c
}

func setPassword(t *testing.T, s *Service, account, password string) {
	t.Helper()
	if err := s.SetPassword(context.Background(), account, password); err != nil {
		t.Fatal(err)
	}
}

func login(t *testing.T, s *Service, account string) string {
	t.Helper()
	token, err := s.Login(context.Background(), ip("192.0.2.1"), account, good)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func wantAccount(t *testing.T, s *Service, token, want string) {
	t.Helper()
	got, _, err := s.Account(context.Background(), token)
	if want == "" {
		if !errors.Is(err, ErrNoSession) {
			t.Fatalf("Account = %q, %v; want no session", got, err)
		}
		return
	}
	if err != nil || got != want {
		t.Fatalf("Account = %q, %v; want %q", got, err, want)
	}
}

func TestSetPasswordRules(t *testing.T) {
	s, _ := newService(t)
	tests := []struct {
		name, account, password string
		ok                      bool
	}{
		{name: "shortest", account: "lider", password: strings.Repeat("x", 12), ok: true},
		{name: "longest", account: "reserva", password: strings.Repeat("x", 128), ok: true},
		{name: "counted in bytes", account: "lider", password: strings.Repeat("é", 6), ok: true},
		{name: "too short", account: "lider", password: strings.Repeat("x", 11)},
		{name: "too long", account: "lider", password: strings.Repeat("x", 129)},
		{name: "not UTF-8", account: "lider", password: strings.Repeat("\xff", 12)},
		{name: "unknown account", account: "admin", password: good},
	}
	for _, tt := range tests {
		if err := s.SetPassword(context.Background(), tt.account, tt.password); (err == nil) != tt.ok {
			t.Errorf("%s: error = %v", tt.name, err)
		}
	}
}

func TestWrongCredentialsLookAlike(t *testing.T) {
	s, _ := newService(t)
	setPassword(t, s, "lider", good)
	// What stands in for a missing hash must cost what a real one costs.
	dummy, err := parsePHC(s.dummy)
	if err != nil || dummy.params != s.params || len(dummy.key) != keyLen {
		t.Fatalf("dummy = %+v, %v", dummy.params, err)
	}
	tests := []struct{ name, account, password string }{
		{"wrong password", "lider", wrong},
		{"no password set", "reserva", good},
		{"unknown name", "admin", good},
		{"short password", "lider", "x"},
		{"long password", "lider", strings.Repeat("x", 129)},
	}
	for _, tt := range tests {
		if _, err := s.Login(context.Background(), ip("192.0.2.1"), tt.account, tt.password); !errors.Is(err, ErrCredentials) {
			t.Errorf("%s: error = %v", tt.name, err)
		}
	}
}

func TestSessionLifetime(t *testing.T) {
	s, c := newService(t)
	setPassword(t, s, "lider", good)
	setPassword(t, s, "reserva", good)

	first, second := login(t, s, "lider"), login(t, s, "lider")
	other := login(t, s, "reserva")
	if first == second || len(first) != 43 {
		t.Fatalf("tokens %q and %q", first, second)
	}
	wantAccount(t, s, first, "lider")
	wantAccount(t, s, other, "reserva")
	wantAccount(t, s, "", "")
	wantAccount(t, s, strings.Repeat("x", 43), "")

	if err := s.Logout(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	wantAccount(t, s, first, "")
	wantAccount(t, s, second, "lider")

	setPassword(t, s, "lider", good)
	wantAccount(t, s, second, "")
	wantAccount(t, s, other, "reserva")

	c.advance(SessionLifetime)
	wantAccount(t, s, other, "")
}

// Whoever uses a session stays logged in; one left alone ends.
func TestSessionRenewal(t *testing.T) {
	s, c := newService(t)
	setPassword(t, s, "lider", good)
	token := login(t, s, "lider")
	use := func(want bool) {
		t.Helper()
		account, renewed, err := s.Account(context.Background(), token)
		if err != nil || account != "lider" || renewed != want {
			t.Fatalf("Account = %q, renewed %v, %v; want renewed %v", account, renewed, err, want)
		}
	}
	c.advance(renewAfter - time.Second)
	use(false)
	c.advance(time.Second)
	use(true)
	use(false)
	for range 3 {
		c.advance(SessionLifetime - time.Second)
		use(true)
	}
	c.advance(SessionLifetime)
	wantAccount(t, s, token, "")

	// Renewing keeps it revocable.
	token = login(t, s, "lider")
	c.advance(renewAfter)
	use(true)
	setPassword(t, s, "lider", good)
	wantAccount(t, s, token, "")
}

// The session that is used every week outlives those that were forgotten.
func TestSessionCapKeepsTheUsed(t *testing.T) {
	s, c := newService(t)
	setPassword(t, s, "lider", good)
	used, forgotten := login(t, s, "lider"), login(t, s, "lider")
	c.advance(renewAfter)
	wantAccount(t, s, used, "lider")
	for range maxSessions - 1 {
		c.advance(time.Second)
		login(t, s, "lider")
	}
	wantAccount(t, s, used, "lider")
	wantAccount(t, s, forgotten, "")
}

func TestSessionCap(t *testing.T) {
	s, c := newService(t)
	setPassword(t, s, "lider", good)
	var tokens []string
	for range maxSessions + 1 {
		tokens = append(tokens, login(t, s, "lider"))
		c.advance(time.Second)
	}
	wantAccount(t, s, tokens[0], "")
	for _, token := range tokens[1:] {
		wantAccount(t, s, token, "lider")
	}
}

func TestLoginLimit(t *testing.T) {
	s, c := newService(t)
	setPassword(t, s, "lider", good)
	from := ip("192.0.2.1")

	var mu sync.Mutex
	var refused, checked int
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			_, err := s.Login(context.Background(), from, "lider", wrong)
			mu.Lock()
			defer mu.Unlock()
			var limited *LimitError
			switch {
			case errors.As(err, &limited):
				refused++
			case errors.Is(err, ErrCredentials):
				checked++
			}
		})
	}
	wg.Wait()
	if checked != maxFailures || refused != 30 {
		t.Fatalf("checked %d, refused %d", checked, refused)
	}

	var limited *LimitError
	if _, err := s.Login(context.Background(), from, "lider", good); !errors.As(err, &limited) {
		t.Fatalf("right password while limited: %v", err)
	}
	// The account is not locked: the leader logs in from another address.
	if _, err := s.Login(context.Background(), ip("192.0.2.2"), "lider", good); err != nil {
		t.Fatal(err)
	}
	c.advance(failureWindow)
	if _, err := s.Login(context.Background(), from, "lider", good); err != nil {
		t.Fatal(err)
	}
}

func TestBusy(t *testing.T) {
	s, _ := newService(t)
	s.wait = time.Millisecond
	for range maxHashes {
		s.slots <- struct{}{}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for range maxFailures + 1 { // none of these counts as a failure
		if _, err := s.Login(context.Background(), ip("192.0.2.1"), "lider", good); !errors.Is(err, ErrBusy) {
			t.Fatalf("error = %v", err)
		}
	}
	if _, err := s.Login(cancelled, ip("192.0.2.1"), "lider", good); !errors.Is(err, ErrBusy) {
		t.Fatalf("error = %v", err)
	}
	if len(s.limiter.clients) != 0 {
		t.Fatal("a busy server counted against the client")
	}
}
