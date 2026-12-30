package bible

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

// Declared first, so that these calls meet the text not yet loaded.
func TestConcurrentFirstLoad(t *testing.T) {
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if _, err := Text("JHN", 3, 16); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestWholeText(t *testing.T) {
	books := Books()
	if len(books) != 66 {
		t.Fatalf("%d books, want 66", len(books))
	}
	// Source defects would show as markers, notes or bad spacing.
	// Plain substrings, as a regular expression is slow here under -race.
	bad := []string{`\`, "  ", " ,", " .", " ;", " :", " !", " ?", " ”", " ’", " )", "“ ", "‘ ", "( ", "Comparar com", "N4"}
	chapters, verses := 0, 0
	var empty []string
	for _, b := range books {
		chapters += b.Chapters
		for c := 1; c <= b.Chapters; c++ {
			n, err := VerseCount(b.Code, c)
			if err != nil || n == 0 {
				t.Fatalf("%s %d: %d verses, %v", b.Code, c, n, err)
			}
			verses += n
			for v := 1; v <= n; v++ {
				text, err := Text(b.Code, c, v)
				switch {
				case errors.Is(err, ErrNoText):
					empty = append(empty, b.Code)
				case err != nil:
					t.Fatal(err)
				case text == "" || text != strings.TrimSpace(text) || !utf8.ValidString(text) ||
					slices.ContainsFunc(bad, func(s string) bool { return strings.Contains(text, s) }):
					t.Errorf("%s %d:%d: bad text %q", b.Code, c, v, text)
				}
			}
		}
	}
	if chapters != 1189 || verses != 31102 {
		t.Errorf("%d chapters and %d verses, want 1189 and 31102", chapters, verses)
	}
	if strings.Join(empty, " ") != "MRK ACT" {
		t.Errorf("verses without text in %v, want Mark 5:19 and Acts 28:29", empty)
	}
}

func TestKnownVerses(t *testing.T) {
	tests := []struct {
		code           string
		chapter, verse int
		want           string
	}{
		{"JHN", 3, 16, "Porque Deus amou o mundo de tal maneira, que deu o seu Filho unigênito, para que todo aquele que nele crê não pereça, mas tenha a vida eterna."},
		{"GEN", 1, 1, "No princípio criou Deus os céus e a terra."},
		{"REV", 22, 21, "A graça do nosso Senhor Jesus Cristo seja com todos vós. Amém!"},
	}
	for _, tt := range tests {
		if got, err := Text(tt.code, tt.chapter, tt.verse); err != nil || got != tt.want {
			t.Errorf("%s %d:%d = %q, %v; want %q", tt.code, tt.chapter, tt.verse, got, err, tt.want)
		}
	}
}

func TestBooks(t *testing.T) {
	books := Books()
	for i, want := range map[int]Book{
		0: {"GEN", "Gênesis", 50}, 18: {"PSA", "Salmos", 150}, 21: {"SNG", "Cantares", 8},
		42: {"JHN", "João", 21}, 45: {"1CO", "1 Coríntios", 16}, 65: {"REV", "Apocalipse", 22}, //nolint:misspell // Portuguese
	} {
		if books[i] != want {
			t.Errorf("book %d = %+v, want %+v", i, books[i], want)
		}
		if got, err := Find(want.Code); err != nil || got != want {
			t.Errorf("Find(%s) = %+v, %v", want.Code, got, err)
		}
	}
	books[0].Name = "changed"
	if Books()[0].Name != "Gênesis" {
		t.Error("Books shares its memory with the caller")
	}
}

func TestRange(t *testing.T) {
	got, err := Range("JHN", 3, 16, 18)
	if err != nil || len(got) != 3 || got[0].Number != 16 || got[2].Number != 18 {
		t.Fatalf("Range = %+v, %v", got, err)
	}
	got, err = Range("ACT", 28, 28, 30)
	if err != nil || len(got) != 2 || got[0].Number != 28 || got[1].Number != 30 {
		t.Errorf("range over the verse without text = %+v, %v", got, err)
	}
}

func TestNotFound(t *testing.T) {
	tests := []struct {
		name                 string
		code                 string
		chapter, first, last int
		want                 error
	}{
		{"book", "XXX", 1, 1, 1, ErrBook},
		{"chapter zero", "JHN", 0, 1, 1, ErrChapter},
		{"chapter too high", "JHN", 22, 1, 1, ErrChapter},
		{"verse zero", "JHN", 3, 0, 1, ErrVerse},
		{"verse too high", "JHN", 3, 37, 37, ErrVerse},
		{"range past the end", "JHN", 3, 30, 99, ErrVerse},
		{"range backwards", "JHN", 3, 5, 4, ErrVerse},
		{"no text", "ACT", 28, 29, 29, ErrNoText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Range(tt.code, tt.chapter, tt.first, tt.last); !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
	if _, err := Find("XXX"); !errors.Is(err, ErrBook) {
		t.Errorf("Find: %v", err)
	}
	if _, err := VerseCount("JHN", 99); !errors.Is(err, ErrChapter) {
		t.Errorf("VerseCount: %v", err)
	}
}
