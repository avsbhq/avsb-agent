package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/avsbhq/avsb-agent/internal/datafile"
)

func TestConfigReportsVersion(t *testing.T) {
	cache := warmCache(t)
	h := Config(cache, "v1.2.3", "2", Deps{})
	req := httptest.NewRequest(http.MethodGet, "/v1/config", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var resp ConfigResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Version != "v1.2.3" || resp.SDKVersion != "2" {
		t.Fatalf("unexpected versions: %+v", resp)
	}
	if !resp.Healthy {
		t.Fatal("expected healthy=true with warm cache")
	}
}

func TestConfigUnhealthyWhenColdCache(t *testing.T) {
	cache := &datafile.Cache{}
	h := Config(cache, "v0.0.1", "2", Deps{})
	req := httptest.NewRequest(http.MethodGet, "/v1/config", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var resp ConfigResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Healthy {
		t.Fatal("expected healthy=false on cold cache")
	}
}
