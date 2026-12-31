// Package auth holds the accounts that control the screens: passwords, sessions
// and the limit on failed logins.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"
	"unicode/utf8"
)

const (
	// SessionLifetime is how long a session lasts without being used. Each use
	// starts it again, so whoever controls the screens every week logs in once.
	// Browsers keep a cookie for 400 days at most.
	SessionLifetime = 365 * 24 * time.Hour
	// renewAfter spares a write to the database on every request.
	renewAfter = 24 * time.Hour
	// A new login drops the session unused for longest beyond this many for one
	// account.
	maxSessions = 10

	// MinPasswordLen is the shortest password, in bytes.
	MinPasswordLen = 12
	// MaxPasswordLen is the longest, in bytes.
	MaxPasswordLen = 128

	// Each hash takes 19 MiB and the container has 128 MB.
	maxHashes = 2
	hashWait  = 2 * time.Second

	tokenLen = 32
)

// The accounts are fixed: there is no sign-up.
var accounts = []string{"lider", "reserva"}

// IsAccount reports whether name is one of the accounts.
func IsAccount(name string) bool { return slices.Contains(accounts, name) }

var (
	// ErrCredentials is the one answer to every wrong name or password.
	ErrCredentials = errors.New("wrong name or password")
	// ErrBusy means that too many passwords are being checked.
	ErrBusy = errors.New("too many logins at the same time")
	// ErrNoSession means that the token is unknown, ended or expired.
	ErrNoSession = errors.New("no session")
)

// LimitError means that the client failed to log in too many times.
type LimitError struct{ RetryAfter time.Duration }

func (e *LimitError) Error() string { return "too many failed logins" }

// Store is the data this package needs; *store.Store has it.
type Store interface {
	PasswordHash(ctx context.Context, account string) (string, error)
	SetPassword(ctx context.Context, account, hash string, now time.Time) error
	CreateSession(ctx context.Context, account, passwordHash string, tokenHash []byte,
		now, expires time.Time, limit int) (bool, error)
	SessionAccount(ctx context.Context, tokenHash []byte, now time.Time) (account string, expires time.Time, err error)
	RenewSession(ctx context.Context, tokenHash []byte, expires time.Time) error
	DeleteSession(ctx context.Context, tokenHash []byte) error
}

// Options changes the defaults, for tests. A zero field keeps its default.
type Options struct {
	Now      func() time.Time
	Params   Params
	HashWait time.Duration
}

// Service checks passwords and keeps sessions. Make one per process: it limits
// how many hashes run at once.
type Service struct {
	store   Store
	now     func() time.Time
	params  Params
	wait    time.Duration
	slots   chan struct{}
	limiter *limiter
	// Checked when there is no real hash, so that an unknown name costs the
	// same work as a wrong password. No password has this random key.
	dummy string
}

// New returns a Service on st.
func New(st Store, o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Params == (Params{}) {
		o.Params = DefaultParams
	}
	if o.HashWait == 0 {
		o.HashWait = hashWait
	}
	salt, key := make([]byte, saltLen), make([]byte, keyLen)
	_, _ = rand.Read(salt) // never fails
	_, _ = rand.Read(key)
	return &Service{
		store: st, now: o.Now, params: o.Params, wait: o.HashWait,
		slots: make(chan struct{}, maxHashes), limiter: newLimiter(o.Now, maxClients),
		dummy: phc{params: o.Params, salt: salt, key: key}.String(),
	}
}

// SetPassword sets the password of an account and ends its sessions.
func (s *Service) SetPassword(ctx context.Context, account, password string) error {
	if !IsAccount(account) {
		return errors.New("the account must be lider or reserva")
	}
	if len(password) < MinPasswordLen || len(password) > MaxPasswordLen {
		return fmt.Errorf("the password must have %d to %d bytes", MinPasswordLen, MaxPasswordLen)
	}
	if !utf8.ValidString(password) {
		return errors.New("the password must be valid UTF-8")
	}
	release, err := s.hashSlot(ctx)
	if err != nil {
		return err
	}
	defer release()
	return s.store.SetPassword(ctx, account, hashPassword(s.params, password), s.now())
}

// Login checks the password and returns the token of a new session. from is the
// client address, used only to limit failed attempts.
func (s *Service) Login(ctx context.Context, from netip.Addr, account, password string) (string, error) {
	done, wait := s.limiter.begin(from)
	if done == nil {
		return "", &LimitError{RetryAfter: wait}
	}
	token, err := s.login(ctx, account, password)
	// A busy server or a broken database is not the client's failure.
	done(errors.Is(err, ErrCredentials))
	return token, err
}

func (s *Service) login(ctx context.Context, account, password string) (string, error) {
	// No such password can have been set, whatever the name is.
	if len(password) < MinPasswordLen || len(password) > MaxPasswordLen {
		return "", ErrCredentials
	}
	release, err := s.hashSlot(ctx)
	if err != nil {
		return "", err
	}
	defer release()

	stored, err := s.store.PasswordHash(ctx, account)
	if err != nil {
		return "", err
	}
	known := IsAccount(account) && stored != ""
	if !known {
		stored = s.dummy
	}
	h, err := parsePHC(stored)
	if err != nil {
		return "", err
	}
	if !h.matches(password) || !known {
		return "", ErrCredentials
	}

	secret := make([]byte, tokenLen)
	_, _ = rand.Read(secret) // never fails
	token := base64.RawURLEncoding.EncodeToString(secret)
	now := s.now()
	created, err := s.store.CreateSession(ctx, account, stored, tokenHash(token), now, now.Add(SessionLifetime), maxSessions)
	if err != nil {
		return "", err
	}
	if !created {
		return "", ErrCredentials // the password changed meanwhile
	}
	return token, nil
}

// hashSlot waits for one of the places for a hash, for a short time.
func (s *Service) hashSlot(ctx context.Context) (release func(), err error) {
	timeout := time.NewTimer(s.wait)
	defer timeout.Stop()
	select {
	case s.slots <- struct{}{}:
		return func() { <-s.slots }, nil
	case <-ctx.Done():
		return nil, errors.Join(ErrBusy, ctx.Err())
	case <-timeout.C:
		return nil, ErrBusy
	}
}

// Account returns the account of the session with this token. A session that is
// used lasts longer: renewed says that its cookie must be sent again.
func (s *Service) Account(ctx context.Context, token string) (account string, renewed bool, err error) {
	if len(token) != base64.RawURLEncoding.EncodedLen(tokenLen) {
		return "", false, ErrNoSession
	}
	now := s.now()
	account, expires, err := s.store.SessionAccount(ctx, tokenHash(token), now)
	if err != nil {
		return "", false, err
	}
	if account == "" {
		return "", false, ErrNoSession
	}
	if full := now.Add(SessionLifetime); full.Sub(expires) >= renewAfter {
		// The session is good either way: a failure is tried again at the next use.
		renewed = s.store.RenewSession(ctx, tokenHash(token), full) == nil
	}
	return account, renewed, nil
}

// Logout ends the session with this token.
func (s *Service) Logout(ctx context.Context, token string) error {
	return s.store.DeleteSession(ctx, tokenHash(token))
}

func tokenHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
