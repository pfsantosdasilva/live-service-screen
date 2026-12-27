package control

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"

	"github.com/pfsantosdasilva/live-service-screen/internal/kvclient"
	"github.com/pfsantosdasilva/live-service-screen/internal/live"
)

var errDown = errors.New("down")

// memoryKV takes every write unless it is down.
type memoryKV struct {
	mu      sync.Mutex
	down    bool
	sets    int
	bounded bool // whether the last write had a deadline
}

func (m *memoryKV) Set(ctx context.Context, _ string, _ []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, m.bounded = ctx.Deadline()
	if m.down {
		return errDown
	}
	m.sets++
	return nil
}

func (m *memoryKV) Get(context.Context, string) ([]byte, bool, error)            { return nil, false, nil }
func (m *memoryKV) Publish(context.Context, string, []byte) (int, error)         { return 0, nil }
func (m *memoryKV) Subscribe(context.Context, kvclient.Handler, ...string) error { return nil }

type order Order

func (o order) Current(context.Context) (Order, error) { return Order(o), nil }

// Item a has two slides and item b one.
var testOrder = order{Service: "s", Items: []Item{
	{ID: "a", Slides: []Slide{{Text: "a0", Label: "A"}, {Text: "a1"}}},
	{ID: "empty"},
	{ID: "b", Slides: []Slide{{Text: "b0"}}},
}}

func setup(t *testing.T, orders Orders) (*Controller, *live.Hub, *memoryKV) {
	t.Helper()
	store := &memoryKV{}
	hub := live.NewHub(store, slog.New(slog.DiscardHandler))
	return New(hub, orders), hub, store
}

// show puts s on the screens and returns it with its version.
func show(t *testing.T, hub *live.Hub, s live.State) live.State {
	t.Helper()
	s, err := hub.SetIf(context.Background(), hub.Current().Version, s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMovement(t *testing.T) {
	at := func(item string, slide int) *live.State {
		return &live.State{Service: "s", Item: item, Slide: slide, Text: "shown"}
	}
	tests := []struct {
		name           string
		from           *live.State // nil is the starting state
		next, previous string      // text shown afterwards; "" for no change
	}{
		{name: "starting state", next: "a0", previous: "b0"},
		{name: "first slide", from: at("a", 0), next: "a1"},
		{name: "last of an item", from: at("a", 1), next: "b0", previous: "a0"},
		{name: "last slide", from: at("b", 0), previous: "a1"},
		{name: "item gone", from: at("gone", 3), next: "a0", previous: "b0"},
		{name: "item without slides", from: at("empty", 0), next: "a0", previous: "b0"},
		{name: "another service", from: &live.State{Service: "other", Item: "a"}, next: "a0", previous: "b0"},
		{name: "slide gone", from: at("a", 7), next: "b0", previous: "a1"},
	}
	for _, tt := range tests {
		for direction, want := range map[string]string{"next": tt.next, "previous": tt.previous} {
			t.Run(tt.name+" "+direction, func(t *testing.T) {
				c, hub, _ := setup(t, testOrder)
				from := hub.Current()
				if tt.from != nil {
					from = show(t, hub, *tt.from)
				}
				move := c.Next
				if direction == "previous" {
					move = c.Previous
				}
				got, err := move(context.Background(), from.Version)
				if err != nil || got != hub.Current() {
					t.Fatalf("got %+v, %v; screens have %+v", got, err, hub.Current())
				}
				if want == "" {
					if got != from {
						t.Fatalf("got %+v, want no change from %+v", got, from)
					}
					return
				}
				if got.Text != want || got.Service != "s" || got.Blank || got.Version <= from.Version {
					t.Fatalf("got %+v, want %s", got, want)
				}
			})
		}
	}
}

func TestEmptyOrder(t *testing.T) {
	c, hub, store := setup(t, order{Service: "s"})
	for _, move := range []func(context.Context, int64) (live.State, error){c.Next, c.Previous} {
		if got, err := move(context.Background(), 0); err != nil || got != hub.Current() || store.sets != 0 {
			t.Fatalf("got %+v, %v after %d writes", got, err, store.sets)
		}
	}
}

func TestGoTo(t *testing.T) {
	c, hub, store := setup(t, testOrder)
	got, err := c.GoTo(context.Background(), 0, "a", 1)
	if err != nil || got.Text != "a1" || got.Item != "a" || got.Slide != 1 || got.Blank || got != hub.Current() {
		t.Fatalf("GoTo = %+v, %v", got, err)
	}
	if again, err := c.GoTo(context.Background(), got.Version, "a", 1); err != nil || again != got || store.sets != 1 {
		t.Fatalf("repeated GoTo = %+v, %v after %d writes", again, err, store.sets)
	}
	if !store.bounded {
		t.Fatal("the write had no deadline")
	}
	for _, bad := range []struct {
		item  string
		slide int
	}{{"a", 2}, {"a", -1}, {"gone", 0}, {"", 0}, {"empty", 0}} {
		if _, err := c.GoTo(context.Background(), got.Version, bad.item, bad.slide); !errors.Is(err, ErrSlideNotFound) {
			t.Errorf("GoTo(%q, %d): %v", bad.item, bad.slide, err)
		}
	}
	if hub.Current() != got {
		t.Fatalf("screens have %+v", hub.Current())
	}
}

func TestBlank(t *testing.T) {
	c, hub, store := setup(t, testOrder)
	ctx := context.Background()
	if got, err := c.Blank(ctx, 0, true); err != nil || got != hub.Current() || store.sets != 0 {
		t.Fatalf("blanking a blank screen: %+v, %v", got, err)
	}
	shown := show(t, hub, live.State{Service: "s", Item: "a", Text: "a0", Label: "A"})

	blanked, err := c.Blank(ctx, shown.Version, true)
	want := shown
	want.Blank, want.Version = true, blanked.Version
	if err != nil || blanked != want || blanked.Version <= shown.Version {
		t.Fatalf("Blank = %+v, %v; want %+v", blanked, err, want)
	}
	if again, err := c.Blank(ctx, blanked.Version, true); err != nil || again != blanked || store.sets != 2 {
		t.Fatalf("Blank again = %+v, %v after %d writes", again, err, store.sets)
	}
	if back, err := c.Blank(ctx, blanked.Version, false); err != nil || back.Blank || back.Text != "a0" {
		t.Fatalf("unblank = %+v, %v", back, err)
	}
	// Moving shows the slide again.
	blanked, err = c.Blank(ctx, hub.Current().Version, true)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Next(ctx, blanked.Version); err != nil || got.Blank || got.Text != "a1" {
		t.Fatalf("Next = %+v, %v", got, err)
	}
}

func TestStaleVersion(t *testing.T) {
	c, hub, store := setup(t, testOrder)
	ctx := context.Background()
	shown := show(t, hub, live.State{Service: "s", Item: "b", Text: "b0"})
	old := shown.Version - 1
	// The last three would change nothing with the right version.
	for name, change := range map[string]func() (live.State, error){
		"previous":   func() (live.State, error) { return c.Previous(ctx, old) },
		"goto":       func() (live.State, error) { return c.GoTo(ctx, old, "a", 0) },
		"blank":      func() (live.State, error) { return c.Blank(ctx, old, true) },
		"next, end":  func() (live.State, error) { return c.Next(ctx, old) },
		"unblank":    func() (live.State, error) { return c.Blank(ctx, old, false) },
		"goto, same": func() (live.State, error) { return c.GoTo(ctx, old, "b", 0) },
	} {
		if got, err := change(); !errors.Is(err, live.ErrStale) || got != shown {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	if store.sets != 1 || hub.Current() != shown {
		t.Fatalf("%d writes, screens have %+v", store.sets, hub.Current())
	}
}

func TestSameVersionAtOnce(t *testing.T) {
	c, hub, store := setup(t, testOrder)
	for round := range 50 {
		version := show(t, hub, live.State{Service: "s", Item: "a"}).Version
		var errs [2]error
		var wg sync.WaitGroup
		for i := range errs {
			wg.Go(func() { _, errs[i] = c.Next(context.Background(), version) })
		}
		wg.Wait()
		won, lost := errs[0], errs[1]
		if won != nil {
			won, lost = lost, won
		}
		if won != nil || !errors.Is(lost, live.ErrStale) || hub.Current().Slide != 1 || store.sets != 2*(round+1) {
			t.Fatalf("round %d: %v, %v; screens have %+v", round, errs[0], errs[1], hub.Current())
		}
	}
}

func TestStoreDown(t *testing.T) {
	c, hub, store := setup(t, testOrder)
	store.down = true
	if _, err := c.Next(context.Background(), 0); !errors.Is(err, live.ErrUnavailable) || hub.Current().Version != 0 {
		t.Fatalf("Next: %v; screens have %+v", err, hub.Current())
	}
}

// Every sample slide must be one the screens accept.
func TestSampleOrder(t *testing.T) {
	c, hub, _ := setup(t, SampleOrder{})
	_, o, err := c.View(context.Background())
	if err != nil || len(o.Items) < 2 {
		t.Fatalf("View = %+v, %v", o, err)
	}
	for _, item := range o.Items {
		for i := range item.Slides {
			if _, err := c.GoTo(context.Background(), hub.Current().Version, item.ID, i); err != nil {
				t.Errorf("%s slide %d: %v", item.ID, i, err)
			}
		}
	}
}
