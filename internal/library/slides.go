package library

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pfsantosdasilva/live-service-screen/internal/control"
)

const (
	// MaxLyricsLen bounds the pasted text, in bytes.
	MaxLyricsLen = 20 << 10
	// A full slide of the longest lines stays within the text of a live.State.
	maxLineLen    = 200
	linesPerSlide = 4
	// A repeated chorus could otherwise turn a few lines into megabytes.
	maxSlides = 200
)

const chorus = "Refrão"

var (
	markerLabels = map[string]string{
		"verso": "Verso", "estrofe": "Verso", "refrao": chorus, "coro": chorus,
		"pre-refrao": "Pré-refrão", "pre refrao": "Pré-refrão", "prerefrao": "Pré-refrão",
		"ponte": "Ponte", "final": "Final", "intro": "Introdução", "introducao": "Introdução",
	}
	markerLine = regexp.MustCompile(`^([a-z]+(?:[- ]refrao)?) *([0-9]{1,2})?$`)
	numberLine = regexp.MustCompile(`^([0-9]{1,2}) *[.)]?$`)

	spaces = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", " ", "\u00a0", " ", "\ufeff", "")
)

type stanza struct {
	label  string
	chorus bool
	lines  []string
}

// Slides divides pasted lyrics into slides. Blank lines separate stanzas, and a
// line such as "Refrão" or "[Verso 2]" names the stanza that follows.
func Slides(lyrics string) ([]control.Slide, error) {
	return divide(lyrics, true)
}

// TextSlides divides text as Slides does, but every line is words: a line such
// as "Final" or "10" names no stanza and is shown. A line too long for a slide,
// such as a pasted paragraph, continues on the next one.
func TextSlides(text string) ([]control.Slide, error) {
	return divide(text, false)
}

// Normalize gives lines one kind of ending and spaces, as the slides have them.
func Normalize(text string) string { return spaces.Replace(text) }

func divide(lyrics string, markers bool) ([]control.Slide, error) {
	if len(lyrics) > MaxLyricsLen {
		return nil, ErrTooLarge
	}
	if !utf8.ValidString(lyrics) {
		return nil, &InputError{"lyrics", "are not valid UTF-8"}
	}
	lyrics = spaces.Replace(lyrics)
	if strings.ContainsFunc(lyrics, func(r rune) bool { return r != '\n' && unicode.IsControl(r) }) {
		return nil, &InputError{"lyrics", "have control characters"}
	}

	slides := []control.Slide{}
	var current stanza
	var lastChorus []string
	// end closes the current stanza. At a marker or at the end of the text, a
	// chorus that was named but not written is the last one again. At a blank
	// line too, if there is a last one: a missing chorus is worse than an extra.
	end := func(repeat bool) error {
		if len(current.lines) == 0 {
			if !repeat && (!current.chorus || lastChorus == nil) {
				return nil // a blank line between a marker and its text
			}
			if current.chorus {
				current.lines = lastChorus
			}
		} else if current.chorus {
			lastChorus = current.lines
		}
		slides = appendSlides(slides, current)
		current = stanza{}
		if len(slides) > maxSlides {
			return &InputError{"lyrics", fmt.Sprintf("make more than %d slides", maxSlides)}
		}
		return nil
	}

	number := 0
	for line := range strings.SplitSeq(lyrics, "\n") {
		number++
		line = strings.TrimSpace(line)
		var err error
		if line == "" {
			err = end(false)
		} else if label, isChorus, ok := marker(line); ok && markers {
			err = end(true)
			current = stanza{label: label, chorus: isChorus}
		} else if len(line) > maxLineLen && !markers {
			err = end(false)
			for err == nil && len(line) > maxLineLen {
				at := lineCut(line)
				if at < 0 {
					err = &InputError{"lyrics", fmt.Sprintf("have a word longer than %d bytes (line %d)", maxLineLen, number)}
					break
				}
				slides = append(slides, control.Slide{Text: strings.TrimSpace(line[:at])})
				line = strings.TrimSpace(line[at:])
			}
			current.lines = append(current.lines, line)
		} else if len(line) > maxLineLen {
			err = &InputError{"lyrics", fmt.Sprintf("have a line longer than %d bytes (line %d)", maxLineLen, number)}
		} else {
			current.lines = append(current.lines, line)
		}
		if err != nil {
			return nil, err
		}
	}
	if err := end(true); err != nil {
		return nil, err
	}
	return slides, nil
}

// lineCut is where to divide a line that is too long: after the last sentence
// that ends in the second half of what fits, or at the last space. It is -1 if
// there is no space.
func lineCut(line string) int {
	fits := line[:maxLineLen+1]
	for i := len(fits) - 1; i > maxLineLen/2; i-- {
		if fits[i] == ' ' && strings.IndexByte(".!?", fits[i-1]) >= 0 {
			return i
		}
	}
	return strings.LastIndexByte(fits, ' ')
}

// marker reports whether the whole line names a stanza, and with what label.
func marker(line string) (label string, isChorus, ok bool) {
	if m := numberLine.FindStringSubmatch(line); m != nil {
		return numbered("Verso", m[1]), false, true
	}
	s := strings.TrimSpace(strings.TrimSuffix(line, ":"))
	for _, pair := range []string{"[]", "()"} {
		if len(s) >= 2 && s[0] == pair[0] && s[len(s)-1] == pair[1] {
			s = strings.TrimSpace(s[1 : len(s)-1])
			break
		}
	}
	s = strings.TrimSpace(strings.TrimSuffix(s, ":"))
	m := markerLine.FindStringSubmatch(plain(s))
	if m == nil {
		return "", false, false
	}
	label, ok = markerLabels[m[1]]
	if !ok {
		return "", false, false
	}
	return numbered(label, m[2]), label == chorus, true
}

func numbered(label, digits string) string {
	n, err := strconv.Atoi(digits)
	if err != nil {
		return label // there is no number
	}
	return label + " " + strconv.Itoa(n)
}

// appendSlides divides a stanza into as few slides as hold it, with sizes that
// differ by one line at most.
func appendSlides(slides []control.Slide, s stanza) []control.Slide {
	lines := s.lines
	for parts := (len(lines) + linesPerSlide - 1) / linesPerSlide; parts > 0; parts-- {
		n := (len(lines) + parts - 1) / parts
		slides = append(slides, control.Slide{Text: strings.Join(lines[:n], "\n"), Label: s.label})
		lines = lines[n:]
	}
	return slides
}
