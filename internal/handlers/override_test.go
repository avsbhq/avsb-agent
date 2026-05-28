package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/avsbhq/avsb-agent/internal/store"
)

func TestUserOverride(t *testing.T) {
	st := store.New()
	h := UserOverride(st, Deps{})
	body, _ := json.Marshal(OverrideRequest{
		FlagKey:      "checkout-v2",
		UserID:       "u_admin",
		VariationKey: "on",
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/override/user", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	userOv, _ := st.SnapshotOverrides()
	if userOv["u_admin"]["checkout-v2"] != "on" {
		t.Fatalf("override not persisted")
	}
}

func TestUserOverrideMissingFields(t *testing.T) {
	h := UserOverride(store.New(), Deps{})
	body, _ := json.Marshal(OverrideRequest{FlagKey: "x"})
	req := httptest.NewRequest(http.MethodPost, "/v1/override/user", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestGlobalOverride(t *testing.T) {
	st := store.New()
	h := GlobalOverride(st, Deps{})
	body, _ := json.Marshal(OverrideRequest{
		FlagKey:      "checkout-v2",
		VariationKey: "on",
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/override/global", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	_, global := st.SnapshotOverrides()
	if global["checkout-v2"] != "on" {
		t.Fatalf("global override not persisted")
	}
}
