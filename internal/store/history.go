package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/history"
)

var _ history.Store = (*Store)(nil)

// AddHistory keeps an entry unless the item already has one for the day, and
// removes the days before keepFrom.
func (s *Store) AddHistory(ctx context.Context, e history.Entry, keepFrom string) error {
	_, err := s.AddHistoryBatch(ctx, []history.Entry{e}, keepFrom)
	return err
}

// AddHistoryBatch is AddHistory for many entries in one transaction. It returns
// how many were new.
func (s *Store) AddHistoryBatch(ctx context.Context, entries []history.Entry, keepFrom string) (int, error) {
	added := 0
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM history WHERE day < ?", keepFrom); err != nil {
			return fmt.Errorf("removing old history: %w", err)
		}
		for _, e := range entries {
			res, err := tx.ExecContext(ctx, `INSERT INTO history
				(day, service_id, service_title, service_date, item_id, kind, title, song_id, reference, shown_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (day, service_id, item_id) DO NOTHING`,
				e.Day, e.ServiceID, e.ServiceTitle, e.ServiceDate, e.ItemID, e.Kind, e.Title, e.SongID, e.Reference,
				e.ShownAt.UnixNano())
			if err != nil {
				return fmt.Errorf("saving history: %w", err)
			}
			n, err := res.RowsAffected()
			if err != nil {
				return fmt.Errorf("saving history: %w", err)
			}
			added += int(n)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return added, nil
}

// UnsentHistory returns up to limit entries that HistorySent has not passed,
// the oldest first, and the id of the last of them.
func (s *Store) UnsentHistory(ctx context.Context, limit int) ([]history.Entry, int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, day, service_id, service_title, service_date, item_id, kind,
			title, song_id, reference, shown_at
		FROM history WHERE id > COALESCE((SELECT last_id FROM history_sent), 0) ORDER BY id LIMIT ?`, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("reading unsent history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var list []history.Entry
	var last int64
	for rows.Next() {
		var e history.Entry
		var shown int64
		if err := rows.Scan(&last, &e.Day, &e.ServiceID, &e.ServiceTitle, &e.ServiceDate, &e.ItemID, &e.Kind,
			&e.Title, &e.SongID, &e.Reference, &shown); err != nil {
			return nil, 0, fmt.Errorf("reading unsent history: %w", err)
		}
		e.ShownAt = time.Unix(0, shown).UTC()
		list = append(list, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("reading unsent history: %w", err)
	}
	return list, last, nil
}

// HistorySent records that the entries up to the id last need not be sent.
func (s *Store) HistorySent(ctx context.Context, last int64) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO history_sent (one, last_id) VALUES (1, ?)
		ON CONFLICT (one) DO UPDATE SET last_id = excluded.last_id`, last); err != nil {
		return fmt.Errorf("saving how much history was sent: %w", err)
	}
	return nil
}

// ListHistory returns what was shown, one element for each service and day, the
// newest first. A page counts those elements, so none is cut in two.
func (s *Store) ListHistory(ctx context.Context, limit, offset int) ([]history.Service, error) {
	rows, err := s.db.QueryContext(ctx, `WITH page AS (
			SELECT day, service_id, MIN(shown_at) AS first FROM history
			GROUP BY day, service_id ORDER BY day DESC, first DESC, service_id LIMIT ? OFFSET ?)
		SELECT h.day, h.service_id, h.service_title, h.service_date, h.kind, h.title, h.song_id, h.reference, h.shown_at
		FROM page p JOIN history h ON h.day = p.day AND h.service_id = p.service_id
		ORDER BY p.day DESC, p.first DESC, p.service_id, h.shown_at, h.id`, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("listing history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	list := []history.Service{}
	for rows.Next() {
		var v history.Service
		var item history.Item
		var shown int64
		if err := rows.Scan(&v.Day, &v.ServiceID, &v.Title, &v.Date,
			&item.Kind, &item.Title, &item.SongID, &item.Reference, &shown); err != nil {
			return nil, fmt.Errorf("listing history: %w", err)
		}
		item.ShownAt = time.Unix(0, shown).UTC()
		if n := len(list); n == 0 || list[n-1].Day != v.Day || list[n-1].ServiceID != v.ServiceID {
			list = append(list, v)
		}
		last := &list[len(list)-1]
		last.Items = append(last.Items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing history: %w", err)
	}
	return list, nil
}
