package live

import (
	"encoding/json"
	"testing"
)

// A state without a photo is sent as before photos existed.
func TestStateImage(t *testing.T) {
	tests := []struct {
		state State
		want  string
	}{
		{State{Service: "s", Item: "i", Text: "t", Label: "l", Version: 1},
			`{"service":"s","item":"i","slide":0,"text":"t","label":"l","blank":false,"version":1}`},
		{State{Service: "s", Item: "i", Label: "l", Image: "ABC", Version: 1},
			`{"service":"s","item":"i","slide":0,"text":"","label":"l","image":"ABC","blank":false,"version":1}`},
	}
	for _, tt := range tests {
		got, err := json.Marshal(tt.state)
		if err != nil || string(got) != tt.want {
			t.Errorf("Marshal = %s, %v; want %s", got, err, tt.want)
		}
		back, err := decode(got)
		if err != nil || back != tt.state {
			t.Errorf("decode = %+v, %v", back, err)
		}
	}
	for _, bad := range []string{"../x", "a b"} {
		if err := (State{Image: bad}).validate(); err == nil {
			t.Errorf("image %q was taken", bad)
		}
	}
}
