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
	for name, tt := range map[string]struct{ title, author, lyrics, field string }{
		"no title":       {" ", "", "a", "title"},
		"long title":     {long, "", "a", "title"},
		"two-line title": {"a\nb", "", "a", "title"},
		"long author":    {"a", long, "a", "author"},
		"no lyrics":      {"a", "", " \n\n", "lyrics"},
		"only markers":   {"a", "", "Refrão", "lyrics"},
	} {
		_, _, createErr := s.Create(ctx, tt.title, tt.author, tt.lyrics)
		_, _, updateErr := s.Update(ctx, "id", 1, tt.title, tt.author, tt.lyrics)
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
