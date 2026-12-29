package library

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/pfsantosdasilva/live-service-screen/internal/control"
)

func slide(label string, lines ...string) control.Slide {
	return control.Slide{Text: strings.Join(lines, "\n"), Label: label}
}

func numberedLines(n int) string {
	return strings.Join(strings.Split("abcdefghijklm", "")[:n], "\n")
}

func TestSlides(t *testing.T) {
	tests := map[string]struct {
		lyrics string
		want   []control.Slide
	}{
		"empty":           {"", []control.Slide{}},
		"only whitespace": {" \n\t\r\n\u00a0\n", []control.Slide{}},
		"markers only":    {"Refrão\nVerso 2\nCoro", []control.Slide{}},
		"line endings, tabs, spaces and BOM": {
			"\ufeff  um\tdois \r\ntres\u00a0\r\r\r\n\n\nquatro",
			[]control.Slide{slide("", "um dois", "tres"), slide("", "quatro")},
		},
		"markers": {
			"Verso 1\na\n\n[REFRAO]\nb\n\n(Estrofe 2):\nc\n\nPré-Refrão:\nd\n\nponte\ne\n\nFinal\nf\n\nIntro\ng\n\n" +
				"Introdução\nh\n\n[coro:]\ni\n\n3.\nj\n\n4)\nk\n\n05\nl",
			[]control.Slide{
				slide("Verso 1", "a"), slide("Refrão", "b"), slide("Verso 2", "c"), slide("Pré-refrão", "d"),
				slide("Ponte", "e"), slide("Final", "f"), slide("Introdução", "g"), slide("Introdução", "h"),
				slide("Refrão", "i"), slide("Verso 3", "j"), slide("Verso 4", "k"), slide("Verso 5", "l"),
			},
		},
		"decomposed accent": {"Refra\u0303o\na", []control.Slide{slide("Refrão", "a")}},
		"not markers": {
			"Final feliz eu terei\nVerso novo\n100\n[outra coisa]",
			[]control.Slide{slide("", "Final feliz eu terei", "Verso novo", "100", "[outra coisa]")},
		},
		"blank after a marker, then unmarked": {
			"Verso\n\n\na\n\nb",
			[]control.Slide{slide("Verso", "a"), slide("", "b")},
		},
		"marker inside a stanza": {"a\nRefrão\nb", []control.Slide{slide("", "a"), slide("Refrão", "b")}},
		"repeated chorus": {
			"Refrão\nx\ny\n\n1\na\n\nRefrão\n\n2\nb\n\nCoro\nRefrão",
			[]control.Slide{
				slide("Refrão", "x", "y"), slide("Verso 1", "a"), slide("Refrão", "x", "y"), slide("Verso 2", "b"),
				slide("Refrão", "x", "y"), slide("Refrão", "x", "y"),
			},
		},
		"repeated chorus, then an unmarked verse": {
			"Refrão\n\nx\n\na\n\nRefrão\n\nb",
			[]control.Slide{slide("Refrão", "x"), slide("", "a"), slide("Refrão", "x"), slide("", "b")},
		},
		"the last chorus is repeated": {
			"Refrão\nx\n\nRefrão\ny\n\nPonte\nz\n\nRefrão",
			[]control.Slide{slide("Refrão", "x"), slide("Refrão", "y"), slide("Ponte", "z"), slide("Refrão", "y")},
		},
		"chorus with no earlier one": {"Refrão\nVerso\na\n\nPonte", []control.Slide{slide("Verso", "a")}},
		"five lines":                 {"Refrão\n" + numberedLines(5), []control.Slide{slide("Refrão", "a", "b", "c"), slide("Refrão", "d", "e")}},
		"six lines":                  {numberedLines(6), []control.Slide{slide("", "a", "b", "c"), slide("", "d", "e", "f")}},
		"nine lines": {
			numberedLines(9),
			[]control.Slide{slide("", "a", "b", "c"), slide("", "d", "e", "f"), slide("", "g", "h", "i")},
		},
		"four lines": {numberedLines(4), []control.Slide{slide("", "a", "b", "c", "d")}},
	}
	for name, tt := range tests {
		got, err := Slides(tt.lyrics)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %q, %v; want %q", name, got, err, tt.want)
		}
	}
}

func TestSlidesRefused(t *testing.T) {
	long := strings.Repeat("x", maxLineLen)
	if _, err := Slides(long + "\n" + long + "\n" + long + "\n" + long); err != nil {
		t.Fatalf("lines of the longest length: %v", err)
	}
	for name, lyrics := range map[string]string{
		"control character": "a\x00b",
		"form feed":         "a\fb",
		"invalid UTF-8":     "a\xffb",
		"long line":         long + "x",
		"too many slides":   "Refrão\na\n" + strings.Repeat("Refrão\n", maxSlides),
	} {
		if _, err := Slides(lyrics); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
	if _, err := Slides(strings.Repeat("a\n", MaxLyricsLen)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too large: error = %v", err)
	}
}

func FuzzSlides(f *testing.F) {
	f.Add("Verso 1\na\nb\nc\nd\ne\n\n[Refrão]\nx\n\n2)\n\nRefrão")
	f.Add("\ufeff\r\n\t:\n()\n[\n]:")
	f.Add("Refrão\n" + strings.Repeat("é", maxLineLen/2) + "\nRefrão\nRefrão")
	f.Fuzz(func(t *testing.T, lyrics string) {
		slides, err := Slides(lyrics)
		if err != nil {
			if !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("unexpected error: %v", err)
			}
			return
		}
		if len(slides) > maxSlides {
			t.Fatalf("%d slides", len(slides))
		}
		for _, s := range slides {
			// The limits of live.State.
			if s.Text == "" || len(s.Text) > 1000 || len(s.Label) > 100 || !utf8.ValidString(s.Text) ||
				strings.Count(s.Text, "\n") >= linesPerSlide || strings.ContainsAny(s.Text, "\x00\r\t") {
				t.Fatalf("bad slide %q", s)
			}
		}
	})
}
