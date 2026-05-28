package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/avsbhq/avsb-agent/internal/notifications"
)

func TestNotificationsStreamsEvent(t *testing.T) {
	hub := notifications.NewHub()
	h := Notifications(hub, Deps{})
	srv := httptest.NewServer(h)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("expected SSE content-type, got %s", resp.Header.Get("Content-Type"))
	}
	// Give the handler time to register before publishing.
	for i := 0; i < 50 && hub.SubscriberCount() == 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	hub.Publish(notifications.Event{Type: "datafile_updated", PublishedAt: "2026-01-01"})

	buf := make([]byte, 256)
	read := 0
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) && read < len(buf) {
		n, err := resp.Body.Read(buf[read:])
		read += n
		if err != nil || strings.Contains(string(buf[:read]), "datafile_updated") {
			break
		}
	}
	if !strings.Contains(string(buf[:read]), "datafile_updated") {
		t.Fatalf("expected SSE frame to contain datafile_updated, got %q", buf[:read])
	}
}

func TestNotificationsWrongMethod(t *testing.T) {
	hub := notifications.NewHub()
	h := Notifications(hub, Deps{})
	req := httptest.NewRequest(http.MethodPost, "/v1/notifications/event-stream", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}
}
