package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

// AddItem appends a photo item to the current service, if that is still
// serviceID at the expected version. Otherwise it returns worship.ErrStale with
// the current service.
func (s *Store) AddItem(ctx context.Context, serviceID string, expected int64, item worship.Change,
	at time.Time,
) (worship.Service, error) {
	var result worship.Service
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		current, err := readService(ctx, tx, "c.one = 1")
		if errors.Is(err, worship.ErrNotFound) {
			return worship.ErrNoCurrent
		}
		if err != nil {
			return err
		}
		if current.ID != serviceID || current.Version != expected {
			result = current
			return worship.ErrStale
		}
		if len(current.Items) >= worship.MaxItems {
			return &library.InputError{Field: "items", Reason: fmt.Sprintf("are already %d", worship.MaxItems)}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO service_items (service_id, id, position, kind, photo_id, caption)
			SELECT ?, ?, COALESCE(MAX(position) + 1, 0), ?, ?, ? FROM service_items WHERE service_id = ?`,
			current.ID, item.ID, item.Kind, item.PhotoID, item.Caption, current.ID); err != nil {
			return fmt.Errorf("saving item: %w", err)
		}
		result, err = touch(ctx, tx, current.ID, at)
		return err
	})
	if err != nil && !errors.Is(err, worship.ErrStale) {
		return worship.Service{}, err
	}
	return result, err
}

// RemovePhotoItem removes a photo item of the current service, or returns
// worship.ErrNoPhoto.
func (s *Store) RemovePhotoItem(ctx context.Context, itemID string, at time.Time) (worship.Service, error) {
	var result worship.Service
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var service string
		err := tx.QueryRowContext(ctx, `SELECT i.service_id FROM service_items i
			JOIN current_service c ON c.service_id = i.service_id WHERE i.id = ? AND i.kind = ?`,
			itemID, worship.KindPhoto).Scan(&service)
		if errors.Is(err, sql.ErrNoRows) {
			return worship.ErrNoPhoto
		}
		if err != nil {
			return fmt.Errorf("finding item: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM service_items WHERE service_id = ? AND id = ?",
			service, itemID); err != nil {
			return fmt.Errorf("removing item: %w", err)
		}
		result, err = touch(ctx, tx, service, at)
		return err
	})
	if err != nil {
		return worship.Service{}, err
	}
	return result, nil
}

// touch gives a changed service its next version and reads it.
func touch(ctx context.Context, tx *sql.Tx, id string, at time.Time) (worship.Service, error) {
	if _, err := tx.ExecContext(ctx, "UPDATE services SET version = version + 1, updated_at = ? WHERE id = ?",
		at.UnixNano(), id); err != nil {
		return worship.Service{}, fmt.Errorf("saving service: %w", err)
	}
	return readService(ctx, tx, "s.id = ?", id)
}

// PhotoIDs returns the photos that some item refers to.
func (s *Store) PhotoIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT photo_id FROM service_items WHERE photo_id IS NOT NULL")
	if err != nil {
		return nil, fmt.Errorf("listing photos: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("listing photos: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing photos: %w", err)
	}
	return ids, nil
}
