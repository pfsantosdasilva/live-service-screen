package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	// Footnotes and cross references, removed with their content.
	noteRE = regexp.MustCompile(`\\(f|rq) .*?\\(f|rq)\*`)
	// The markers that may appear inside a note.
	noteMarkerRE = regexp.MustCompile(`\\(fr|ft|fk) `)
	// Words added by the translators: the words stay, the markers go.
	addRE = regexp.MustCompile(`\\add (.*?)\\add\*`)

	// The source often has a space inside \add before the punctuation that
	// follows, and a removed note can leave one too.
	spaceBeforeRE = regexp.MustCompile(` ([,.;:!?”’)\]}])`)
	spaceAfterRE  = regexp.MustCompile(`([“‘(\[]) `)
	// A pronoun split from its verb, as in "disse -lhe". Only one space: with
	// two it is a dash.
	pronounRE = regexp.MustCompile(`(\p{L})(?: -|- )(o|a|os|as|lhe|lhes|me|te|se|nos|vos|no|na|nas|lo|la|los|las)([^\p{L}-]|$)`)
)

// clean turns the USFM text of one line into the words to show.
func clean(s string) (string, error) {
	var out strings.Builder
	for {
		m := noteRE.FindStringSubmatchIndex(s)
		if m == nil {
			break
		}
		note := s[m[0]:m[1]]
		if s[m[2]:m[3]] != s[m[4]:m[5]] {
			return "", fmt.Errorf("note opened and closed by different markers: %q", note)
		}
		inner := noteMarkerRE.ReplaceAllString(note[len(s[m[2]:m[3]])+2:len(note)-len(s[m[4]:m[5]])-2], "")
		if strings.Contains(inner, `\`) {
			return "", fmt.Errorf("unknown marker in note: %q", note)
		}
		out.WriteString(s[:m[0]])
		s = s[m[1]:]
		// Some notes close before their own last parenthesis, which would be
		// left alone in the verse.
		for range strings.Count(inner, "(") - strings.Count(inner, ")") {
			if t := strings.TrimSpace(s); strings.HasPrefix(t, ")") {
				s = t[1:]
			}
		}
	}
	out.WriteString(s)
	text := addRE.ReplaceAllString(out.String(), "$1")
	if strings.Contains(text, `\`) {
		return "", errors.New("unknown or unclosed marker")
	}
	text = strings.Join(strings.Fields(text), " ")
	text = spaceBeforeRE.ReplaceAllString(text, "$1")
	text = spaceAfterRE.ReplaceAllString(text, "$1")
	return pronounRE.ReplaceAllString(text, "$1-$2$3"), nil
}
