package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/avsbhq/avsb-agent/internal/notifications"
)

// Notifications returns the handler for SSE /v1/notifications/event-stream.
// Holds the connection open and emits one `data: <json>\n\n` frame per
// event published to the hub. Clients can reconnect at will; events are
// not replayed (best-effort fan-out, like §8.7's SSE contract).
func Notifications(hub *notifications.Hub, d Deps) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !RequireMethod(w, r, http.MethodGet) {
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			WriteError(w, http.StatusInternalServerError, "streaming_unsupported")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(http.StatusOK)

		ch, unsubscribe := hub.Subscribe()
		defer unsubscribe()

		// Send a comment-frame heartbeat every 15s to keep proxies
		// from closing idle connections.
		heartbeat := time.NewTicker(15 * time.Second)
		defer heartbeat.Stop()

		// Initial comment so curl/browsers know the stream is open.
		fmt.Fprint(w, ":connected\n\n")
		flusher.Flush()

		for {
			select {
			case <-r.Context().Done():
				return
			case <-heartbeat.C:
				if _, err := fmt.Fprint(w, ":heartbeat\n\n"); err != nil {
					return
				}
				flusher.Flush()
			case evt, ok := <-ch:
				if !ok {
					return
				}
				body, err := json.Marshal(evt)
				if err != nil {
					continue
				}
				if _, err := fmt.Fprintf(w, "data: %s\n\n", body); err != nil {
					return
				}
				flusher.Flush()
			}
		}
	})
}
