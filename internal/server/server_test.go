package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/avsbhq/avsb-agent/internal/config"
	"github.com/avsbhq/avsb-agent/internal/datafile"
	"github.com/avsbhq/avsb-agent/internal/evaluator"
	"github.com/avsbhq/avsb-agent/internal/metrics"
	"github.com/avsbhq/avsb-agent/internal/notifications"
	"github.com/avsbhq/avsb-agent/internal/store"
)

func ptrFloat(v float64) *float64 { return &v }

type noopClient struct{}

func (noopClient) Do(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(nil))}, nil
}

func warmCache(t *testing.T) *datafile.Cache {
	t.Helper()
	df := &evaluator.Datafile{
		Version:         2,
		ProjectType:     "FEATURE_FLAG",
		SDKKey:          "k",
		EnvironmentKey:  "e",
		PublishedAt:     "P",
		CollectEndpoint: "https://collect.example",
		Flags: []evaluator.FlagEntry{
			{
				ID: "f", Key: "checkout-v2", Type: "boolean", Enabled: true,
				DefaultVariationID: "v_off",
				Variations: []evaluator.Variation{
					{ID: "v_off", Key: "off", Value: json.RawMessage(`false`)},
					{ID: "v_on", Key: "on", Value: json.RawMessage(`true`)},
				},
				Rules: []evaluator.Rule{{
					ID: "r", Type: "ab_test", Enabled: true, HashAttribute: "userId",
					TrafficAllocation: ptrFloat(1.0),
					Variations: []evaluator.RuleVariation{
						{VariationID: "v_off", Percentage: 0.5},
						{VariationID: "v_on", Percentage: 0.5},
					},
				}},
			},
		},
	}
	raw, _ := json.Marshal(df)
	c := &datafile.Cache{}
	c.Set(raw, df)
	return c
}

func TestServerRoutesAuthAndDecide(t *testing.T) {
	cfg := &config.Config{SDKKey: "secret", Version: "v0.0.1"}
	srv := Build(cfg, Components{
		Cache:   warmCache(t),
		Store:   store.New(),
		Hub:     notifications.NewHub(),
		Metrics: metrics.New(),
	}, noopClient{})

	body, _ := json.Marshal(map[string]interface{}{
		"flagKey":      "checkout-v2",
		"defaultValue": false,
		"context":      map[string]string{"kind": "user", "key": "u_1"},
	})

	// Missing auth — 401.
	req := httptest.NewRequest(http.MethodPost, "/v1/decide", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 missing auth, got %d", rec.Code)
	}

	// Correct auth — 200.
	req = httptest.NewRequest(http.MethodPost, "/v1/decide", bytes.NewReader(body))
	req.Header.Set("X-Avsb-Sdk-Key", "secret")
	rec = httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestServerMetricsAndHealthz(t *testing.T) {
	cfg := &config.Config{SDKKey: "secret"}
	srv := Build(cfg, Components{
		Cache:   warmCache(t),
		Store:   store.New(),
		Hub:     notifications.NewHub(),
		Metrics: metrics.New(),
	}, noopClient{})

	// /metrics is unauthenticated.
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /metrics, got %d", rec.Code)
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("avsb_decisions_total")) {
		t.Fatal("expected metrics body to contain decisions counter")
	}

	// /healthz is unauthenticated and returns ok with warm cache.
	req = httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec = httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", rec.Code)
	}
}
