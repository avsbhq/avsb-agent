package handlers

import (
	"net/http"

	"github.com/avsbhq/avsb-agent/internal/evaluator"
	"github.com/avsbhq/avsb-agent/internal/store"
)

// SaveRequest is the body for POST /v1/save.
type SaveRequest struct {
	UserID     string                       `json:"userId"`
	FlagKey    string                       `json:"flagKey"`
	Assignment *evaluator.StickyAssignment  `json:"assignment"`
}

// Save returns the handler for POST /v1/save, a sticky-bucket write.
func Save(st *store.Store, d Deps) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !RequireMethod(w, r, http.MethodPost) {
			return
		}
		var req SaveRequest
		if !DecodeBody(w, r, &req) {
			return
		}
		if req.UserID == "" || req.FlagKey == "" || req.Assignment == nil {
			WriteError(w, http.StatusBadRequest, "user_id_flag_key_assignment_required")
			return
		}
		st.SaveSticky(req.UserID, req.FlagKey, *req.Assignment)
		WriteJSON(w, http.StatusOK, map[string]bool{"accepted": true})
	})
}
