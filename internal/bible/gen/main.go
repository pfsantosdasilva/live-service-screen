// Command gen builds internal/bible/bible.txt.gz from the USFM files of the
// Bíblia Livre. It is run by hand from the repository root when the text changes:
//
//	go run ./internal/bible/gen <directory with the .usfm files>
package main

import (
	"bytes"
	"compress/gzip"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The 66 books in the order the data file keeps them.
var canon = strings.Fields(`GEN EXO LEV NUM DEU JOS JDG RUT 1SA 2SA 1KI 2KI 1CH 2CH EZR NEH EST JOB PSA PRO
	ECC SNG ISA JER LAM EZK DAN HOS JOL AMO OBA JON MIC NAM HAB ZEP HAG ZEC MAL
	MAT MRK LUK JHN ACT ROM 1CO 2CO GAL EPH PHP COL 1TH 2TH 1TI 2TI TIT PHM HEB JAS 1PE 2PE 1JN 2JN 3JN JUD REV`)

// Verses without text in the source. They stay empty, so that the numbering is
// the usual one, and nothing is made up. MRK 5:19 has no \v of its own: its
// words are at the end of 5:18.
var knownEmpty = map[string]bool{"MRK 5:19": true, "ACT 28:29": true}

// A cross reference that the source left in the text without its marker.
var strayText = map[string]string{"MAT 5:44": " Comparar com Lucas 6:27,28"}

func main() {
	log.SetFlags(0)
	out := flag.String("o", "internal/bible/bible.txt.gz", "file to write")
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: go run ./internal/bible/gen <directory with the .usfm files>")
	}
	if err := run(flag.Arg(0), *out); err != nil {
		log.Fatal(err)
	}
}

func run(dir, out string) error {
	paths, err := filepath.Glob(filepath.Join(dir, "*.usfm"))
	if err != nil {
		return err
	}
	books := make([]book, 0, len(paths))
	for _, p := range paths {
		src, err := os.ReadFile(p) //nolint:gosec // the person running the tool chooses the directory
		if err != nil {
			return err
		}
		b, err := parseBook(string(src), knownEmpty, strayText)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(p), err)
		}
		books = append(books, b)
	}
	data, err := encode(books)
	if err != nil {
		return err
	}
	return os.WriteFile(out, data, 0o644) //nolint:gosec // a file of the repository, readable by all
}

// encode writes the books in canonical order: a "#CODE Name" line for each
// book, an "@" line for each chapter and then one line for each verse. The gzip
// header has no name or time, so the same input gives the same bytes.
func encode(books []book) ([]byte, error) {
	if len(books) != len(canon) {
		return nil, fmt.Errorf("got %d books, want %d", len(books), len(canon))
	}
	var text strings.Builder
	for _, code := range canon {
		i := slices.IndexFunc(books, func(b book) bool { return b.code == code })
		if i < 0 {
			return nil, fmt.Errorf("book %s is missing", code)
		}
		fmt.Fprintf(&text, "#%s %s\n", code, books[i].name)
		for _, verses := range books[i].chapters {
			text.WriteString("@\n")
			for _, v := range verses {
				text.WriteString(v + "\n")
			}
		}
	}
	var out bytes.Buffer
	zw, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	_, werr := zw.Write([]byte(text.String()))
	if err := errors.Join(werr, zw.Close()); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

type book struct {
	code, name string
	chapters   [][]string
}

// parseBook reads one USFM file of this edition, which has one marker per line.
// Anything it does not know is an error, so that no text is lost in silence.
func parseBook(src string, empty map[string]bool, stray map[string]string) (book, error) {
	var b book
	for i, line := range strings.Split(strings.TrimPrefix(src, "\ufeff"), "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		if err := b.add(line, empty, stray); err != nil {
			return book{}, fmt.Errorf("line %d: %w", i+1, err)
		}
	}
	if b.code == "" || b.name == "" || len(b.chapters) == 0 {
		return book{}, errors.New(`missing \id, \h or \c`)
	}
	for i, verses := range b.chapters {
		if len(verses) == 0 {
			return book{}, fmt.Errorf("chapter %d has no verses", i+1)
		}
	}
	return b, nil
}

func (b *book) add(line string, empty map[string]bool, stray map[string]string) error {
	marker, rest, _ := strings.Cut(line, " ")
	rest = strings.TrimSpace(rest)
	switch marker {
	case `\id`:
		b.code, _, _ = strings.Cut(rest, " ")
	case `\h`:
		b.name = rest
	case `\ide`, `\toc1`, `\toc2`, `\toc3`, `\mt1`:
	case `\p`:
		if rest != "" {
			return errors.New(`text after \p`)
		}
	case `\d`:
		// The titles of the psalms are not verses and are left out. They are
		// still checked, so that an unknown marker does not pass.
		_, err := clean(rest)
		return err
	case `\c`:
		if n, err := strconv.Atoi(rest); err != nil || n != len(b.chapters)+1 {
			return fmt.Errorf("chapter %q out of order", rest)
		}
		b.chapters = append(b.chapters, nil)
	case `\v`:
		if len(b.chapters) == 0 {
			return errors.New("verse before the first chapter")
		}
		c := len(b.chapters) - 1
		number, text, _ := strings.Cut(rest, " ")
		n, err := strconv.Atoi(number)
		// A verse listed as empty may also be missing altogether.
		if next := len(b.chapters[c]) + 1; err == nil && n == next+1 && empty[fmt.Sprintf("%s %d:%d", b.code, c+1, next)] {
			b.chapters[c] = append(b.chapters[c], "")
		}
		if err != nil || n != len(b.chapters[c])+1 {
			return fmt.Errorf("verse %q of chapter %d out of order or repeated", number, c+1)
		}
		ref := fmt.Sprintf("%s %d:%s", b.code, c+1, number)
		text, err = clean(text)
		if err != nil {
			return fmt.Errorf("%s: %w", ref, err)
		}
		if s, ok := stray[ref]; ok {
			if !strings.Contains(text, s) {
				return fmt.Errorf("%s: expected to remove %q", ref, s)
			}
			text = strings.Replace(text, s, "", 1)
		}
		if (text == "") != empty[ref] {
			return fmt.Errorf("%s: empty verse, or text in one listed as empty", ref)
		}
		b.chapters[c] = append(b.chapters[c], text)
	default:
		return fmt.Errorf("unknown marker or text %q", marker)
	}
	return nil
}
