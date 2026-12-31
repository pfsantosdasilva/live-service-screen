package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/library"
)

var _ library.Store = (*Store)(nil)

// CreateSong stores a new song, unless there are already limit of them.
func (s *Store) CreateSong(ctx context.Context, song library.Song, ix library.Index, limit int) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		// The transaction holds the write lock, so the count stays true.
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM songs").Scan(&n); err != nil {
			return fmt.Errorf("counting songs: %w", err)
		}
		if n >= limit {
			return library.ErrFull
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO songs
			(id, title, author, translator, source, lyrics, public_domain, version, updated_at, search_title, search)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			song.ID, song.Title, song.Author, song.Translator, song.Source, song.Lyrics, song.PublicDomain,
			song.Version, song.UpdatedAt.UnixNano(), ix.Title, ix.All); err != nil {
			return fmt.Errorf("saving song: %w", err)
		}
		return nil
	})
}

// Song returns one song, or library.ErrNotFound.
func (s *Store) Song(ctx context.Context, id string) (library.Song, error) {
	return readSong(ctx, s.db, id)
}

func readSong(ctx context.Context, q querier, id string) (library.Song, error) {
	song := library.Song{ID: id}
	var updated int64
	err := q.QueryRowContext(ctx, `SELECT title, author, translator, source, lyrics, public_domain, version, updated_at
		FROM songs WHERE id = ?`, id).
		Scan(&song.Title, &song.Author, &song.Translator, &song.Source, &song.Lyrics, &song.PublicDomain,
			&song.Version, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return library.Song{}, library.ErrNotFound
	}
	if err != nil {
		return library.Song{}, fmt.Errorf("reading song: %w", err)
	}
	song.UpdatedAt = time.Unix(0, updated).UTC()
	return song, nil
}

// UpdateSong replaces a song that is still at the expected version. Otherwise
// it returns library.ErrStale with the current song.
func (s *Store) UpdateSong(ctx context.Context, song library.Song, ix library.Index, expected int64) (library.Song, error) {
	var result library.Song
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		current, err := readSong(ctx, tx, song.ID)
		if err != nil {
			return err
		}
		if current.Version != expected {
			result = current
			return library.ErrStale
		}
		song.Version = expected + 1
		if _, err := tx.ExecContext(ctx, `UPDATE songs SET title = ?, author = ?, translator = ?, source = ?, lyrics = ?,
			public_domain = ?, version = ?, updated_at = ?, search_title = ?, search = ? WHERE id = ?`,
			song.Title, song.Author, song.Translator, song.Source, song.Lyrics, song.PublicDomain,
			song.Version, song.UpdatedAt.UnixNano(), ix.Title, ix.All, song.ID); err != nil {
			return fmt.Errorf("saving song: %w", err)
		}
		result = song
		return nil
	})
	if err != nil && !errors.Is(err, library.ErrStale) {
		return library.Song{}, err
	}
	return result, err
}

// DeleteSong removes a song. It returns library.ErrNotFound if there is none,
// and library.ErrInUse if a service has it.
func (s *Store) DeleteSong(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		// The transaction holds the write lock, so no service can take the
		// song between the check and the delete.
		var used bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM service_items WHERE song_id = ?)", id).
			Scan(&used); err != nil {
			return fmt.Errorf("checking the services: %w", err)
		}
		if used {
			return library.ErrInUse
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM songs WHERE id = ?", id)
		if err != nil {
			return fmt.Errorf("deleting song: %w", err)
		}
		return oneRow(res, library.ErrNotFound)
	})
}

// oneRow returns missing if the statement changed nothing.
func oneRow(res sql.Result, missing error) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("counting rows: %w", err)
	}
	if n == 0 {
		return missing
	}
	return nil
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

// SearchSongs returns the songs that contain every word, those with all words
// in the title first, then by title. With no words it lists every song.
func (s *Store) SearchSongs(ctx context.Context, words []string, limit, offset int) ([]library.Summary, error) {
	where, inTitle := []string{"1"}, []string{}
	var patterns []any
	for _, w := range words {
		where = append(where, `search LIKE ? ESCAPE '\'`)
		inTitle = append(inTitle, `search_title LIKE ? ESCAPE '\'`)
		patterns = append(patterns, "%"+likeEscaper.Replace(w)+"%")
	}
	order := ""
	if len(words) > 0 {
		order = "(" + strings.Join(inTitle, " AND ") + ") DESC, "
	}
	// Only fixed text is joined into the query; the words are parameters.
	query := "SELECT id, title, author, version, public_domain FROM songs WHERE " + strings.Join(where, " AND ") + //nolint:gosec
		" ORDER BY " + order + "search_title, id LIMIT ? OFFSET ?"
	args := append(append(append([]any{}, patterns...), patterns...), limit, offset)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("searching songs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	songs := []library.Summary{}
	for rows.Next() {
		var song library.Summary
		if err := rows.Scan(&song.ID, &song.Title, &song.Author, &song.Version, &song.PublicDomain); err != nil {
			return nil, fmt.Errorf("searching songs: %w", err)
		}
		songs = append(songs, song)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("searching songs: %w", err)
	}
	return songs, nil
}
