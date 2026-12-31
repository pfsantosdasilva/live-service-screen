package library

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestFold(t *testing.T) {
	for in, want := range map[string]string{
		"  Graça, e PAZ!\n":  "graca e paz",
		"ÁÉÍÓÚ âêô ãõ à ü ç": "aeiou aeo ao a u c",
		"Gra\u0063\u0327a":   "graca",
		"d'água 100%_x":      "d agua 100 x",
		"%_":                 "",
	} {
		if got := fold(in); got != want {
			t.Errorf("fold(%q) = %q, want %q", in, got, want)
		}
	}
}

// Invalid input never reaches the store, which is nil here.
func TestInvalidInput(t *testing.T) {
	ctx := context.Background()
	s := New(nil)
	long := strings.Repeat("x", MaxTitleLen+1)
	for name, tt := range map[string]struct {
		f     Fields
		field string
	}{
		"no title":        {Fields{Title: " ", Lyrics: "a"}, "title"},
		"long title":      {Fields{Title: long, Lyrics: "a"}, "title"},
		"two-line title":  {Fields{Title: "a\nb", Lyrics: "a"}, "title"},
		"long author":     {Fields{Title: "a", Author: long, Lyrics: "a"}, "author"},
		"long translator": {Fields{Title: "a", Translator: long, Lyrics: "a"}, "translator"},
		"two-line source": {Fields{Title: "a", Source: "a\nb", Lyrics: "a"}, "source"},
		"confirmed with no author": {
			Fields{Title: "a", Author: " ", Source: "s", Lyrics: "a", PublicDomain: true}, "author",
		},
		"confirmed with no source": {
			Fields{Title: "a", Author: "b", Source: " ", Lyrics: "a", PublicDomain: true}, "source",
		},
		"no lyrics":    {Fields{Title: "a", Lyrics: " \n\n"}, "lyrics"},
		"only markers": {Fields{Title: "a", Lyrics: "Refrão"}, "lyrics"},
	} {
		_, _, createErr := s.Create(ctx, tt.f)
		_, _, updateErr := s.Update(ctx, "id", 1, tt.f)
		for _, err := range []error{createErr, updateErr} {
			var input *InputError
			if !errors.As(err, &input) || input.Field != tt.field || !errors.Is(err, ErrInvalid) {
				t.Errorf("%s: error = %v", name, err)
			}
		}
	}
	if _, _, err := s.Search(ctx, long, 10, 0); !errors.Is(err, ErrInvalid) {
		t.Errorf("long query: error = %v", err)
	}
	if songs, more, err := s.Search(ctx, "%_", 10, 0); err != nil || more || len(songs) != 0 {
		t.Errorf("punctuation query = %v, %v, %v", songs, more, err)
	}
}

// What is confirmed is tidied, and a translator is not needed.
func TestConfirmedFields(t *testing.T) {
	song, _, err := check(Fields{Title: " a ", Author: " b ", Source: " c ", Lyrics: "d", PublicDomain: true})
	want := Fields{Title: "a", Author: "b", Source: "c", Lyrics: "d", PublicDomain: true}
	if err != nil || song.Fields != want {
		t.Fatalf("check = %+v, %v", song.Fields, err)
	}
}
