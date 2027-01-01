// Package worship keeps the services of the church: what each one shows, in
// order, and which one the screens run now.
package worship

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/bible"
	"github.com/pfsantosdasilva/live-service-screen/internal/control"
	"github.com/pfsantosdasilva/live-service-screen/internal/library"
	"github.com/pfsantosdasilva/live-service-screen/internal/media"
)

const (
	// MaxServices is how many services are kept.
	MaxServices = 1000
	// MaxItems is how many items one service holds.
	MaxItems = 50

	// KindSong is an item that shows a song of the library.
	KindSong = "song"
	// KindBible is an item that shows a passage of the Bible.
	KindBible = "bible"
	// KindAnnouncement is an item that shows words written for this service.
	KindAnnouncement = "announcement"

	// MaxAnnouncementLen bounds the text of an announcement, in bytes.
	MaxAnnouncementLen = 2000
	// MaxAnnouncementSlides bounds the slides of one announcement.
	MaxAnnouncementSlides = 20

	// storeTimeout bounds a call, so that a phone is not left waiting.
	storeTimeout = 3 * time.Second
)

var (
	// ErrNotFound says that there is no service with that id.
	ErrNotFound = errors.New("worship: no such service")
	// ErrStale says that the service changed since the version that was edited.
	ErrStale = errors.New("worship: the service changed")
	// ErrFull says that no more services fit.
	ErrFull = errors.New("worship: too many services")
	// ErrNotPublicDomain says that a song that was to be added is not
	// confirmed as public domain.
	ErrNotPublicDomain = errors.New("worship: the song is not confirmed as public domain")
)

// Service is one meeting of the church.
type Service struct {
	ID        string
	Title     string
	Date      string // YYYY-MM-DD
	Version   int64  // grows with every change
	UpdatedAt time.Time
	Current   bool // whether the screens run it
	Items     []Item
}

// Item is one part of a service.
type Item struct {
	ID        string // unique in the service, and kept when it moves
	Kind      string
	SongID    string // of a song
	Reference string // of a passage, in canonical form
	Text      string // of an announcement
	PhotoID   string // of a photo
	Caption   string // of a photo, may be empty
	// Title is stored for an announcement only. It and the rest are otherwise
	// read from the song or the Bible.
	Title  string
	Lyrics string
	// PublicDomain is of a song: whether its words are confirmed as free to
	// show.
	PublicDomain bool
	Slides       []control.Slide
}

// showable reports whether the words of the item may reach a screen.
func (i Item) showable() bool {
	return i.Kind != KindSong || i.PublicDomain
}

// Summary is what a list of services shows.
type Summary struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Date    string `json:"date"`
	Version int64  `json:"version"`
	Current bool   `json:"current"`
}

// Announcement is the words of an item written for one service.
type Announcement struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// Entry is one item of a changed service: a song, a passage or an
// announcement, and the id of the item if the service already had it. An id
// alone keeps a photo: photos are added with AddPhoto.
type Entry struct {
	ID           string
	SongID       string
	Reference    string // as typed
	Announcement *Announcement
}

// Change is an item to store.
type Change struct {
	ID        string
	Kind      string
	SongID    string
	Reference string
	Title     string // of an announcement
	Text      string // of an announcement
	PhotoID   string // of a new or copied photo
	Caption   string // of a new or copied photo
	New       bool   // otherwise the service must already have the id of this kind
	// Copied says that the item is taken as it is from a service that exists,
	// so its song may be one that is no longer confirmed.
	Copied bool
}

// Store keeps the services. A service it returns has its items in order, with
// the title and lyrics of their songs, all read at one moment.
type Store interface {
	// CreateService fails with ErrFull if there are already limit services.
	CreateService(ctx context.Context, s Service, limit int) error
	// ServiceByID fails with ErrNotFound.
	ServiceByID(ctx context.Context, id string) (Service, error)
	// CurrentService fails with ErrNotFound if no service is chosen.
	CurrentService(ctx context.Context) (Service, error)
	// UpdateService replaces the title, date and items if the version is still
	// expected, and returns the service. Otherwise it fails with ErrStale and
	// returns the current one. An unknown song, an id of an item the service
	// does not have, or one it has with another kind, is a *library.InputError.
	// An item that takes a song it did not have, one not confirmed as public
	// domain, is ErrNotPublicDomain.
	UpdateService(ctx context.Context, s Service, items []Change, expected int64) (Service, error)
	DeleteService(ctx context.Context, id string) error
	// AddItem appends a photo item to the current service, if that is still id
	// at the expected version, and returns the service. It fails with
	// ErrNoCurrent, or with ErrStale and the current service.
	AddItem(ctx context.Context, id string, expected int64, item Change, at time.Time) (Service, error)
	// RemovePhotoItem removes a photo item of the current service and returns
	// that, or fails with ErrNoPhoto.
	RemovePhotoItem(ctx context.Context, item string, at time.Time) (Service, error)
	// PhotoIDs returns the photos that items of any service refer to.
	PhotoIDs(ctx context.Context) ([]string, error)
	// CopyService stores s with the items of the service from under new ids,
	// and returns it. It fails with ErrNotFound or ErrFull.
	CopyService(ctx context.Context, from string, s Service, limit int) (Service, error)
	SetCurrentService(ctx context.Context, id string) error
	// ListServices returns the newest dates first.
	ListServices(ctx context.Context, limit, offset int) ([]Summary, error)
}

// Planner validates what goes into the store.
type Planner struct {
	store  Store
	photos Photos // nil without a place for photos
}

// New returns a Planner.
func New(store Store) *Planner {
	return &Planner{store: store}
}

// Create saves a new service with no items.
func (p *Planner) Create(ctx context.Context, title, date string) (Service, error) {
	s, err := check(title, date)
	if err != nil {
		return Service{}, err
	}
	// 26 letters and digits, which live.State accepts as an id.
	s.ID, s.Version, s.UpdatedAt, s.Items = rand.Text(), 1, time.Now().UTC(), []Item{}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	if err := p.store.CreateService(ctx, s, MaxServices); err != nil {
		return Service{}, fmt.Errorf("worship: saving a service: %w", err)
	}
	return s, nil
}

// Get returns a service and the slides of its items.
func (p *Planner) Get(ctx context.Context, id string) (Service, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	s, err := p.store.ServiceByID(ctx, id)
	if err != nil {
		return Service{}, fmt.Errorf("worship: reading a service: %w", err)
	}
	return withSlides(s)
}

// Update replaces a service that is still at version, items and all. With
// ErrStale it returns the current service.
func (p *Planner) Update(ctx context.Context, id string, version int64, title, date string, entries []Entry) (Service, error) {
	s, err := check(title, date)
	if err != nil {
		return Service{}, err
	}
	changes, err := changesOf(entries)
	if err != nil {
		return Service{}, err
	}
	s.ID, s.UpdatedAt = id, time.Now().UTC()
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	saved, err := p.store.UpdateService(ctx, s, changes, version)
	switch {
	case errors.Is(err, ErrStale):
		current, slidesErr := withSlides(saved)
		if slidesErr != nil {
			return Service{}, slidesErr
		}
		return current, ErrStale
	case err != nil:
		return Service{}, fmt.Errorf("worship: saving a service: %w", err)
	}
	return withSlides(saved)
}

// Copy saves a new service with the items of another one.
func (p *Planner) Copy(ctx context.Context, from, title, date string) (Service, error) {
	s, err := check(title, date)
	if err != nil {
		return Service{}, err
	}
	s.ID, s.Version, s.UpdatedAt = rand.Text(), 1, time.Now().UTC()
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	saved, err := p.store.CopyService(ctx, from, s, MaxServices)
	if err != nil {
		return Service{}, fmt.Errorf("worship: copying a service: %w", err)
	}
	return withSlides(saved)
}

// Delete removes a service. If it was the current one, none is.
func (p *Planner) Delete(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	if err := p.store.DeleteService(ctx, id); err != nil {
		return fmt.Errorf("worship: deleting a service: %w", err)
	}
	return nil
}

// Choose makes a service the one the screens run.
func (p *Planner) Choose(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	if err := p.store.SetCurrentService(ctx, id); err != nil {
		return fmt.Errorf("worship: choosing a service: %w", err)
	}
	return nil
}

// List returns up to limit services, and whether there are more after them.
func (p *Planner) List(ctx context.Context, limit, offset int) ([]Summary, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	list, err := p.store.ListServices(ctx, limit+1, offset)
	if err != nil {
		return nil, false, fmt.Errorf("worship: listing services: %w", err)
	}
	if len(list) > limit {
		return list[:limit], true, nil
	}
	return list, false, nil
}

// Orders gives the controller the current service, or an empty order while none
// is chosen.
func (p *Planner) Orders() control.Orders {
	return orders{p}
}

type orders struct{ planner *Planner }

// Current returns the chosen service as an order. It is the only way from a
// service to the screens, and so the one place that keeps songs that are not
// confirmed as public domain off them.
func (o orders) Current(ctx context.Context) (control.Order, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	s, err := o.planner.store.CurrentService(ctx)
	if errors.Is(err, ErrNotFound) {
		return control.Order{Items: []control.Item{}}, nil
	}
	if err != nil {
		return control.Order{}, fmt.Errorf("worship: reading the current service: %w", err)
	}
	if s, err = withSlides(s); err != nil {
		return control.Order{}, err
	}
	order := control.Order{Service: s.ID, Title: s.Title, Date: s.Date, Items: make([]control.Item, 0, len(s.Items))}
	for _, item := range s.Items {
		if !item.showable() {
			continue
		}
		order.Items = append(order.Items, control.Item{ID: item.ID, Title: item.Title, Slides: item.Slides,
			Kind: item.Kind, SongID: item.SongID, Reference: item.Reference,
			Photo: item.PhotoID, Caption: item.Caption})
	}
	return order, nil
}

// withSlides divides the text of each item, once for a repeated song.
func withSlides(s Service) (Service, error) {
	done := map[string][]control.Slide{}
	for i := range s.Items {
		item := &s.Items[i]
		if item.Kind == KindBible {
			ref, slides, err := bible.Passage(item.Reference)
			if err != nil {
				// Not the caller's input here either.
				return Service{}, errors.New("worship: stored item " + item.ID + ": " + err.Error())
			}
			item.Title, item.Slides = ref.String(), slides
			continue
		}
		if item.Kind == KindPhoto {
			if item.Title = item.Caption; item.Title == "" {
				item.Title = untitled
			}
			item.Slides = []control.Slide{{Label: item.Caption, Image: item.PhotoID}}
			continue
		}
		if item.Kind == KindAnnouncement {
			slides, err := library.TextSlides(item.Text)
			if err != nil {
				return Service{}, errors.New("worship: stored item " + item.ID + ": " + err.Error())
			}
			item.Slides = slides
			continue
		}
		slides, ok := done[item.SongID]
		if !ok {
			var err error
			if slides, err = library.Slides(item.Lyrics); err != nil {
				// Not the caller's input: it must not look like it.
				return Service{}, errors.New("worship: stored song " + item.SongID + ": " + err.Error())
			}
			done[item.SongID] = slides
		}
		item.Slides = slides
	}
	return s, nil
}

// Adopt checks a service copied from another server, keeping its ids, version
// and time, and returns it with the items to store.
func Adopt(s Service) (Service, []Change, error) {
	service, err := check(s.Title, s.Date)
	if err != nil {
		return Service{}, nil, err
	}
	service.ID, service.Version, service.UpdatedAt = s.ID, s.Version, s.UpdatedAt
	if len(s.Items) > MaxItems {
		return Service{}, nil, &library.InputError{Field: "items", Reason: fmt.Sprintf("are more than %d", MaxItems)}
	}
	changes := make([]Change, len(s.Items))
	seen := map[string]bool{}
	for i, item := range s.Items {
		e := Entry{ID: item.ID}
		switch item.Kind {
		case KindSong:
			e.SongID = item.SongID
		case KindBible:
			e.Reference = item.Reference
		case KindAnnouncement:
			e.Announcement = &Announcement{Title: item.Title, Text: item.Text}
		}
		var change Change
		if item.Kind == KindPhoto {
			change, err = adoptPhoto(item, i+1)
		} else {
			// An unknown kind names nothing, which changeOf refuses.
			change, err = changeOf(e, i+1)
		}
		if err != nil {
			return Service{}, nil, err
		}
		if item.ID == "" || seen[item.ID] {
			return Service{}, nil, &library.InputError{Field: "items", Reason: fmt.Sprintf("repeat or lack an id at position %d", i+1)}
		}
		seen[item.ID] = true
		change.New, change.Copied = true, true
		changes[i] = change
	}
	return service, changes, nil
}

// adoptPhoto checks a photo item of a copied service. Its file may be missing.
func adoptPhoto(item Item, position int) (Change, error) {
	caption, err := CheckCaption(item.Caption)
	if err != nil || !media.ValidID(item.PhotoID) {
		return Change{}, &library.InputError{Field: "items",
			Reason: fmt.Sprintf("have a bad photo at position %d", position)}
	}
	return Change{ID: item.ID, Kind: KindPhoto, PhotoID: item.PhotoID, Caption: caption}, nil
}

// check validates the fields and returns the service they make.
func check(title, date string) (Service, error) {
	title, err := library.OneLine("title", title)
	if err != nil {
		return Service{}, err
	}
	if title == "" {
		return Service{}, &library.InputError{Field: "title", Reason: "is empty"}
	}
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return Service{}, &library.InputError{Field: "date", Reason: "must be a day written as YYYY-MM-DD"}
	}
	return Service{Title: title, Date: date}, nil
}

// changesOf gives an id to each new item.
func changesOf(entries []Entry) ([]Change, error) {
	if len(entries) > MaxItems {
		return nil, &library.InputError{Field: "items", Reason: fmt.Sprintf("are more than %d", MaxItems)}
	}
	changes := make([]Change, len(entries))
	seen := map[string]bool{}
	for i, e := range entries {
		var change Change
		if e.ID != "" && e.SongID == "" && e.Reference == "" && e.Announcement == nil {
			// The store refuses an id that is not of a photo of the service.
			change = Change{ID: e.ID, Kind: KindPhoto}
		} else {
			var err error
			if change, err = changeOf(e, i+1); err != nil {
				return nil, err
			}
		}
		changes[i] = change
		if e.ID == "" {
			changes[i].ID, changes[i].New = rand.Text(), true
		} else if seen[e.ID] {
			return nil, &library.InputError{Field: "items", Reason: fmt.Sprintf("repeat an id at position %d", i+1)}
		}
		seen[changes[i].ID] = true
	}
	return changes, nil
}

// changeOf checks what an entry names. A passage is stored in canonical form.
func changeOf(e Entry, position int) (Change, error) {
	named := 0
	for _, has := range []bool{e.SongID != "", e.Reference != "", e.Announcement != nil} {
		if has {
			named++
		}
	}
	if named != 1 {
		return Change{}, &library.InputError{Field: "items",
			Reason: fmt.Sprintf("need one of song_id, reference or announcement at position %d", position)}
	}
	switch {
	case e.SongID != "":
		return Change{ID: e.ID, Kind: KindSong, SongID: e.SongID}, nil
	case e.Announcement != nil:
		a, err := checkAnnouncement(*e.Announcement)
		var input *library.InputError
		if errors.As(err, &input) {
			return Change{}, &library.InputError{Field: input.Field,
				Reason: fmt.Sprintf("%s at position %d", input.Reason, position)}
		}
		return Change{ID: e.ID, Kind: KindAnnouncement, Title: a.Title, Text: a.Text}, err
	}
	ref, _, err := bible.Passage(e.Reference)
	if err != nil {
		return Change{}, &library.InputError{Field: "reference",
			Reason: fmt.Sprintf("%s at position %d", bible.Reason(err), position)}
	}
	return Change{ID: e.ID, Kind: KindBible, Reference: ref.String()}, nil
}

// checkAnnouncement returns the announcement as it is stored.
func checkAnnouncement(a Announcement) (Announcement, error) {
	title, err := library.OneLine("title", a.Title)
	var input *library.InputError
	switch {
	case errors.As(err, &input):
		return Announcement{}, refusedAnnouncement("title " + input.Reason)
	case err != nil:
		return Announcement{}, err
	case title == "":
		return Announcement{}, refusedAnnouncement("title is empty")
	}
	text := strings.TrimSpace(library.Normalize(a.Text))
	if _, err := AnnouncementSlides(text); err != nil {
		return Announcement{}, err
	}
	return Announcement{Title: title, Text: text}, nil
}

// AnnouncementSlides divides the text of an announcement, or says why it is
// refused with a *library.InputError.
func AnnouncementSlides(text string) ([]control.Slide, error) {
	// Counted as stored, so a Windows line ending is one byte.
	text = strings.TrimSpace(library.Normalize(text))
	if len(text) > MaxAnnouncementLen {
		return nil, refusedAnnouncement(fmt.Sprintf("text is longer than %d bytes", MaxAnnouncementLen))
	}
	slides, err := library.TextSlides(text)
	var input *library.InputError
	switch {
	case errors.As(err, &input):
		return nil, refusedAnnouncement("text is refused: its words " + input.Reason)
	case err != nil:
		return nil, fmt.Errorf("worship: dividing an announcement: %w", err)
	case len(slides) == 0:
		return nil, refusedAnnouncement("text is empty")
	case len(slides) > MaxAnnouncementSlides:
		return nil, refusedAnnouncement(fmt.Sprintf("text makes more than %d slides", MaxAnnouncementSlides))
	}
	return slides, nil
}

func refusedAnnouncement(reason string) error {
	return &library.InputError{Field: "announcement", Reason: reason}
}
