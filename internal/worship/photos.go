package worship

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/library"
)

const (
	// KindPhoto is an item that shows a photo.
	KindPhoto = "photo"
	// MaxCaptionLen bounds the caption of a photo, in bytes: it is the label of
	// its slide, which the screens take no longer.
	MaxCaptionLen = 100

	// untitled names a photo without a caption in lists and in the history.
	untitled = "Foto"
)

var (
	// ErrNoCurrent says that no service is chosen.
	ErrNoCurrent = errors.New("worship: no current service")
	// ErrNoPhoto says that the current service has no photo item with that id.
	ErrNoPhoto = errors.New("worship: no such photo")
)

// Photos keeps the files of the photos; *media.Store is one.
type Photos interface {
	// Add stores a file and calls commit with its id. If commit fails, the file
	// is removed.
	Add(ctx context.Context, data []byte, commit func(id string) error) error
	// Sweep removes the files that used does not name.
	Sweep(ctx context.Context, used func(context.Context) ([]string, error)) error
}

// WithPhotos gives the planner the files of the photos, and returns it.
func (p *Planner) WithPhotos(photos Photos) *Planner {
	p.photos = photos
	return p
}

// CheckCaption returns the caption as it is stored, or why it is refused with a
// *library.InputError.
func CheckCaption(caption string) (string, error) {
	caption, err := library.OneLine("caption", caption)
	if err == nil && len(caption) > MaxCaptionLen {
		err = &library.InputError{Field: "caption", Reason: fmt.Sprintf("is longer than %d bytes", MaxCaptionLen)}
	}
	if err != nil {
		return "", err
	}
	return caption, nil
}

// AddPhoto stores a JPEG and appends it to the current service, which must be
// serviceID at version, and returns the service and the id of the new item.
// With ErrStale it returns the current service.
func (p *Planner) AddPhoto(ctx context.Context, serviceID string, version int64, caption string,
	jpeg []byte,
) (Service, string, error) {
	caption, err := CheckCaption(caption)
	if err != nil {
		return Service{}, "", err
	}
	if p.photos == nil {
		return Service{}, "", errors.New("worship: no place for photos")
	}
	item := Change{ID: rand.Text(), Kind: KindPhoto, Caption: caption, New: true}
	var saved Service
	err = p.photos.Add(ctx, jpeg, func(photo string) error {
		ctx, cancel := context.WithTimeout(ctx, storeTimeout)
		defer cancel()
		item.PhotoID = photo
		var err error
		saved, err = p.store.AddItem(ctx, serviceID, version, item, time.Now().UTC())
		return err
	})
	switch {
	case errors.Is(err, ErrStale):
		current, slidesErr := withSlides(saved)
		if slidesErr != nil {
			return Service{}, "", slidesErr
		}
		return current, "", ErrStale
	case err != nil:
		return Service{}, "", fmt.Errorf("worship: adding a photo: %w", err)
	}
	saved, err = withSlides(saved)
	return saved, item.ID, err
}

// RemovePhoto takes a photo item out of the current service. The file stays
// until SweepPhotos.
func (p *Planner) RemovePhoto(ctx context.Context, item string) (Service, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	s, err := p.store.RemovePhotoItem(ctx, item, time.Now().UTC())
	if err != nil {
		return Service{}, fmt.Errorf("worship: removing a photo: %w", err)
	}
	return withSlides(s)
}

// SweepPhotos removes the files that no item of any service refers to. Call it
// after items are removed, and at start-up.
func (p *Planner) SweepPhotos(ctx context.Context) error {
	if p.photos == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	if err := p.photos.Sweep(ctx, p.store.PhotoIDs); err != nil {
		return fmt.Errorf("worship: removing unused photos: %w", err)
	}
	return nil
}
