package handlers

import (
	"net/http"

	"github.com/avsbhq/avsb-agent/internal/store"
)

// OverrideRequest is the body for POST /v1/override/user and
// POST /v1/override/global.
type OverrideRequest struct {
	FlagKey      string `json:"flagKey"`
	UserID       string `json:"userId,omitempty"`
	VariationKey string `json:"variationKey"`
}

// UserOverride returns the handler for POST /v1/override/user.
func UserOverride(st *store.Store, d Deps) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !RequireMethod(w, r, http.MethodPost) {
			return
		}
		var req OverrideRequest
		if !DecodeBody(w, r, &req) {
			return
		}
		if req.FlagKey == "" || req.UserID == "" || req.VariationKey == "" {
			WriteError(w, http.StatusBadRequest, "flag_key_user_id_variation_key_required")
			return
		}
		st.SetUserOverride(req.UserID, req.FlagKey, req.VariationKey)
		WriteJSON(w, http.StatusOK, map[string]bool{"accepted": true})
	})
}

// GlobalOverride returns the handler for POST /v1/override/global.
func GlobalOverride(st *store.Store, d Deps) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !RequireMethod(w, r, http.MethodPost) {
			return
		}
		var req OverrideRequest
		if !DecodeBody(w, r, &req) {
			return
		}
		if req.FlagKey == "" || req.VariationKey == "" {
			WriteError(w, http.StatusBadRequest, "flag_key_variation_key_required")
			return
		}
		st.SetGlobalOverride(req.FlagKey, req.VariationKey)
		WriteJSON(w, http.StatusOK, map[string]bool{"accepted": true})
	})
}
