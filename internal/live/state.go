// Package live holds the slide that is on the screens and keeps every screen
// and the key-value server agreeing about it.
package live

import (
	"encoding/json"
	"errors"
	"fmt"
)

const (
	maxIDLen      = 64
	maxPayloadLen = 1024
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
	Blank   bool   `json:"blank"`
	Version int64  `json:"version"`
}

// nothing is the state before anything was shown. Any real state is newer.
var nothing = State{Blank: true}

func (s State) validate() error {
	for _, id := range []string{s.Service, s.Item} {
		if !validID(id) {
			return fmt.Errorf("ids are at most %d letters, digits, dots, dashes or underscores", maxIDLen)
		}
	}
	if s.Slide < 0 {
		return errors.New("slide is negative")
	}
	return nil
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
