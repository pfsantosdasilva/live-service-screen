package bible

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestParse(t *testing.T) {
	tests := []struct{ in, want string }{
		{"João 3:16", "João 3:16"},
		{"joao 3.16", "João 3:16"},
		{"  JOÃO   3 : 16 ", "João 3:16"},
		{"Jo 3:16", "João 3:16"},
		{"jo. 3:16", "João 3:16"},
		{"Jó 3:16", "Jó 3:16"},
		{"jo\u0301 3:16", "Jó 3:16"},
		{"job 3", "Jó 3"},
		{"1 Jó 1:9", "1 João 1:9"},
		{"Jn 2", "Jonas 2"},
		{"Jl 2:28", "Joel 2:28"},
		{"Jd 3", "Judas 3"},
		{"Jz 7", "Juízes 7"},
		{"Fp 4:13", "Filipenses 4:13"},
		{"Fm 6", "Filemom 6"},
		{"Ez 37", "Ezequiel 37"},
		{"Ed 3", "Esdras 3"},
		{"Ec 3", "Eclesiastes 3"},
		{"Ef 2:8-9", "Efésios 2:8-9"},
		{"Mt 5", "Mateus 5"},
		{"Mc 1:1", "Marcos 1:1"},
		{"Lc 2", "Lucas 2"},
		{"At 2", "Atos 2"},
		{"Rm 8:1", "Romanos 8:1"},
		{"Hb 11", "Hebreus 11"},
		{"Tg 1", "Tiago 1"},
		{"Ap 21:4", "Apocalipse 21:4"}, //nolint:misspell // Portuguese
		{"1 Co 13:4-7", "1 Coríntios 13:4-7"},
		{"1Co13:4–7", "1 Coríntios 13:4-7"},
		{"1Coríntios 13", "1 Coríntios 13"},
		{"I Coríntios 13:1", "1 Coríntios 13:1"},
		{"ii co 5.17", "2 Coríntios 5:17"},
		{"III João 4", "3 João 4"},
		{"1ª Pedro 2:9", "1 Pedro 2:9"},
		{"Isaías 53", "Isaías 53"},
		{"Sl 23", "Salmo 23"},
		{"Salmo 23:1-3", "Salmo 23:1-3"},
		{"salmos 23 : 1 - 6", "Salmo 23"},
		{"Cântico dos Cânticos 2:4", "Cantares 2:4"},
		{"Judas 3", "Judas 3"},
		{"Judas 1", "Judas 1"},
		{"Judas 1:3", "Judas 3"},
		{"Filemom 1:4", "Filemom 4"},
		{"Obadias 3-4", "Obadias 3-4"},
		{"At 28:28-30", "Atos 28:28-30"},
	}
	for _, tt := range tests {
		r, err := Parse(tt.in)
		if err != nil || r.String() != tt.want {
			t.Errorf("Parse(%q) = %q, %v; want %q", tt.in, r, err, tt.want)
		}
	}
}

func TestParseRefused(t *testing.T) {
	tests := []struct {
		in   string
		want error
	}{
		{"", ErrReference},
		{"João", ErrReference},
		{"3:16", ErrReference},
		{"João três", ErrReference},
		{"João 3:16 e 17", ErrReference},
		{"João 3,16", ErrReference},
		{"João 3:16" + strings.Repeat(" ", MaxReferenceLen), ErrReference},
		{"Joaquim 3:16", ErrBook},
		{"4 João 1", ErrBook},
		{"Coríntios 13", ErrBook},
		{"João 22", ErrChapter},
		{"João 0:1", ErrChapter},
		{"Judas 2:1", ErrChapter},
		{"João 3:37", ErrVerse},
		{"João 3:0", ErrVerse},
		{"João 3:30-99", ErrVerse},
		{"Judas 26", ErrVerse},
		{"João 3:5-4", ErrBackwards},
		{"João 3:16-4:2", ErrChapters},
		{"João 3-4", ErrChapters},
		{"Atos 28:29", ErrNoText},
	}
	for _, tt := range tests {
		_, err := Parse(tt.in)
		if !errors.Is(err, tt.want) || Reason(err) == "" {
			t.Errorf("Parse(%q) = %v, want %v", tt.in, err, tt.want)
		}
	}
	if Reason(errors.New("other")) != "" || (Reference{Code: "XXX"}).String() != "" {
		t.Error("an unknown error or book has a name")
	}
}

// The full names and every canonical form, over all the chapters.
func TestCanonicalFormsRoundTrip(t *testing.T) {
	for _, b := range Books() {
		for c := 1; c <= b.Chapters; c++ {
			n, err := VerseCount(b.Code, c)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []Reference{{b.Code, c, 1, n}, {b.Code, c, 1, 1}, {b.Code, c, n, n}, {b.Code, c, 2, n}} {
				got, err := Parse(r.String())
				// Acts 28:29 has no text of its own.
				if (err != nil || got != r) && !errors.Is(err, ErrNoText) {
					t.Fatalf("Parse(%q) = %+v, %v; want %+v", r, got, err, r)
				}
			}
		}
		if got, err := Parse(b.Name + " 1:1"); err != nil || got.Code != b.Code {
			t.Errorf("Parse(%q) = %+v, %v", b.Name, got, err)
		}
	}
}

func TestSlides(t *testing.T) {
	_, got, err := Passage("jo 3:16-17")
	if err != nil || len(got) != 2 || got[0].Label != "João 3:16 · Bíblia Livre" || got[1].Label != "João 3:17 · Bíblia Livre" ||
		!strings.HasPrefix(got[0].Text, "Porque Deus amou") {
		t.Fatalf("slides = %+v, %v", got, err)
	}
	// The longest verse.
	_, got, err = Passage("Ester 8:9")
	if err != nil || len(got) < 2 || got[0].Label != fmt.Sprintf("Ester 8:9 (1/%d) · Bíblia Livre", len(got)) {
		t.Fatalf("slides = %+v, %v", got, err)
	}
	whole, _ := Text("EST", 8, 9)
	var texts []string
	for _, s := range got {
		texts = append(texts, s.Text)
	}
	if strings.Join(texts, " ") != whole {
		t.Errorf("parts = %q, want the words of %q", texts, whole)
	}
	if _, got, err = Passage("At 28:28-30"); err != nil || got[len(got)-1].Label[:10] != "Atos 28:30" {
		t.Errorf("a verse without text = %+v, %v", got, err)
	}
	if _, _, err := Passage("Sl 119"); !errors.Is(err, ErrTooLong) {
		t.Errorf("Psalm 119 = %v", err)
	}
	if _, _, err := Passage("x"); !errors.Is(err, ErrReference) {
		t.Errorf("Passage(x) = %v", err)
	}
}

func TestSplit(t *testing.T) {
	a, b := strings.Repeat("a ", 70), strings.Repeat("b ", 70)
	for _, mark := range []string{".", ",", ""} {
		text := strings.TrimSpace(a) + mark + " " + strings.TrimSpace(b)
		if got := split(text); len(got) != 2 || got[0] != strings.TrimSpace(a)+mark {
			t.Errorf("split at %q = %q", mark, got)
		}
	}
	solid := strings.Repeat("a", 300)
	if got := split(solid); len(got) != 1 {
		t.Errorf("a word was cut: %q", got)
	}
}

// Over the whole Bible every part fits, and no word is lost or cut.
func TestEveryVerseSplits(t *testing.T) {
	for _, b := range Books() {
		for c := 1; c <= b.Chapters; c++ {
			verses, err := chapter(b.Code, c)
			if err != nil {
				t.Fatal(err)
			}
			for i, text := range verses {
				parts := split(text)
				for _, p := range parts {
					// A part stays within the text of a live.State, in bytes.
					if utf8.RuneCountInString(p) > maxSlideRunes || len(p) > 1000 || (p == "") != (text == "") {
						t.Fatalf("%s %d:%d: part %q", b.Code, c, i+1, p)
					}
				}
				if strings.Join(parts, " ") != text {
					t.Fatalf("%s %d:%d: parts %q", b.Code, c, i+1, parts)
				}
			}
		}
	}
}
