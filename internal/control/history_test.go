package control

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

type shownList struct {
	mu    sync.Mutex
	shown []Shown
}

func (l *shownList) Record(s Shown) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.shown = append(l.shown, s)
}

func (l *shownList) items() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var ids []string
	for _, s := range l.shown {
		ids = append(ids, s.Item.ID)
	}
	return ids
}

func TestOnlyChangingMovesAreRecorded(t *testing.T) {
	ctx := context.Background()
	o := testOrder
	o.Title, o.Date = "Culto", "2026-01-04"
	c, hub, store := setup(t, o)
	list := &shownList{}
	c.WithHistory(list)
	move := func(f func(context.Context, int64) error) {
		t.Helper()
		if err := f(ctx, hub.Current().Version); err != nil {
			t.Fatal(err)
		}
	}
	next := func(ctx context.Context, v int64) error { _, err := c.Next(ctx, v); return err }
	previous := func(ctx context.Context, v int64) error { _, err := c.Previous(ctx, v); return err }
	goTo := func(ctx context.Context, v int64) error { _, err := c.GoTo(ctx, v, "b", 0); return err }
	blank := func(ctx context.Context, v int64) error { _, err := c.Blank(ctx, v, true); return err }

	move(goTo)  // b
	move(goTo)  // the same slide
	move(blank) // not a move
	move(next)  // the end
	move(goTo)  // unblanks b, which the store ignores
	move(previous)
	if got, want := list.items(), []string{"b", "b", "a"}; !slices.Equal(got, want) {
		t.Fatalf("recorded %v, want %v", got, want)
	}
	if s := list.shown[0]; s.Service != "s" || s.ServiceTitle != "Culto" || s.ServiceDate != "2026-01-04" ||
		time.Since(s.At) > time.Minute {
		t.Errorf("recorded %+v", s)
	}
	if _, err := c.Next(ctx, hub.Current().Version-1); err == nil {
		t.Fatal("stale accepted")
	}
	store.down = true
	if _, err := c.Next(ctx, hub.Current().Version); err == nil {
		t.Fatal("failed write accepted")
	}
	if got := len(list.items()); got != 3 {
		t.Errorf("%d records after refused moves", got)
	}
}

// Of the moves that saw one version, only the one that wins is recorded.
func TestConcurrentMovesRecordOnce(t *testing.T) {
	o := order{Service: "s"}
	for i := range 10 {
		o.Items = append(o.Items, Item{ID: strconv.Itoa(i), Slides: []Slide{{Text: strconv.Itoa(i)}}})
	}
	c, hub, _ := setup(t, o)
	list := &shownList{}
	c.WithHistory(list)
	for range len(o.Items) {
		version := hub.Current().Version
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() { _, _ = c.Next(context.Background(), version) })
		}
		wg.Wait()
	}
	if got := list.items(); len(got) != 10 || !slices.IsSorted(got) || len(slices.Compact(got)) != 10 {
		t.Errorf("recorded %v", got)
	}
}
