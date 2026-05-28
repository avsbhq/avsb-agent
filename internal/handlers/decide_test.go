package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/avsbhq/avsb-agent/internal/metrics"
	"github.com/avsbhq/avsb-agent/internal/store"
)

func TestDecideHappyPath(t *testing.T) {
	cache := warmCache(t)
	st := store.New()
	m := metrics.New()
	h := Decide(cache, st, m, Deps{})

	body := map[string]interface{}{
		"flagKey":      "checkout-v2",
		"defaultValue": false,
		"context":      map[string]string{"kind": "user", "key": "u_test"},
	}
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/v1/decide", bytes.NewReader(b))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var resp DecideResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Flag.Source != "rule" {
		t.Fatalf("expected rule source, got %s", resp.Flag.Source)
	}
}

func TestDecideMissingFlagKey(t *testing.T) {
	cache := warmCache(t)
	h := Decide(cache, store.New(), metrics.New(), Deps{})
	req := httptest.NewRequest(http.MethodPost, "/v1/decide", bytes.NewReader([]byte(`{}`)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestDecideWrongMethod(t *testing.T) {
	h := Decide(warmCache(t), store.New(), metrics.New(), Deps{})
	req := httptest.NewRequest(http.MethodGet, "/v1/decide", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}
}
