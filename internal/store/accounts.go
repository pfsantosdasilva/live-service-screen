package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// PasswordHash returns the stored hash of the account, or "" if it has none.
func (s *Store) PasswordHash(ctx context.Context, account string) (string, error) {
	var hash string
	err := s.db.QueryRowContext(ctx, "SELECT password_hash FROM accounts WHERE name = ?", account).Scan(&hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("reading account: %w", err)
	}
	return hash, nil
}

// SetPassword stores the hash and ends every session of the account.
func (s *Store) SetPassword(ctx context.Context, account, hash string, now time.Time) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO accounts (name, password_hash, updated_at) VALUES (?, ?, ?)
			ON CONFLICT (name) DO UPDATE SET password_hash = excluded.password_hash, updated_at = excluded.updated_at`,
			account, hash, now.UnixNano()); err != nil {
			return fmt.Errorf("saving password: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE account = ?", account); err != nil {
			return fmt.Errorf("ending sessions: %w", err)
		}
		return nil
	})
}

// CreateSession stores a session, removes the expired ones and keeps the limit
// sessions of the account that expire last: those used last. It reports false, and stores nothing, if the
// password is no longer the one with passwordHash: a login that was checking
// the old password must not survive the change.
func (s *Store) CreateSession(ctx context.Context, account, passwordHash string, tokenHash []byte,
	now, expires time.Time, limit int,
) (created bool, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", now.UnixNano()); err != nil {
			return fmt.Errorf("removing expired sessions: %w", err)
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO sessions (token_hash, account, created_at, expires_at)
			SELECT ?, name, ?, ? FROM accounts WHERE name = ? AND password_hash = ?`,
			tokenHash, now.UnixNano(), expires.UnixNano(), account, passwordHash)
		if err != nil {
			return fmt.Errorf("saving session: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("saving session: %w", err)
		}
		created = n == 1
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash IN (
			SELECT token_hash FROM sessions WHERE account = ?
			ORDER BY expires_at DESC, rowid DESC LIMIT -1 OFFSET ?)`, account, limit); err != nil {
			return fmt.Errorf("dropping old sessions: %w", err)
		}
		return nil
	})
	return created && err == nil, err
}

// SessionAccount returns the account of an unexpired session and when it
// expires, or "".
func (s *Store) SessionAccount(ctx context.Context, tokenHash []byte, now time.Time) (string, time.Time, error) {
	var account string
	var expires int64
	err := s.db.QueryRowContext(ctx, "SELECT account, expires_at FROM sessions WHERE token_hash = ? AND expires_at > ?",
		tokenHash, now.UnixNano()).Scan(&account, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, nil
	}
	if err != nil {
		return "", time.Time{}, fmt.Errorf("reading session: %w", err)
	}
	return account, time.Unix(0, expires), nil
}

// RenewSession moves the expiry of a session. One that ended meanwhile, as by a
// logout, does not come back.
func (s *Store) RenewSession(ctx context.Context, tokenHash []byte, expires time.Time) error {
	if _, err := s.db.ExecContext(ctx, "UPDATE sessions SET expires_at = ? WHERE token_hash = ?",
		expires.UnixNano(), tokenHash); err != nil {
		return fmt.Errorf("renewing session: %w", err)
	}
	return nil
}

// DeleteSession ends a session. Ending one that does not exist is not an error.
func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", tokenHash); err != nil {
		return fmt.Errorf("deleting session: %w", err)
	}
	return nil
}

// inTx runs f in one transaction, committed if f returns no error.
func (s *Store) inTx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting transaction: %w", err)
	}
	// Does nothing after a commit.
	defer func() { _ = tx.Rollback() }()
	if err := f(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing: %w", err)
	}
	return nil
}
