package handlers

import (
	"net/http"

	"github.com/avsbhq/avsb-agent/internal/evaluator"
	"github.com/avsbhq/avsb-agent/internal/store"
)

// LookupRequest is the body for POST /v1/lookup.
type LookupRequest struct {
	UserID  string `json:"userId"`
	FlagKey string `json:"flagKey"`
}

// LookupResponse is the body returned by POST /v1/lookup.
type LookupResponse struct {
	Assignment *evaluator.StickyAssignment `json:"assignment"`
}

// Lookup returns the handler for POST /v1/lookup, a sticky-bucket read.
func Lookup(st *store.Store, d Deps) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !RequireMethod(w, r, http.MethodPost) {
			return
		}
		var req LookupRequest
		if !DecodeBody(w, r, &req) {
			return
		}
		if req.UserID == "" || req.FlagKey == "" {
			WriteError(w, http.StatusBadRequest, "user_id_flag_key_required")
			return
		}
		a, ok := st.LookupSticky(req.UserID, req.FlagKey)
		if !ok {
			WriteJSON(w, http.StatusOK, LookupResponse{Assignment: nil})
			return
		}
		WriteJSON(w, http.StatusOK, LookupResponse{Assignment: &a})
	})
}
