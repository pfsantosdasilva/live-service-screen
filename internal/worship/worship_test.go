package worship

import (
	"errors"
	"strings"
	"testing"

	"github.com/pfsantosdasilva/live-service-screen/internal/library"
)

func TestAnnouncementIsTidied(t *testing.T) {
	got, err := changeOf(Entry{Announcement: &Announcement{
		Title: "  Ensaio  ", Text: "\r\nSábado\r\nàs 19h\r\n\r\nFinal\r\n10\r\n",
	}}, 1)
	if err != nil || got.Kind != KindAnnouncement || got.Title != "Ensaio" || got.Text != "Sábado\nàs 19h\n\nFinal\n10" {
		t.Fatalf("changeOf = %+v, %v", got, err)
	}
	// No line is taken for the name of a stanza, and no slide has a label.
	slides, err := AnnouncementSlides(got.Text)
	if err != nil || len(slides) != 2 || slides[1].Text != "Final\n10" || slides[0].Label+slides[1].Label != "" {
		t.Fatalf("slides = %+v, %v", slides, err)
	}
}

func TestAnnouncementLimits(t *testing.T) {
	line := strings.Repeat("a", 199)
	longest := strings.TrimSuffix(strings.Repeat(line+"\n", MaxAnnouncementLen/200), "\n") // 1999 bytes
	twenty := strings.TrimSuffix(strings.Repeat("a\n\n", MaxAnnouncementSlides), "\n\n")
	for _, text := range []string{longest, longest + "a", twenty} {
		if _, err := AnnouncementSlides(text); err != nil {
			t.Errorf("%d bytes refused: %v", len(text), err)
		}
	}
	for name, c := range map[string]struct {
		title, text, reason string
	}{
		"no title":        {" ", "a", "title is empty"},
		"two lines":       {"a\nb", "a", "title has characters"},
		"long title":      {strings.Repeat("a", library.MaxTitleLen+1), "a", "title is longer"},
		"no text":         {"a", " \n\n ", "text is empty"},
		"control":         {"a", "a\x00b", "control characters"},
		"not UTF-8":       {"a", "a\xff", "not valid UTF-8"},
		"long text":       {"a", longest + "aa", "text is longer than 2000 bytes"},
		"too many slides": {"a", twenty + "\n\na", "more than 20 slides"},
		"long line":       {"a", line + "aa", "line longer"},
	} {
		_, err := changeOf(Entry{Announcement: &Announcement{Title: c.title, Text: c.text}}, 3)
		var input *library.InputError
		if !errors.As(err, &input) || input.Field != "announcement" ||
			!strings.Contains(input.Reason, c.reason) || !strings.HasSuffix(input.Reason, "at position 3") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestEntryNamesOneThing(t *testing.T) {
	a := &Announcement{Title: "a", Text: "b"}
	for _, e := range []Entry{
		{}, {SongID: "x", Announcement: a}, {Reference: "João 3:16", Announcement: a},
		{SongID: "x", Reference: "João 3:16"},
	} {
		if _, err := changeOf(e, 1); !errors.Is(err, library.ErrInvalid) {
			t.Errorf("changeOf(%+v) = %v", e, err)
		}
	}
}
