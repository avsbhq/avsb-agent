package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/avsbhq/avsb-agent/internal/datafile"
)

func TestDatafileServesCached(t *testing.T) {
	cache := warmCache(t)
	h := Datafile(cache, Deps{})
	req := httptest.NewRequest(http.MethodGet, "/v1/datafile", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if len(rec.Body.Bytes()) == 0 {
		t.Fatal("expected non-empty datafile body")
	}
}

func TestDatafileColdCache503(t *testing.T) {
	h := Datafile(&datafile.Cache{}, Deps{})
	req := httptest.NewRequest(http.MethodGet, "/v1/datafile", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", rec.Code)
	}
}
