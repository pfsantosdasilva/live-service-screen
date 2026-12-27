package live

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTextLimits(t *testing.T) {
	tests := []struct {
		name  string
		state State
		ok    bool
	}{
		{"lines and accents", State{Text: "Santo, santo\nsanto", Label: "João 3:16"}, true},
		{"longest", State{Text: strings.Repeat("x", maxTextLen), Label: strings.Repeat("x", maxLabelLen)}, true},
		{"long text", State{Text: strings.Repeat("x", maxTextLen+1)}, false},
		{"long label", State{Label: strings.Repeat("x", maxLabelLen+1)}, false},
		{"tab", State{Text: "a\tb"}, false},
		{"carriage return", State{Text: "a\r\nb"}, false},
		{"C1 control", State{Label: "a\u0085b"}, false},
		{"not UTF-8", State{Text: "a\xffb"}, false},
	}
	for _, tt := range tests {
		if err := tt.state.validate(); (err == nil) != tt.ok {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
}

// The longest state with the longest escapes must still be read back.
func TestWorstCasePayloadDecodes(t *testing.T) {
	id := strings.Repeat("x", maxIDLen)
	payload, err := json.Marshal(State{
		Service: id, Item: id, Slide: int(^uint(0) >> 1), Version: maxVersion,
		Text: strings.Repeat("<", maxTextLen), Label: strings.Repeat("&", maxLabelLen),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decode(payload); err != nil {
		t.Fatalf("%d bytes: %v", len(payload), err)
	}
}
