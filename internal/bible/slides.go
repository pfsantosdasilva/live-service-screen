package bible

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/pfsantosdasilva/live-service-screen/internal/control"
)

const (
	// MaxSlides bounds one passage. It holds every whole chapter but the very
	// longest, such as Psalm 119.
	MaxSlides = 100
	// A longer verse is too small to read on the projector.
	maxSlideRunes = 220
	// The licence asks for the credit where the text is shown, and a label is on
	// every screen. Credit has the full words.
	editionMark = " · Bíblia Livre"
)

// ErrTooLong means the passage makes more than MaxSlides slides.
var ErrTooLong = errors.New("bible: passage too long")

// Slides divides the passage, one verse or part of a verse on each.
func (r Reference) Slides() ([]control.Slide, error) {
	b, err := Find(r.Code)
	if err != nil {
		return nil, err
	}
	verses, err := Range(r.Code, r.Chapter, r.First, r.Last)
	if err != nil {
		return nil, err
	}
	slides := make([]control.Slide, 0, len(verses))
	for _, v := range verses {
		parts := split(v.Text)
		for i, text := range parts {
			label := verseName(b, r.Chapter, v.Number)
			if len(parts) > 1 {
				label += fmt.Sprintf(" (%d/%d)", i+1, len(parts))
			}
			slides = append(slides, control.Slide{Text: text, Label: label + editionMark})
		}
		if len(slides) > MaxSlides {
			return nil, ErrTooLong
		}
	}
	return slides, nil
}

// split halves a long text until each part fits.
func split(text string) []string {
	if utf8.RuneCountInString(text) <= maxSlideRunes {
		return []string{text}
	}
	at := cut(text)
	if at < 0 {
		return []string{text}
	}
	return append(split(text[:at]), split(text[at+1:])...)
}

// cut is the space to divide at, the nearest to the middle of the best kind:
// after a sentence, after a comma, or any. A punctuation mark far from the
// middle would leave a very short slide, so it does not count. It is -1 if
// there is no space.
func cut(text string) int {
	middle := len(text) / 2
	best := [3]int{-1, -1, -1}
	better := func(kind, at int) {
		if best[kind] < 0 || abs(at-middle) < abs(best[kind]-middle) {
			best[kind] = at
		}
	}
	for i := 1; i < len(text); i++ {
		if text[i] != ' ' {
			continue
		}
		better(2, i)
		if abs(i-middle) > len(text)/4 {
			continue
		}
		before := strings.TrimRight(text[:i], `"'”’)`)
		switch {
		case before == "":
		case strings.ContainsRune(".!?;:", rune(before[len(before)-1])):
			better(0, i)
		case before[len(before)-1] == ',':
			better(1, i)
		}
	}
	for _, at := range best {
		if at >= 0 {
			return at
		}
	}
	return -1
}

func abs(n int) int { return max(n, -n) }

// Passage parses a reference and divides it, or says why it cannot be shown.
func Passage(s string) (Reference, []control.Slide, error) {
	r, err := Parse(s)
	if err != nil {
		return Reference{}, nil, err
	}
	slides, err := r.Slides()
	if err != nil {
		return Reference{}, nil, err
	}
	return r, slides, nil
}

// Reason says why Parse or Slides refused a reference, to follow the name of
// the field. It is empty for any other error.
func Reason(err error) string {
	for _, known := range []struct {
		err    error
		reason string
	}{
		{ErrReference, "is not a passage such as João 3:16"},
		{ErrBook, "names an unknown book"},
		{ErrChapter, "names a chapter the book does not have"},
		{ErrVerse, "names a verse the chapter does not have"},
		{ErrBackwards, "has a range that goes backwards"},
		{ErrChapters, "must stay inside one chapter"},
		{ErrNoText, "has no text in this edition"},
		{ErrTooLong, fmt.Sprintf("makes more than %d slides: choose a range of verses", MaxSlides)},
	} {
		if errors.Is(err, known.err) {
			return known.reason
		}
	}
	return ""
}
