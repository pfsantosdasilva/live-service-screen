// Package replica is the copy of the library that a church laptop takes from
// the online server: what is sent, and what is accepted.
package replica

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/worship"
)

// Path is the route that serves a snapshot.
const Path = "/v1/sync/snapshot"

// MaxSize bounds a snapshot, in bytes: the server that builds it has little
// memory, and the laptop must not take whatever it is sent.
const MaxSize = 32 << 20

var (
	// ErrTooLarge says that the library no longer fits in a snapshot.
	ErrTooLarge = errors.New("replica: the snapshot is too large")
	// ErrEmpty says that an empty snapshot was not allowed to wipe a copy that
	// has content: far more likely a mistake than a wish.
	ErrEmpty = errors.New("replica: the snapshot is empty and the copy is not")
)

// Snapshot is the whole library at one moment.
type Snapshot struct {
	Songs    []Song    `json:"songs"`
	Services []Service `json:"services"`
	Current  string    `json:"current"` // id of the current service, or empty
}

// Song is a song as it is stored.
type Song struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Author     string `json:"author"`
	Translator string `json:"translator,omitempty"`
	Source     string `json:"source,omitempty"`
	Lyrics     string `json:"lyrics"`
	// Missing, as from an older server, means not confirmed.
	PublicDomain bool      `json:"public_domain,omitempty"`
	Version      int64     `json:"version"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Service is a service with its items in order.
type Service struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Date      string    `json:"date"`
	Version   int64     `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
	Items     []Item    `json:"items"`
}

// Item is one item as it is stored: a title and text of an announcement only,
// a photo id and caption of a photo only. The file of a photo is not here.
type Item struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	SongID    string `json:"song_id,omitempty"`
	Reference string `json:"reference,omitempty"`
	Title     string `json:"title,omitempty"`
	Text      string `json:"text,omitempty"`
	Photo     string `json:"photo,omitempty"`
	Caption   string `json:"caption,omitempty"`
}

// Tag makes the ETag of a snapshot from ids and versions alone, so that it
// costs no reading of lyrics. Add the songs and then the services, each in
// order of id.
type Tag struct{ h hash.Hash }

// format grows when a snapshot gains fields, so that a copy made before is
// fetched again although no version changed.
const format = 3

// NewTag returns an empty Tag.
func NewTag() Tag {
	t := Tag{sha256.New()}
	_, _ = fmt.Fprintf(t.h, "format %d\n", format)
	return t
}

// Song adds a song.
func (t Tag) Song(id string, version int64) { _, _ = fmt.Fprintf(t.h, "song %q %d\n", id, version) }

// Service adds a service.
func (t Tag) Service(id string, version int64) {
	_, _ = fmt.Fprintf(t.h, "service %q %d\n", id, version)
}

// ETag ends the tag with the current service and returns it, quoted.
func (t Tag) ETag(current string) string {
	_, _ = fmt.Fprintf(t.h, "current %q\n", current)
	return `"` + hex.EncodeToString(t.h.Sum(nil)[:16]) + `"`
}

// Encode writes s as JSON of at most limit bytes. It goes piece by piece, so
// that a library far too large is refused before it is all in memory twice.
func Encode(s Snapshot, limit int) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	var err error
	add := func(separator string, v any) {
		if err != nil {
			return
		}
		b.WriteString(separator)
		if err = enc.Encode(v); err == nil && b.Len() > limit {
			err = ErrTooLarge
		}
	}
	comma := func(i int) string {
		if i == 0 {
			return ""
		}
		return ","
	}
	b.WriteString(`{"songs":[`)
	for i, song := range s.Songs {
		add(comma(i), song)
	}
	b.WriteString(`],"services":[`)
	for i, service := range s.Services {
		add(comma(i), service)
	}
	add(`],"current":`, s.Current)
	b.WriteString("}")
	if err == nil && b.Len() > limit {
		err = ErrTooLarge
	}
	if err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Checked is a snapshot that may be stored.
type Checked struct {
	Songs    []CheckedSong
	Services []CheckedService
	Current  string
}

// CheckedSong is a song and what searches look in.
type CheckedSong struct {
	Song  library.Song
	Index library.Index
}

// CheckedService is a service and its items.
type CheckedService struct {
	Service worship.Service
	Items   []worship.Change
}

// Check accepts a snapshot only as a whole, by the rules that the library and
// the services have for what people write. Its errors never repeat a value
// that could be lyrics.
func (s Snapshot) Check() (Checked, error) {
	if len(s.Songs) > library.MaxSongs || len(s.Services) > worship.MaxServices {
		return Checked{}, errors.New("replica: too many songs or services")
	}
	c := Checked{Current: s.Current}

	songs := map[string]bool{}
	for i, v := range s.Songs {
		if !validID(v.ID) || songs[v.ID] || v.Version < 1 {
			return Checked{}, fmt.Errorf("replica: song %d has a bad or repeated id or version", i+1)
		}
		songs[v.ID] = true
		song, ix, err := library.Adopt(library.Song{
			ID: v.ID, Version: v.Version, UpdatedAt: v.UpdatedAt,
			Fields: library.Fields{
				Title: v.Title, Author: v.Author, Translator: v.Translator, Source: v.Source,
				Lyrics: v.Lyrics, PublicDomain: v.PublicDomain,
			},
		})
		if err != nil {
			return Checked{}, fmt.Errorf("replica: song %d: %w", i+1, err)
		}
		c.Songs = append(c.Songs, CheckedSong{song, ix})
	}

	services := map[string]bool{}
	for i, v := range s.Services {
		if !validID(v.ID) || services[v.ID] || v.Version < 1 {
			return Checked{}, fmt.Errorf("replica: service %d has a bad or repeated id or version", i+1)
		}
		services[v.ID] = true
		service := worship.Service{
			ID: v.ID, Title: v.Title, Date: v.Date, Version: v.Version, UpdatedAt: v.UpdatedAt,
		}
		for _, item := range v.Items {
			if !validID(item.ID) || (item.Kind == worship.KindSong && !songs[item.SongID]) {
				return Checked{}, fmt.Errorf("replica: service %d has an item with a bad id or an unknown song", i+1)
			}
			service.Items = append(service.Items, worship.Item{
				ID: item.ID, Kind: item.Kind, SongID: item.SongID, Reference: item.Reference,
				Title: item.Title, Text: item.Text, PhotoID: item.Photo, Caption: item.Caption,
			})
		}
		service, items, err := worship.Adopt(service)
		if err != nil {
			return Checked{}, fmt.Errorf("replica: service %d: %w", i+1, err)
		}
		c.Services = append(c.Services, CheckedService{service, items})
	}

	if s.Current != "" && !services[s.Current] {
		return Checked{}, errors.New("replica: the current service is not in the snapshot")
	}
	return c, nil
}

// validID accepts what live.State takes as an id, but not an empty one.
func validID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range []byte(id) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}
