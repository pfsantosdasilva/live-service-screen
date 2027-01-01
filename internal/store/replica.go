package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/replica"
)

// ReplicaETag returns the tag of what ReplicaSnapshot would return now.
func (s *Store) ReplicaETag(ctx context.Context) (string, error) {
	var etag string
	err := s.inReadTx(ctx, func(tx *sql.Tx) error {
		tag := replica.NewTag()
		each := func(query string, add func(string, int64)) error {
			return scanEach(ctx, tx, query, func(rows *sql.Rows) error {
				var id string
				var version int64
				if err := rows.Scan(&id, &version); err != nil {
					return err
				}
				add(id, version)
				return nil
			})
		}
		if err := each("SELECT id, version FROM songs ORDER BY id", tag.Song); err != nil {
			return err
		}
		if err := each("SELECT id, version FROM services ORDER BY id", tag.Service); err != nil {
			return err
		}
		current, err := currentID(ctx, tx)
		etag = tag.ETag(current)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("tagging the library: %w", err)
	}
	return etag, nil
}

// ReplicaSnapshot reads the whole library at one moment, with its tag. It
// fails with replica.ErrTooLarge once the text read passes maxBytes.
func (s *Store) ReplicaSnapshot(ctx context.Context, maxBytes int) (replica.Snapshot, string, error) {
	snapshot := replica.Snapshot{Songs: []replica.Song{}, Services: []replica.Service{}}
	var etag string
	size := 0
	grow := func(texts ...string) error {
		for _, t := range texts {
			size += len(t)
		}
		if size > maxBytes {
			return replica.ErrTooLarge
		}
		return nil
	}
	err := s.inReadTx(ctx, func(tx *sql.Tx) error {
		tag := replica.NewTag()
		err := scanEach(ctx, tx, `SELECT id, title, author, translator, source, lyrics, public_domain,
			version, updated_at FROM songs ORDER BY id`,
			func(rows *sql.Rows) error {
				var v replica.Song
				var updated int64
				if err := rows.Scan(&v.ID, &v.Title, &v.Author, &v.Translator, &v.Source, &v.Lyrics, &v.PublicDomain,
					&v.Version, &updated); err != nil {
					return err
				}
				v.UpdatedAt = time.Unix(0, updated).UTC()
				tag.Song(v.ID, v.Version)
				snapshot.Songs = append(snapshot.Songs, v)
				return grow(v.ID, v.Title, v.Author, v.Translator, v.Source, v.Lyrics)
			})
		if err != nil {
			return err
		}

		at := map[string]int{} // service id to its place
		err = scanEach(ctx, tx, "SELECT id, title, date, version, updated_at FROM services ORDER BY id",
			func(rows *sql.Rows) error {
				v := replica.Service{Items: []replica.Item{}}
				var updated int64
				if err := rows.Scan(&v.ID, &v.Title, &v.Date, &v.Version, &updated); err != nil {
					return err
				}
				v.UpdatedAt = time.Unix(0, updated).UTC()
				tag.Service(v.ID, v.Version)
				at[v.ID] = len(snapshot.Services)
				snapshot.Services = append(snapshot.Services, v)
				return grow(v.ID, v.Title)
			})
		if err != nil {
			return err
		}

		err = scanEach(ctx, tx, `SELECT service_id, id, kind, COALESCE(song_id, ''), COALESCE(reference, ''),
			COALESCE(title, ''), COALESCE(text, ''), COALESCE(photo_id, ''), COALESCE(caption, '') FROM service_items ORDER BY service_id, position`,
			func(rows *sql.Rows) error {
				var service string
				var v replica.Item
				if err := rows.Scan(&service, &v.ID, &v.Kind, &v.SongID, &v.Reference, &v.Title, &v.Text,
					&v.Photo, &v.Caption); err != nil {
					return err
				}
				i := at[service]
				snapshot.Services[i].Items = append(snapshot.Services[i].Items, v)
				return grow(v.ID, v.SongID, v.Reference, v.Title, v.Text, v.Photo, v.Caption)
			})
		if err != nil {
			return err
		}

		snapshot.Current, err = currentID(ctx, tx)
		etag = tag.ETag(snapshot.Current)
		return err
	})
	if err != nil {
		return replica.Snapshot{}, "", fmt.Errorf("reading the library: %w", err)
	}
	return snapshot, etag, nil
}

// ReplicaApplied returns the tag of the snapshot last applied, or nothing.
func (s *Store) ReplicaApplied(ctx context.Context) (string, error) {
	var etag string
	err := s.db.QueryRowContext(ctx, "SELECT etag FROM replica").Scan(&etag)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("reading the applied tag: %w", err)
	}
	return etag, nil
}

// ApplyReplica replaces the songs, services and current service with the
// snapshot, all or nothing, keeping its ids and versions. Accounts, sessions
// and history are not touched: nothing of theirs refers to these tables.
func (s *Store) ApplyReplica(ctx context.Context, snapshot replica.Snapshot, etag string) error {
	checked, err := snapshot.Check()
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if len(checked.Songs) == 0 && len(checked.Services) == 0 {
			var has bool
			if err := tx.QueryRowContext(ctx,
				"SELECT EXISTS (SELECT 1 FROM songs) OR EXISTS (SELECT 1 FROM services)").Scan(&has); err != nil {
				return fmt.Errorf("checking the copy: %w", err)
			}
			if has {
				return replica.ErrEmpty
			}
		}
		// The services go first, with their items and the current choice: a song
		// in use cannot be deleted.
		for _, query := range []string{"DELETE FROM services", "DELETE FROM songs"} {
			if _, err := tx.ExecContext(ctx, query); err != nil {
				return fmt.Errorf("clearing the copy: %w", err)
			}
		}
		for _, v := range checked.Songs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO songs
				(id, title, author, translator, source, lyrics, public_domain, version, updated_at, search_title, search)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				v.Song.ID, v.Song.Title, v.Song.Author, v.Song.Translator, v.Song.Source, v.Song.Lyrics,
				v.Song.PublicDomain, v.Song.Version, v.Song.UpdatedAt.UnixNano(), v.Index.Title, v.Index.All); err != nil {
				return fmt.Errorf("copying a song: %w", err)
			}
		}
		for _, v := range checked.Services {
			if err := insertService(ctx, tx, v.Service, len(checked.Services)); err != nil {
				return err
			}
			if err := replaceItems(ctx, tx, v.Service, v.Items); err != nil {
				return err
			}
		}
		if checked.Current != "" {
			if _, err := tx.ExecContext(ctx, "INSERT INTO current_service (one, service_id) VALUES (1, ?)",
				checked.Current); err != nil {
				return fmt.Errorf("choosing the current service: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO replica (one, etag) VALUES (1, ?)
			ON CONFLICT (one) DO UPDATE SET etag = excluded.etag`, etag); err != nil {
			return fmt.Errorf("saving the applied tag: %w", err)
		}
		return nil
	})
}

// inReadTx runs f in a transaction that sees one moment and takes no write
// lock: the data source name makes other transactions take it at once.
func (s *Store) inReadTx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("starting transaction: %w", err)
	}
	// There is nothing to commit.
	defer func() { _ = tx.Rollback() }()
	return f(tx)
}

func scanEach(ctx context.Context, tx *sql.Tx, query string, scan func(*sql.Rows) error) error {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func currentID(ctx context.Context, tx *sql.Tx) (string, error) {
	var id string
	err := tx.QueryRowContext(ctx, "SELECT service_id FROM current_service").Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}
