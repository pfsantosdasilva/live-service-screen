// Package live holds the slide that is on the screens and keeps every screen
// and the key-value server agreeing about it.
package live

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxIDLen    = 64
	maxTextLen  = 1000
	maxLabelLen = 100
	// maxPayloadLen leaves room for the longest text and label with every byte
	// written as a six-byte JSON escape, plus the other fields.
	maxPayloadLen = 6*(maxTextLen+maxLabelLen) + 512
	// maxVersion is the largest integer a browser reads exactly. It also keeps
	// a corrupt value from using up the int64 the next version is counted in.
	maxVersion = 1<<53 - 1
)

// State is what the screens show. It is always sent whole, so a screen that
// missed a change is right again at the next one.
type State struct {
	Service string `json:"service"`
	Item    string `json:"item"`
	Slide   int    `json:"slide"`
	Text    string `json:"text"`  // the slide's lines, separated by \n
	Label   string `json:"label"` // small caption, such as "João 3:16"
	// Image is the id of the photo of a photo slide, whose text is empty.
	Image   string `json:"image,omitempty"`
	Blank   bool   `json:"blank"`
	Version int64  `json:"version"`
}

// nothing is the state before anything was shown. Any real state is newer.
var nothing = State{Blank: true}

func (s State) validate() error {
	for _, id := range []string{s.Service, s.Item, s.Image} {
		if !validID(id) {
			return fmt.Errorf("ids are at most %d letters, digits, dots, dashes or underscores", maxIDLen)
		}
	}
	if s.Slide < 0 {
		return errors.New("slide is negative")
	}
	if !validText(s.Text, maxTextLen) || !validText(s.Label, maxLabelLen) {
		return fmt.Errorf("text is at most %d bytes and label %d, in UTF-8 with no control characters but newline",
			maxTextLen, maxLabelLen)
	}
	return nil
}

func validText(s string, limit int) bool {
	return len(s) <= limit && utf8.ValidString(s) &&
		!strings.ContainsFunc(s, func(r rune) bool { return r != '\n' && unicode.IsControl(r) })
}

// validID accepts the empty id, for a blank screen with nothing chosen.
func validID(id string) bool {
	if len(id) > maxIDLen {
		return false
	}
	for _, c := range []byte(id) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// decode reads a state that came from the key-value server, which anything on
// its network can write to.
func decode(payload []byte) (State, error) {
	var s State
	if len(payload) > maxPayloadLen {
		return s, errors.New("payload too large")
	}
	if err := json.Unmarshal(payload, &s); err != nil {
		return s, err
	}
	if s.Version < 1 || s.Version > maxVersion {
		return s, errors.New("version out of range")
	}
	return s, s.validate()
}
