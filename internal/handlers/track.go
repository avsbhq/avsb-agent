package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/avsbhq/avsb-agent/internal/datafile"
	"github.com/avsbhq/avsb-agent/internal/evaluator"
)

// TrackRequest is the body for POST /v1/track.
type TrackRequest struct {
	EventKey string                  `json:"eventKey"`
	Payload  evaluator.TrackPayload  `json:"payload"`
}

// HTTPClient is the minimal interface the track handler needs. Mocked
// in tests so we don't hit the network.
type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

// Track returns the http.Handler for POST /v1/track. Events are
// forwarded to the analytics endpoint declared in the datafile.
//
// The forward is fire-and-forget: the request returns 200 as soon as
// the payload is validated. Forwarding errors are logged but do not
// fail the API call — analytics should never block the host app.
//
// configuredEndpoint, when non-empty, overrides the datafile's
// collectEndpoint.
func Track(cache *datafile.Cache, client HTTPClient, configuredEndpoint string, d Deps) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !RequireMethod(w, r, http.MethodPost) {
			return
		}
		var req TrackRequest
		if !DecodeBody(w, r, &req) {
			return
		}
		if req.EventKey == "" {
			WriteError(w, http.StatusBadRequest, "event_key_required")
			return
		}

		endpoint := configuredEndpoint
		if endpoint == "" {
			if df := cache.Parsed(); df != nil {
				endpoint = df.CollectEndpoint
			}
		}
		if endpoint == "" {
			WriteError(w, http.StatusServiceUnavailable, "collect_endpoint_unavailable")
			return
		}

		go forwardEvent(client, endpoint, req, d)
		WriteJSON(w, http.StatusAccepted, map[string]bool{"accepted": true})
	})
}

func forwardEvent(client HTTPClient, endpoint string, req TrackRequest, d Deps) {
	body, err := json.Marshal(map[string]interface{}{
		"eventKey":   req.EventKey,
		"timestamp":  time.Now().UnixMilli(),
		"value":      req.Payload.Value,
		"properties": req.Payload.Properties,
		"context":    req.Payload.Context,
	})
	if err != nil {
		if d.Logger != nil {
			d.Logger.Error("track forward: marshal failed", "err", err.Error())
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		if d.Logger != nil {
			d.Logger.Error("track forward: build failed", "err", err.Error())
		}
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(httpReq)
	if err != nil {
		if d.Logger != nil {
			d.Logger.Warn("track forward: transport failed", "err", err.Error())
		}
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 && d.Logger != nil {
		d.Logger.Warn("track forward: non-2xx", "status", resp.StatusCode)
	}
}
