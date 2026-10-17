package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/avsbhq/avsb-agent/internal/datafile"
	"github.com/avsbhq/avsb-agent/internal/evaluator"
	"github.com/avsbhq/avsb-agent/internal/metrics"
	"github.com/avsbhq/avsb-agent/internal/store"
)

// DecideRequest is the JSON body for POST /v1/decide.
type DecideRequest struct {
	FlagKey       string                `json:"flagKey"`
	DefaultValue  json.RawMessage       `json:"defaultValue"`
	Context       evaluator.EvalContext `json:"context"`
	DecideOptions []string              `json:"decideOptions,omitempty"`
}

// DecideResponse is the JSON body returned by POST /v1/decide.
type DecideResponse struct {
	Flag evaluator.Flag `json:"flag"`
}

// Decide returns the http.Handler for POST /v1/decide.
//
// Decision flow:
//  1. Validate body and require a flagKey.
//  2. Load the most recent datafile from cache (503 if not warmed yet).
//  3. Snapshot runtime overrides, attach the learned bandit models, and
//     dispatch to evaluator.Evaluate.
//  4. Record metrics and serialise the resulting Flag.
func Decide(cache *datafile.Cache, st *store.Store, m *metrics.Registry, d Deps) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !RequireMethod(w, r, http.MethodPost) {
			return
		}
		var req DecideRequest
		if !DecodeBody(w, r, &req) {
			return
		}
		if req.FlagKey == "" {
			WriteError(w, http.StatusBadRequest, "flag_key_required")
			return
		}
		df := cache.Parsed()
		if df == nil {
			WriteError(w, http.StatusServiceUnavailable, "datafile_not_ready")
			return
		}

		userOv, globalOv := st.SnapshotOverrides()
		opts := evaluator.EvaluateOptions{
			IncludeReasons:   includeReasons(req.DecideOptions),
			UserOverrides:    userOv,
			RuntimeOverrides: globalOv,
		}
		// Assigned only when present: a nil *BanditModelStore in the
		// interface field would not compare equal to nil.
		if models := st.BanditModels(); models != nil {
			opts.BanditModels = models
		}

		flag := evaluator.Evaluate(req.FlagKey, req.DefaultValue, req.Context, df, opts)
		if m != nil {
			m.IncDecision(req.FlagKey, flag.Source)
			m.ObserveDecide(flag.DurationMicros)
		}
		WriteJSON(w, http.StatusOK, DecideResponse{Flag: flag})
	})
}

func includeReasons(opts []string) bool {
	for _, o := range opts {
		if o == "INCLUDE_REASONS" {
			return true
		}
	}
	// Default ON for sidecar — callers debugging without a Flag's
	// reasons array is the most common pain point reported on the SDK.
	return true
}
