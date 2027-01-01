package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

var _ worship.Store = (*Store)(nil)

// CreateService stores a new service with no items, unless there are already
// limit of them.
func (s *Store) CreateService(ctx context.Context, service worship.Service, limit int) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		return insertService(ctx, tx, service, limit)
	})
}

func insertService(ctx context.Context, tx *sql.Tx, service worship.Service, limit int) error {
	// The transaction holds the write lock, so the count stays true.
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM services").Scan(&n); err != nil {
		return fmt.Errorf("counting services: %w", err)
	}
	if n >= limit {
		return worship.ErrFull
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO services (id, title, date, version, updated_at) VALUES (?, ?, ?, ?, ?)",
		service.ID, service.Title, service.Date, service.Version, service.UpdatedAt.UnixNano()); err != nil {
		return fmt.Errorf("saving service: %w", err)
	}
	return nil
}

// CopyService stores a new service with the items of another one, under new ids.
func (s *Store) CopyService(ctx context.Context, from string, service worship.Service, limit int,
) (worship.Service, error) {
	var result worship.Service
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		source, err := readService(ctx, tx, "s.id = ?", from)
		if err != nil {
			return err
		}
		if err := insertService(ctx, tx, service, limit); err != nil {
			return err
		}
		items := make([]worship.Change, len(source.Items))
		for i, item := range source.Items {
			// Title and Text are stored for an announcement only.
			items[i] = worship.Change{
				ID: rand.Text(), New: true, Kind: item.Kind, SongID: item.SongID,
				Reference: item.Reference, Title: item.Title, Text: item.Text,
				PhotoID: item.PhotoID, Caption: item.Caption, Copied: true,
			}
		}
		if err := replaceItems(ctx, tx, worship.Service{ID: service.ID}, items); err != nil {
			return err
		}
		result, err = readService(ctx, tx, "s.id = ?", service.ID)
		return err
	})
	if err != nil {
		return worship.Service{}, err
	}
	return result, nil
}

// ServiceByID returns one service, or worship.ErrNotFound.
func (s *Store) ServiceByID(ctx context.Context, id string) (worship.Service, error) {
	return readService(ctx, s.db, "s.id = ?", id)
}

// CurrentService returns the chosen service, or worship.ErrNotFound.
func (s *Store) CurrentService(ctx context.Context) (worship.Service, error) {
	return readService(ctx, s.db, "c.one = 1")
}

type rowsQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// readService reads a service, its items and their songs with one statement, so
// that they agree without a transaction. where is fixed text.
func readService(ctx context.Context, q rowsQuerier, where string, args ...any) (worship.Service, error) {
	rows, err := q.QueryContext(ctx, `SELECT s.id, s.title, s.date, s.version, s.updated_at, c.one IS NOT NULL,
		i.id, i.kind, i.song_id, i.reference, i.title, i.text,
		so.title, so.lyrics, so.public_domain, i.photo_id, i.caption
		FROM services s
		LEFT JOIN current_service c ON c.service_id = s.id
		LEFT JOIN service_items i ON i.service_id = s.id
		LEFT JOIN songs so ON so.id = i.song_id
		WHERE `+where+" ORDER BY i.position", args...) //nolint:gosec
	if err != nil {
		return worship.Service{}, fmt.Errorf("reading service: %w", err)
	}
	defer func() { _ = rows.Close() }()
	service := worship.Service{Items: []worship.Item{}}
	found := false
	for rows.Next() {
		var updated int64
		var id, kind, songID, reference, own, text, title, lyrics, photo, caption sql.NullString
		var publicDomain sql.NullBool
		if err := rows.Scan(&service.ID, &service.Title, &service.Date, &service.Version, &updated, &service.Current,
			&id, &kind, &songID, &reference, &own, &text, &title, &lyrics,
			&publicDomain, &photo, &caption); err != nil {
			return worship.Service{}, fmt.Errorf("reading service: %w", err)
		}
		service.UpdatedAt, found = time.Unix(0, updated).UTC(), true
		if id.Valid {
			if own.Valid {
				title = own
			}
			service.Items = append(service.Items, worship.Item{
				ID: id.String, Kind: kind.String, SongID: songID.String, Reference: reference.String,
				Text: text.String, Title: title.String, Lyrics: lyrics.String, PublicDomain: publicDomain.Bool,
				PhotoID: photo.String, Caption: caption.String,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return worship.Service{}, fmt.Errorf("reading service: %w", err)
	}
	if !found {
		return worship.Service{}, worship.ErrNotFound
	}
	return service, nil
}

// UpdateService replaces a service that is still at the expected version.
// Otherwise it returns worship.ErrStale with the current service.
func (s *Store) UpdateService(ctx context.Context, service worship.Service, items []worship.Change,
	expected int64,
) (worship.Service, error) {
	var result worship.Service
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		current, err := readService(ctx, tx, "s.id = ?", service.ID)
		if err != nil {
			return err
		}
		if current.Version != expected {
			result = current
			return worship.ErrStale
		}
		if err := replaceItems(ctx, tx, current, items); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE services SET title = ?, date = ?, version = ?, updated_at = ? WHERE id = ?",
			service.Title, service.Date, expected+1, service.UpdatedAt.UnixNano(), service.ID); err != nil {
			return fmt.Errorf("saving service: %w", err)
		}
		result, err = readService(ctx, tx, "s.id = ?", service.ID)
		return err
	})
	if err != nil && !errors.Is(err, worship.ErrStale) {
		return worship.Service{}, err
	}
	return result, err
}

func replaceItems(ctx context.Context, tx *sql.Tx, current worship.Service, items []worship.Change) error {
	had := map[string]worship.Item{} // by id
	for _, item := range current.Items {
		had[item.ID] = item
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM service_items WHERE service_id = ?", current.ID); err != nil {
		return fmt.Errorf("removing items: %w", err)
	}
	for i, item := range items {
		refused := func(reason string) error {
			return &library.InputError{Field: "items", Reason: fmt.Sprintf("%s at position %d", reason, i+1)}
		}
		if !item.New {
			// A screen knows an item by its id: it must stay the same sort of thing.
			switch had[item.ID].Kind {
			case item.Kind:
			case "":
				return refused("have an unknown id")
			default:
				// An id alone means a photo that stays.
				if item.Kind == worship.KindPhoto {
					return refused("need one of song_id, reference or announcement")
				}
				return refused("change the kind of an id")
			}
		}
		if item.Kind == worship.KindPhoto {
			photo, caption := item.PhotoID, item.Caption
			if !item.New {
				photo, caption = had[item.ID].PhotoID, had[item.ID].Caption
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO service_items (service_id, id, position, kind, photo_id, caption)
				VALUES (?, ?, ?, ?, ?, ?)`, current.ID, item.ID, i, item.Kind, photo, caption); err != nil {
				return fmt.Errorf("saving item: %w", err)
			}
			continue
		}
		if item.Kind == worship.KindBible {
			if _, err := tx.ExecContext(ctx, `INSERT INTO service_items (service_id, id, position, kind, reference)
				VALUES (?, ?, ?, ?, ?)`, current.ID, item.ID, i, item.Kind, item.Reference); err != nil {
				return fmt.Errorf("saving item: %w", err)
			}
			continue
		}
		if item.Kind == worship.KindAnnouncement {
			if _, err := tx.ExecContext(ctx, `INSERT INTO service_items (service_id, id, position, kind, title, text)
				VALUES (?, ?, ?, ?, ?, ?)`, current.ID, item.ID, i, item.Kind, item.Title, item.Text); err != nil {
				return fmt.Errorf("saving item: %w", err)
			}
			continue
		}
		// Inserts nothing if there is no such song.
		res, err := tx.ExecContext(ctx, `INSERT INTO service_items (service_id, id, position, kind, song_id)
			SELECT ?, ?, ?, ?, id FROM songs WHERE id = ?`, current.ID, item.ID, i, item.Kind, item.SongID)
		if err != nil {
			return fmt.Errorf("saving item: %w", err)
		}
		if err := oneRow(res, refused("name an unknown song")); err != nil {
			return err
		}
		// A song that the item already had may stay, so that an old service can
		// still be edited. The screens leave it out all the same.
		if item.Copied || (!item.New && had[item.ID].SongID == item.SongID) {
			continue
		}
		var confirmed bool
		if err := tx.QueryRowContext(ctx, "SELECT public_domain FROM songs WHERE id = ?", item.SongID).
			Scan(&confirmed); err != nil {
			return fmt.Errorf("checking the song: %w", err)
		}
		if !confirmed {
			return worship.ErrNotPublicDomain
		}
	}
	return nil
}

// DeleteService removes a service, or returns worship.ErrNotFound.
func (s *Store) DeleteService(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM services WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("deleting service: %w", err)
	}
	return oneRow(res, worship.ErrNotFound)
}

// SetCurrentService chooses the current service, or returns
// worship.ErrNotFound.
func (s *Store) SetCurrentService(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `INSERT INTO current_service (one, service_id)
		SELECT 1, id FROM services WHERE id = ?
		ON CONFLICT (one) DO UPDATE SET service_id = excluded.service_id`, id)
	if err != nil {
		return fmt.Errorf("choosing service: %w", err)
	}
	return oneRow(res, worship.ErrNotFound)
}

// ListServices returns the services, the newest dates first.
func (s *Store) ListServices(ctx context.Context, limit, offset int) ([]worship.Summary, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.title, s.date, s.version, c.one IS NOT NULL
		FROM services s LEFT JOIN current_service c ON c.service_id = s.id
		ORDER BY s.date DESC, s.id LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("listing services: %w", err)
	}
	defer func() { _ = rows.Close() }()
	list := []worship.Summary{}
	for rows.Next() {
		var v worship.Summary
		if err := rows.Scan(&v.ID, &v.Title, &v.Date, &v.Version, &v.Current); err != nil {
			return nil, fmt.Errorf("listing services: %w", err)
		}
		list = append(list, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing services: %w", err)
	}
	return list, nil
}
