package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/avsbhq/avsb-agent/internal/evaluator"
	"github.com/avsbhq/avsb-agent/internal/store"
)

func TestSaveAssignment(t *testing.T) {
	st := store.New()
	h := Save(st, Deps{})
	body, _ := json.Marshal(SaveRequest{
		UserID:  "u_2",
		FlagKey: "checkout-v2",
		Assignment: &evaluator.StickyAssignment{
			VariationID: "var_on",
			RuleID:      "rule_ab",
			RuleType:    "ab_test",
			AssignedAt:  1700000000000,
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/save", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	a, ok := st.LookupSticky("u_2", "checkout-v2")
	if !ok || a.VariationID != "var_on" {
		t.Fatalf("save did not persist")
	}
}

func TestSaveMissingAssignment(t *testing.T) {
	h := Save(store.New(), Deps{})
	body, _ := json.Marshal(SaveRequest{UserID: "u_2", FlagKey: "x"})
	req := httptest.NewRequest(http.MethodPost, "/v1/save", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}
