// Package datafile fetches and caches the agent's flag datafile.
// The fetcher polls AVSB_DATAFILE_URL on a fixed interval, applies
// exponential backoff to failures, and notifies the SSE hub when a new
// publishedAt timestamp arrives.
package datafile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/avsbhq/avsb-agent/internal/evaluator"
	"github.com/avsbhq/avsb-agent/internal/logging"
	"github.com/avsbhq/avsb-agent/internal/metrics"
	"github.com/avsbhq/avsb-agent/internal/notifications"
)

// Cache holds the most-recent datafile bytes and parsed form.
type Cache struct {
	mu       sync.RWMutex
	raw      []byte
	parsed   *evaluator.Datafile
	lastPoll atomic.Int64 // ms-epoch of last successful poll
	healthy  atomic.Bool
}

// Set replaces the cache contents atomically.
func (c *Cache) Set(raw []byte, parsed *evaluator.Datafile) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.raw = raw
	c.parsed = parsed
	c.lastPoll.Store(time.Now().UnixMilli())
	c.healthy.Store(true)
}

// Raw returns the cached datafile bytes (caller must not mutate).
func (c *Cache) Raw() []byte {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.raw == nil {
		return nil
	}
	out := make([]byte, len(c.raw))
	copy(out, c.raw)
	return out
}

// Parsed returns the cached parsed datafile.
func (c *Cache) Parsed() *evaluator.Datafile {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.parsed
}

// LastPolledAt returns the ms-epoch of the most recent successful poll,
// or 0 if no poll has succeeded yet.
func (c *Cache) LastPolledAt() int64 {
	return c.lastPoll.Load()
}

// Healthy reports whether the cache currently has a usable datafile.
// Goes false on prolonged poll failures and back true on next success.
func (c *Cache) Healthy() bool {
	return c.healthy.Load()
}

// SetUnhealthy marks the cache stale (used by Fetcher on prolonged
// failure).
func (c *Cache) SetUnhealthy() {
	c.healthy.Store(false)
}

// FetcherOptions configures a Fetcher.
type FetcherOptions struct {
	URL      string
	Interval time.Duration
	Cache    *Cache
	Hub      *notifications.Hub
	Metrics  *metrics.Registry
	Logger   *logging.Logger
	// Client is the HTTP client used for fetches. Defaults to a Client
	// with a 10-second timeout when nil.
	Client *http.Client
	// SDKKey, when non-empty, is sent as Authorization: Bearer <key>.
	SDKKey string
}

// Fetcher polls the datafile URL on Interval and updates Cache.
type Fetcher struct {
	opts FetcherOptions
}

// NewFetcher constructs a Fetcher. URL must be non-empty.
func NewFetcher(opts FetcherOptions) (*Fetcher, error) {
	if opts.URL == "" {
		return nil, errors.New("datafile URL is required")
	}
	if opts.Cache == nil {
		return nil, errors.New("datafile cache is required")
	}
	if opts.Interval <= 0 {
		opts.Interval = 30 * time.Second
	}
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: 10 * time.Second}
	}
	return &Fetcher{opts: opts}, nil
}

// Run blocks until ctx is cancelled, polling on Interval. The first
// poll fires immediately so the cache warms on startup.
func (f *Fetcher) Run(ctx context.Context) {
	backoff := f.opts.Interval
	maxBackoff := 5 * time.Minute
	consecutiveFailures := 0

	for {
		if err := f.FetchOnce(ctx); err != nil {
			consecutiveFailures++
			if f.opts.Logger != nil {
				f.opts.Logger.Warn("datafile poll failed", "err", err.Error(), "consecutiveFailures", consecutiveFailures)
			}
			if f.opts.Metrics != nil {
				f.opts.Metrics.IncDatafilePoll("failure")
			}
			if consecutiveFailures >= 5 {
				f.opts.Cache.SetUnhealthy()
			}
			// Exponential backoff capped at maxBackoff.
			backoff = backoff * 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		} else {
			consecutiveFailures = 0
			backoff = f.opts.Interval
			if f.opts.Metrics != nil {
				f.opts.Metrics.IncDatafilePoll("success")
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
	}
}

// FetchOnce performs a single poll cycle. Returns an error on network
// failure, non-2xx status, or JSON parse failure.
func (f *Fetcher) FetchOnce(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.opts.URL, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if f.opts.SDKKey != "" {
		req.Header.Set("Authorization", "Bearer "+f.opts.SDKKey)
	}

	resp, err := f.opts.Client.Do(req)
	if err != nil {
		return fmt.Errorf("http: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("non-2xx status: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read body: %w", err)
	}

	var parsed evaluator.Datafile
	if err := json.Unmarshal(body, &parsed); err != nil {
		return fmt.Errorf("parse: %w", err)
	}

	// Detect a real change before notifying — saves SSE chatter when
	// the upstream serves the same publishedAt repeatedly.
	previous := f.opts.Cache.Parsed()
	changed := previous == nil || previous.PublishedAt != parsed.PublishedAt
	f.opts.Cache.Set(body, &parsed)

	if changed && f.opts.Hub != nil {
		f.opts.Hub.Publish(notifications.Event{
			Type:        "datafile_updated",
			PublishedAt: parsed.PublishedAt,
		})
	}
	return nil
}
