// Package bible holds the text of the Bíblia Livre, embedded in the binary.
// The data file is made by the converter in ./gen.
package bible

import (
	"bytes"
	"compress/gzip"
	_ "embed" // for the data file
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
)

// Credit goes wherever the text is shown, as its licence (CC BY 3.0 BR) asks.
const Credit = "Bíblia Livre, copyright © 2018 Diego Santos, Mario Sérgio, e Marco Teles, " +
	"http://sites.google.com/site/biblialivre/ (CC BY 3.0 BR)"

var (
	// ErrBook means there is no book with that code.
	ErrBook = errors.New("bible: no such book")
	// ErrChapter means the book has no chapter with that number.
	ErrChapter = errors.New("bible: no such chapter")
	// ErrVerse means the chapter has no such verse or range.
	ErrVerse = errors.New("bible: no such verse")
	// ErrNoText means the verse is numbered but this edition has no text for it.
	ErrNoText = errors.New("bible: verse without text in this edition")
)

// Book describes one of the 66 books.
type Book struct {
	Code     string // USFM code, such as "JHN"
	Name     string // Portuguese name, such as "João"
	Chapters int
}

// Verse is one verse of a chapter.
type Verse struct {
	Number int
	Text   string
}

//go:embed bible.txt.gz
var data []byte

type book struct {
	Book
	chapters [][]string
}

type library struct {
	books  []book
	byCode map[string]*book
}

// load unpacks the text on first use. A failure is a broken build, which the
// tests show before any deploy.
var load = sync.OnceValue(func() library {
	lib, err := parse(data)
	if err != nil {
		panic(fmt.Errorf("bible: reading the embedded text: %w", err))
	}
	return lib
})

// parse keeps the whole text in one string, and each verse is a part of it, to
// spend little memory.
func parse(packed []byte) (library, error) {
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return library{}, err
	}
	var all strings.Builder
	// A gzip file ends with its unpacked size: allocate once.
	all.Grow(int(binary.LittleEndian.Uint32(packed[len(packed)-4:])))
	if _, err := io.Copy(&all, zr); err != nil { //nolint:gosec // our own embedded file
		return library{}, err
	}
	text := all.String()

	// One array for every verse; the chapters are slices of it.
	verses := make([]string, 0, strings.Count(text, "\n"))
	var lib library
	start := 0
	closeChapter := func() {
		if n := len(lib.books); n > 0 && lib.books[n-1].Chapters > 0 {
			c := lib.books[n-1].chapters
			c[len(c)-1] = verses[start:len(verses):len(verses)]
		}
		start = len(verses)
	}
	for line := range strings.Lines(text) {
		line = strings.TrimSuffix(line, "\n")
		switch {
		case strings.HasPrefix(line, "#"):
			closeChapter()
			code, name, _ := strings.Cut(line[1:], " ")
			lib.books = append(lib.books, book{Book: Book{Code: code, Name: name}})
		case len(lib.books) == 0:
			return library{}, errors.New("text before the first book")
		case line == "@":
			closeChapter()
			b := &lib.books[len(lib.books)-1]
			b.Chapters++
			b.chapters = append(b.chapters, nil)
		default:
			verses = append(verses, line)
		}
	}
	closeChapter()
	lib.byCode = make(map[string]*book, len(lib.books))
	for i := range lib.books {
		lib.byCode[lib.books[i].Code] = &lib.books[i]
	}
	return lib, nil
}

// Books returns the books in canonical order.
func Books() []Book {
	books := load().books
	out := make([]Book, len(books))
	for i, b := range books {
		out[i] = b.Book
	}
	return out
}

// Find returns the book with a USFM code.
func Find(code string) (Book, error) {
	b, ok := load().byCode[code]
	if !ok {
		return Book{}, fmt.Errorf("%w: %q", ErrBook, code)
	}
	return b.Book, nil
}

// chapter returns the stored verses, which callers must not change.
func chapter(code string, number int) ([]string, error) {
	b, ok := load().byCode[code]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrBook, code)
	}
	if number < 1 || number > len(b.chapters) {
		return nil, fmt.Errorf("%w: %s %d", ErrChapter, code, number)
	}
	return b.chapters[number-1], nil
}

// VerseCount returns the number of the last verse of a chapter.
func VerseCount(code string, number int) (int, error) {
	verses, err := chapter(code, number)
	return len(verses), err
}

// Text returns one verse.
func Text(code string, number, verse int) (string, error) {
	got, err := Range(code, number, verse, verse)
	if err != nil {
		return "", err
	}
	return got[0].Text, nil
}

// Range returns the verses from first to last of one chapter. A verse without
// text is left out; if none has text the error is ErrNoText.
func Range(code string, number, first, last int) ([]Verse, error) {
	verses, err := chapter(code, number)
	if err != nil {
		return nil, err
	}
	if first < 1 || last < first || last > len(verses) {
		return nil, fmt.Errorf("%w: %s %d:%d-%d", ErrVerse, code, number, first, last)
	}
	out := make([]Verse, 0, last-first+1)
	for i, text := range verses[first-1 : last] {
		out = append(out, Verse{Number: first + i, Text: text})
	}
	out = slices.DeleteFunc(out, func(v Verse) bool { return v.Text == "" })
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: %s %d:%d-%d", ErrNoText, code, number, first, last)
	}
	return out, nil
}
