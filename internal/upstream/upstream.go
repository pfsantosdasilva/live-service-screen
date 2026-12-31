// Package upstream keeps a church laptop and the online server alike, while
// there is internet: it copies the library, follows the slide on the screens and
// sends what was shown on the laptop alone.
package upstream

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/history"
	"github.com/pfsantosdasilva/live-service-screen/internal/live"
	"github.com/pfsantosdasilva/live-service-screen/internal/replica"
)

const (
	defaultInterval        = 15 * time.Second
	defaultHistoryInterval = 30 * time.Second
	// The server pings every 15 s.
	defaultSilence = 40 * time.Second

	copyMaxBackoff   = time.Minute
	streamMinBackoff = time.Second
	streamMaxBackoff = 15 * time.Second

	headerTimeout   = 10 * time.Second
	snapshotTimeout = time.Minute
	historyTimeout  = 30 * time.Second
	// A receipt is a few numbers.
	maxReceiptLen = 1 << 10
	// A state is at most about 7 KiB.
	maxEventLen = 16 << 10
	// A leader tapping at the same moment wins a few rounds at most.
	applyAttempts = 5
)

// Copy is where the library is copied to; *store.Store has it.
type Copy interface {
	ReplicaApplied(ctx context.Context) (string, error)
	ApplyReplica(ctx context.Context, s replica.Snapshot, etag string) error
}

// Screen is what the projector here shows; *live.Hub is one.
type Screen interface {
	Current() live.State
	SetIf(ctx context.Context, expected int64, s live.State) (live.State, error)
}

// History is what was shown here and is still to be sent; *store.Store has it.
type History interface {
	UnsentHistory(ctx context.Context, limit int) ([]history.Entry, int64, error)
	HistorySent(ctx context.Context, last int64) error
}

// Options configures a Client. A duration that is zero takes its default.
type Options struct {
	URL                string // scheme and host of the online server
	Token              string // SYNC_TOKEN
	AccessClientID     string // empty without Cloudflare Access
	AccessClientSecret string
	Copy               Copy
	Screen             Screen
	History            History // nil sends nothing
	Logger             *slog.Logger

	Interval   time.Duration // between two looks for changes in the library
	Silence    time.Duration // after which the stream is taken as dead
	MinBackoff time.Duration // of the stream

	HistoryInterval time.Duration // between two looks for history to send
}

// Client follows the online server.
type Client struct {
	o    Options
	http *http.Client

	// Only the copy loop uses it: the tag of a snapshot that was not applied on
	// purpose, so that it is not fetched and refused again and again.
	ignored string
	// Only the mirror uses them: whether any online state arrived since the
	// start, and the version of the last one it took.
	heard bool
	seen  int64
}

// New returns a Client.
func New(o Options) *Client {
	if o.Interval == 0 {
		o.Interval = defaultInterval
	}
	if o.Silence == 0 {
		o.Silence = defaultSilence
	}
	if o.MinBackoff == 0 {
		o.MinBackoff = streamMinBackoff
	}
	if o.HistoryInterval == 0 {
		o.HistoryInterval = defaultHistoryInterval
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = headerTimeout
	return &Client{o: o, http: &http.Client{
		Transport: transport,
		// The tokens must not travel to wherever a redirect points.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Run copies, mirrors and sends until ctx is done. It must be called only once.
func (c *Client) Run(ctx context.Context) {
	defer c.http.CloseIdleConnections()
	var wg sync.WaitGroup
	wg.Go(func() { c.copyLoop(ctx) })
	wg.Go(func() { c.mirrorLoop(ctx) })
	if c.o.History != nil {
		wg.Go(func() { c.historyLoop(ctx) })
	}
	wg.Wait()
}

// link logs when something starts or stops working, not every attempt.
type link struct {
	log   *slog.Logger
	what  string
	state int // 0 unknown, 1 online, -1 offline
}

func (l *link) up() {
	if l.state != 1 {
		l.state = 1
		l.log.Info(l.what + ": online")
	}
}

func (l *link) down(err error) {
	if l.state != -1 {
		l.state = -1
		l.log.Warn(l.what+": offline, trying again", "error", err)
	}
}

func (c *Client) copyLoop(ctx context.Context) {
	l := &link{log: c.o.Logger, what: "library copy"}
	delay := c.o.Interval
	for {
		err := c.copyOnce(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			l.down(err)
			delay = min(2*delay, max(copyMaxBackoff, c.o.Interval))
		default:
			l.up()
			delay = c.o.Interval
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

// copyOnce fetches the library if it changed since the copy was made.
func (c *Client) copyOnce(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, snapshotTimeout)
	defer cancel()
	applied, err := c.o.Copy.ReplicaApplied(ctx)
	if err != nil {
		return err
	}
	header := http.Header{"Authorization": {"Bearer " + c.o.Token}}
	if known := c.ignored; known != "" {
		header.Set("If-None-Match", known)
	} else if applied != "" {
		header.Set("If-None-Match", applied)
	}
	res, err := c.get(ctx, replica.Path, header)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusNotModified {
		return nil
	}
	if err := refusal(res.StatusCode); err != nil {
		return err
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, replica.MaxSize+1))
	if err != nil {
		return fmt.Errorf("reading the snapshot: %w", err)
	}
	if len(body) > replica.MaxSize {
		return replica.ErrTooLarge
	}
	// Compressing proxies mark a tag as weak; without one, the body is its own.
	etag := strings.TrimPrefix(res.Header.Get("ETag"), "W/")
	if etag == "" {
		sum := sha256.Sum256(body)
		etag = `"` + hex.EncodeToString(sum[:16]) + `"`
	}
	// The same snapshot must not undo a service chosen here meanwhile.
	if etag == applied {
		c.ignored = ""
		return nil
	}
	if etag == c.ignored {
		return nil
	}
	var snapshot replica.Snapshot
	if err := json.Unmarshal(body, &snapshot); err != nil {
		return fmt.Errorf("reading the snapshot: %w", err)
	}
	err = c.o.Copy.ApplyReplica(ctx, snapshot, etag)
	switch {
	case errors.Is(err, replica.ErrEmpty):
		c.ignored = etag
		c.o.Logger.Warn("the online library is empty: keeping the copy here")
		return nil
	case err != nil:
		return fmt.Errorf("copying the snapshot: %w", err)
	}
	c.ignored = ""
	c.o.Logger.Info("library copied", "songs", len(snapshot.Songs), "services", len(snapshot.Services))
	return nil
}

func (c *Client) mirrorLoop(ctx context.Context) {
	l := &link{log: c.o.Logger, what: "live mirror"}
	delay := c.o.MinBackoff
	for {
		err := c.follow(ctx, func() {
			// Only a stream that lasted resets the delay: one that opens and
			// drops at once must not be retried at full speed for ever.
			delay = c.o.MinBackoff
		}, l.up)
		if ctx.Err() != nil {
			return
		}
		l.down(err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(2*delay, max(streamMaxBackoff, c.o.MinBackoff))
	}
}

// follow reads the stream of states until it fails. It always returns an error.
func (c *Client) follow(ctx context.Context, lasted, opened func()) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	silent := errors.New("the stream went silent")
	watchdog := time.AfterFunc(c.o.Silence, func() { cancel(silent) })
	defer watchdog.Stop()
	why := func(err error) error {
		if errors.Is(context.Cause(ctx), silent) {
			return silent
		}
		return err
	}

	res, err := c.get(ctx, "/v1/live/stream", http.Header{"Accept": {"text/event-stream"}})
	if err != nil {
		return why(err)
	}
	defer func() { _ = res.Body.Close() }()
	if err := refusal(res.StatusCode); err != nil {
		return err
	}
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		return errors.New("the answer is not an event stream: check UPSTREAM_URL")
	}

	lines := bufio.NewScanner(res.Body)
	lines.Buffer(make([]byte, 4<<10), maxEventLen)
	var event, data string
	for lines.Scan() {
		watchdog.Reset(c.o.Silence)
		line := lines.Text()
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch {
		case line == "": // the end of an event
			switch event {
			case "ping":
				opened()
				lasted()
			case "state":
				opened()
				if err := c.take(ctx, data); err != nil {
					return err
				}
			}
			event, data = "", ""
		case field == "event":
			event = value
		case field == "data":
			if len(data)+len(value) > maxEventLen {
				return errors.New("an event is too large")
			}
			data += value
		}
	}
	if err := lines.Err(); err != nil {
		return why(fmt.Errorf("reading the stream: %w", err))
	}
	return why(errors.New("the stream ended"))
}

// take puts an online state on the screen here, if it is news: the last leader
// action wins, and a state sent again after a reconnect is not an action.
//
// An error means that the state was not taken, and the stream is opened again
// to get it once more.
func (c *Client) take(ctx context.Context, data string) error {
	var state live.State
	if err := json.Unmarshal([]byte(data), &state); err != nil {
		c.o.Logger.Warn("live mirror: ignoring a state that cannot be read", "error", err)
		return nil
	}
	first := !c.heard
	c.heard = true
	// Version zero means that nothing was ever shown online.
	if state.Version <= 0 || state.Version == c.seen {
		return nil
	}
	current := c.o.Screen.Current()
	// The first state heard since the start, with a slide already chosen here:
	// the laptop restarted without internet, and this is the older of the two.
	if first && current.Version != 0 {
		c.seen = state.Version
		return nil
	}
	for range applyAttempts {
		_, err := c.o.Screen.SetIf(ctx, current.Version, state)
		switch {
		case err == nil:
			c.seen = state.Version
			return nil
		case errors.Is(err, live.ErrStale):
			current = c.o.Screen.Current()
		case errors.Is(err, live.ErrUnavailable):
			c.heard = !first // still the first one when it comes again
			return err
		default:
			c.o.Logger.Warn("live mirror: ignoring a state", "error", err)
			c.seen = state.Version
			return nil
		}
	}
	return live.ErrStale
}

// get asks the online server.
func (c *Client) get(ctx context.Context, path string, header http.Header) (*http.Response, error) {
	return c.send(ctx, http.MethodGet, path, header, nil)
}

// send makes one request. The Access token goes with every one.
func (c *Client) send(ctx context.Context, method, path string, header http.Header, body io.Reader,
) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.o.URL+path, body)
	if err != nil {
		return nil, fmt.Errorf("building the request: %w", err)
	}
	req.Header = header
	if c.o.AccessClientID != "" {
		req.Header.Set("CF-Access-Client-Id", c.o.AccessClientID)
		req.Header.Set("CF-Access-Client-Secret", c.o.AccessClientSecret)
	}
	return c.http.Do(req) //nolint:gosec // the address is the operator's own setting
}

// refusal explains a status other than 200.
func refusal(status int) error {
	switch {
	case status == http.StatusOK:
		return nil
	case status >= 300 && status < 400:
		return fmt.Errorf("the online server redirected (%d), which is not followed: "+
			"check UPSTREAM_URL and the Cloudflare Access service token", status)
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return fmt.Errorf("the online server refused us (%d): check SYNC_TOKEN and the Access service token", status)
	case status == http.StatusNotFound:
		return errors.New("the online server has no such route: set SYNC_TOKEN there")
	default:
		return fmt.Errorf("the online server answered %d", status)
	}
}
