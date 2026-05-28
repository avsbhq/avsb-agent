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

func TestLookupHit(t *testing.T) {
	st := store.New()
	st.SaveSticky("u_1", "checkout-v2", evaluator.StickyAssignment{
		VariationID: "var_on",
		RuleID:      "rule_ab",
		RuleType:    "ab_test",
		AssignedAt:  1700000000000,
	})
	h := Lookup(st, Deps{})
	body, _ := json.Marshal(LookupRequest{UserID: "u_1", FlagKey: "checkout-v2"})
	req := httptest.NewRequest(http.MethodPost, "/v1/lookup", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var resp LookupResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Assignment == nil || resp.Assignment.VariationID != "var_on" {
		t.Fatalf("unexpected assignment: %+v", resp.Assignment)
	}
}

func TestLookupMiss(t *testing.T) {
	h := Lookup(store.New(), Deps{})
	body, _ := json.Marshal(LookupRequest{UserID: "u_x", FlagKey: "nope"})
	req := httptest.NewRequest(http.MethodPost, "/v1/lookup", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var resp LookupResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Assignment != nil {
		t.Fatalf("expected nil assignment, got %+v", resp.Assignment)
	}
}
