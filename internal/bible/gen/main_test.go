package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"spaces", "  um   dois  ", "um dois"},
		{"footnote", `um \f + \fr 1:1 \fk um \ft outro \f* dois`, "um dois"},
		{"cross reference", `um. \rq Isaías 7:14 \rq*`, "um."},
		{"added words", `\add Ele é \add* bom`, "Ele é bom"},
		{"space before punctuation", `um \add dois \add* , três \f + \ft x \f* .`, "um dois, três."},
		{"space after opening quote", `“ \add Um \add* ” ( \add dois \add* )`, "“Um” (dois)"},
		{"split pronoun", `disse \add -lhe \add* : vendo- o`, "disse-lhe: vendo-o"},
		{"dash kept", `dias - disse ele - a todos`, "dias - disse ele - a todos"},
		{"parenthesis left by a note", `um \f + \ft lit. (x \f* ) dois`, "um dois"},
		{"empty", `\f + \ft não contém \f*`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := clean(tt.in)
			if err != nil || got != tt.want {
				t.Errorf("clean(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
			}
		})
	}
}

const head = "\ufeff\\id GEN - X\r\n\\ide UTF-8\r\n\\h Gênesis \r\n\\toc1 Gênesis\r\n\\mt1 Gênesis\r\n"

func TestParseBook(t *testing.T) {
	src := head + "\\c 1\n\\d Título\n\\p\n\\v 1  um \n\\v 2  \\f + \\ft nada \\f*\n\\v 3  três Ver outro\n\\c 2\n\\v 1  quatro\n"
	got, err := parseBook(src, map[string]bool{"GEN 1:2": true}, map[string]string{"GEN 1:3": " Ver outro"})
	want := book{code: "GEN", name: "Gênesis", chapters: [][]string{{"um", "", "três"}, {"quatro"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("parseBook = %+v, %v; want %+v", got, err, want)
	}
}

func TestParseBookSkippedVerse(t *testing.T) {
	got, err := parseBook(head+"\\c 1\n\\v 1 um\n\\v 3 três", map[string]bool{"GEN 1:2": true}, nil)
	if want := [][]string{{"um", "", "três"}}; err != nil || !reflect.DeepEqual(got.chapters, want) {
		t.Fatalf("parseBook = %+v, %v; want %+v", got.chapters, err, want)
	}
}

func TestParseBookFails(t *testing.T) {
	tests := []struct{ name, body, want string }{
		{"unknown line marker", "\\c 1\n\\q um", "unknown marker"},
		{"text without marker", "\\c 1\n\\v 1 um\ndois", "unknown marker"},
		{"unknown inline marker", "\\c 1\n\\v 1 \\wj um\\wj*", "unknown or unclosed"},
		{"unknown marker in a note", "\\c 1\n\\v 1 um \\f + \\xx y \\f*", "unknown marker in note"},
		{"unknown marker in a title", "\\c 1\n\\d \\qs x\n\\v 1 um", "unknown or unclosed"},
		{"unclosed note", "\\c 1\n\\v 1 um \\f + \\ft y", "unknown or unclosed"},
		{"mismatched note", "\\c 1\n\\v 1 um \\f + y \\rq*", "different markers"},
		{"unclosed add", "\\c 1\n\\v 1 \\add um", "unknown or unclosed"},
		{"skipped verse", "\\c 1\n\\v 1 um\n\\v 3 três", "out of order"},
		{"repeated verse", "\\c 1\n\\v 1 um\n\\v 1 um", "repeated"},
		{"verse range", "\\c 1\n\\v 1-2 um", "out of order"},
		{"skipped chapter", "\\c 2\n\\v 1 um", "out of order"},
		{"verse before chapter", "\\v 1 um", "before the first chapter"},
		{"empty verse", "\\c 1\n\\v 1", "empty verse"},
		{"chapter without verses", "\\c 1", "no verses"},
		{"no chapters", "", "missing"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseBook(head+tt.body, nil, nil)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestEncode(t *testing.T) {
	books := make([]book, len(canon))
	for i, code := range canon {
		// Given in reverse, written in canonical order.
		books[len(canon)-1-i] = book{code: code, name: code, chapters: [][]string{{"um"}}}
	}
	first, err := encode(books)
	if err != nil {
		t.Fatal(err)
	}
	second, err := encode(books)
	if err != nil || !bytes.Equal(first, second) {
		t.Fatalf("output is not reproducible: %v", err)
	}
	if _, err := encode(books[1:]); err == nil {
		t.Error("65 books: no error")
	}
	books[0] = books[1]
	if _, err := encode(books); err == nil {
		t.Error("repeated book: no error")
	}
}
