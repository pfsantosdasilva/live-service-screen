package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/pfsantosdasilva/live-service-screen/internal/history"
)

var errBatchRefused = errors.New("the online server cannot read what was sent (400): " +
	"is it the same version as this program?")

// historyLoop sends what was shown here. The slides mirrored from the online
// server are not in it: that server recorded them.
func (c *Client) historyLoop(ctx context.Context) {
	l := &link{log: c.o.Logger, what: "history"}
	delay := c.o.HistoryInterval
	refused := false
	for {
		more, err := c.sendHistory(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			// Said once, also if the link was already down for another reason.
			if errors.Is(err, errBatchRefused) && !refused {
				refused = true
				c.o.Logger.Error("history: not sent", "error", err)
			}
			l.down(err)
			delay = min(2*delay, max(copyMaxBackoff, c.o.HistoryInterval))
		default:
			refused = false
			l.up()
			delay = c.o.HistoryInterval
			if more {
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

// sendHistory sends one batch, the oldest first, and reports whether more may
// be waiting. What was sent counts only once the server says so: if its answer
// is lost, the batch goes again and the server knows the entries.
func (c *Client) sendHistory(ctx context.Context) (more bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, historyTimeout)
	defer cancel()
	entries, last, err := c.o.History.UnsentHistory(ctx, history.MaxBatch)
	if err != nil || len(entries) == 0 {
		return false, err
	}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(history.Batch{Entries: entries}); err != nil {
		return false, fmt.Errorf("writing the history: %w", err)
	}
	res, err := c.send(ctx, http.MethodPost, history.SyncPath, http.Header{
		"Authorization": {"Bearer " + c.o.Token},
		"Content-Type":  {"application/json"},
	}, &body)
	if err != nil {
		return false, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusBadRequest {
		return false, errBatchRefused
	}
	if err := refusal(res.StatusCode); err != nil {
		return false, err
	}
	// A 200 from something else, as a page of the Wi-Fi, must not count.
	var receipt history.Receipt
	if err := json.NewDecoder(io.LimitReader(res.Body, maxReceiptLen)).Decode(&receipt); err != nil {
		return false, fmt.Errorf("reading the answer: %w", err)
	}
	if receipt.Stored+receipt.Known+receipt.Ignored != len(entries) {
		return false, errors.New("the answer does not account for what was sent: check UPSTREAM_URL")
	}
	if err := c.o.History.HistorySent(ctx, last); err != nil {
		return false, err
	}
	c.o.Logger.Info("history sent", "stored", receipt.Stored, "known", receipt.Known, "ignored", receipt.Ignored)
	return len(entries) == history.MaxBatch, nil
}
