package datafile

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/avsbhq/avsb-agent/internal/notifications"
)

func TestFetchOnceSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"version":2,
			"projectType":"FEATURE_FLAG",
			"sdkKey":"k",
			"environmentKey":"prod",
			"publishedAt":"2026-01-01",
			"collectEndpoint":"https://collect.example",
			"flags":[],"audiences":[]
		}`))
	}))
	defer srv.Close()

	cache := &Cache{}
	hub := notifications.NewHub()
	f, err := NewFetcher(FetcherOptions{URL: srv.URL, Cache: cache, Hub: hub})
	if err != nil {
		t.Fatalf("new fetcher: %v", err)
	}
	if err := f.FetchOnce(context.Background()); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if cache.Parsed() == nil {
		t.Fatal("expected parsed datafile in cache")
	}
	if !cache.Healthy() {
		t.Fatal("expected healthy cache after success")
	}
}

func TestFetchOnceFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	cache := &Cache{}
	f, err := NewFetcher(FetcherOptions{URL: srv.URL, Cache: cache})
	if err != nil {
		t.Fatalf("new fetcher: %v", err)
	}
	if err := f.FetchOnce(context.Background()); err == nil {
		t.Fatal("expected error on 500 response")
	}
}

func TestFetchOnceUnchangedSuppressesEvent(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = w.Write([]byte(`{"version":2,"projectType":"FEATURE_FLAG","sdkKey":"k","environmentKey":"e","publishedAt":"P","collectEndpoint":"x","flags":[],"audiences":[]}`))
	}))
	defer srv.Close()

	cache := &Cache{}
	hub := notifications.NewHub()
	ch, unsubscribe := hub.Subscribe()
	defer unsubscribe()

	f, _ := NewFetcher(FetcherOptions{URL: srv.URL, Cache: cache, Hub: hub})
	_ = f.FetchOnce(context.Background())
	_ = f.FetchOnce(context.Background())

	// First fetch should publish; second (same publishedAt) should not.
	received := 0
	timeout := time.After(200 * time.Millisecond)
loop:
	for {
		select {
		case <-ch:
			received++
		case <-timeout:
			break loop
		}
	}
	if received != 1 {
		t.Fatalf("expected exactly 1 notify event, got %d", received)
	}
}

func TestFetcherRunCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"version":2,"projectType":"FEATURE_FLAG","sdkKey":"k","environmentKey":"e","publishedAt":"P","collectEndpoint":"x","flags":[],"audiences":[]}`))
	}))
	defer srv.Close()

	cache := &Cache{}
	f, _ := NewFetcher(FetcherOptions{URL: srv.URL, Cache: cache, Interval: 5 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.Run(ctx); close(done) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not exit after cancel")
	}
}
