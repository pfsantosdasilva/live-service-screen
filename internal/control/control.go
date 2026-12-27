// Package control moves the screens through the order of a service.
package control

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/live"
)

// writeTimeout bounds a change, so that a phone is not left waiting.
const writeTimeout = 3 * time.Second

// ErrSlideNotFound says that the order has no such item or slide.
var ErrSlideNotFound = errors.New("control: the order has no such slide")

// Order is what a service shows, in sequence.
type Order struct {
	Service string `json:"service"`
	Items   []Item `json:"items"`
}

// Item is one part of the order, such as a song.
type Item struct {
	ID     string  `json:"id"`
	Title  string  `json:"title"`
	Slides []Slide `json:"slides"`
}

// Slide is what one screen shows.
type Slide struct {
	Text  string `json:"text"`
	Label string `json:"label"`
}

// Orders gives the order of the current service.
type Orders interface {
	Current(ctx context.Context) (Order, error)
}

// Hub holds what the screens show; *live.Hub is one.
type Hub interface {
	Current() live.State
	SetIf(ctx context.Context, expected int64, s live.State) (live.State, error)
}

// Controller changes the screens for people who may disagree about what is on
// them: every change names the version its author saw. If that is no longer the
// current one, it fails with live.ErrStale and returns the current state.
type Controller struct {
	hub    Hub
	orders Orders
}

// New returns a Controller.
func New(hub Hub, orders Orders) *Controller {
	return &Controller{hub: hub, orders: orders}
}

// View returns the state on the screens and the order to move through.
func (c *Controller) View(ctx context.Context) (live.State, Order, error) {
	o, err := c.orders.Current(ctx)
	if err != nil {
		return live.State{}, Order{}, fmt.Errorf("control: reading the order: %w", err)
	}
	return c.hub.Current(), o, nil
}

// Next shows the following slide; after the last one nothing changes.
func (c *Controller) Next(ctx context.Context, version int64) (live.State, error) {
	return c.step(ctx, version, true)
}

// Previous shows the slide before; before the first one nothing changes.
func (c *Controller) Previous(ctx context.Context, version int64) (live.State, error) {
	return c.step(ctx, version, false)
}

func (c *Controller) step(ctx context.Context, version int64, forward bool) (live.State, error) {
	return c.change(ctx, version, func(current live.State) (live.State, error) {
		o, err := c.orders.Current(ctx)
		if err != nil {
			return current, fmt.Errorf("control: reading the order: %w", err)
		}
		return neighbour(o, current, forward), nil
	})
}

// GoTo shows one slide of one item, counted from zero.
func (c *Controller) GoTo(ctx context.Context, version int64, item string, slide int) (live.State, error) {
	return c.change(ctx, version, func(current live.State) (live.State, error) {
		o, err := c.orders.Current(ctx)
		if err != nil {
			return current, fmt.Errorf("control: reading the order: %w", err)
		}
		for _, s := range o.states() {
			if s.Item == item && s.Slide == slide {
				return s, nil
			}
		}
		return current, ErrSlideNotFound
	})
}

// Blank hides or shows the current slide.
func (c *Controller) Blank(ctx context.Context, version int64, blank bool) (live.State, error) {
	return c.change(ctx, version, func(current live.State) (live.State, error) {
		current.Blank = blank
		return current, nil
	})
}

// change writes what want makes of the current state, unless that is the same.
// SetIf checks the version again, since another change may get in between.
func (c *Controller) change(ctx context.Context, version int64, want func(live.State) (live.State, error)) (live.State, error) {
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	current := c.hub.Current()
	if current.Version != version {
		return current, live.ErrStale
	}
	next, err := want(current)
	if err != nil {
		return current, err
	}
	next.Version = current.Version
	if next == current {
		return current, nil
	}
	return c.hub.SetIf(ctx, version, next)
}

// states is every slide of the order, as the screens would show it.
func (o Order) states() []live.State {
	var all []live.State
	for _, item := range o.Items {
		for i, s := range item.Slides {
			all = append(all, live.State{Service: o.Service, Item: item.ID, Slide: i, Text: s.Text, Label: s.Label})
		}
	}
	return all
}

// neighbour is the state after or before current in the order, or current itself
// at either end. If current is not in the order, as before anything was chosen,
// the order is entered at its start going forward and at its end going back.
func neighbour(o Order, current live.State, forward bool) live.State {
	all := o.states()
	first, count := 0, 0
	for i, s := range all {
		if s.Service == current.Service && s.Item == current.Item {
			if count == 0 {
				first = i
			}
			count++
		}
	}
	var to int
	switch {
	case count == 0 && forward:
		to = 0
	case count == 0:
		to = len(all) - 1
	// The item may have lost slides since this one was shown.
	case forward:
		to = first + min(current.Slide, count-1) + 1
	default:
		to = first + min(current.Slide, count) - 1
	}
	if to < 0 || to >= len(all) {
		return current
	}
	return all[to]
}
