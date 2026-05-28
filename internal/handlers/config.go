package handlers

import (
	"net/http"

	"github.com/avsbhq/avsb-agent/internal/datafile"
)

// ConfigResponse is the body for GET /v1/config.
type ConfigResponse struct {
	Version          string `json:"version"`
	SDKVersion       string `json:"sdkVersion"`
	DatafilePolledAt int64  `json:"datafilePolledAt"`
	Healthy          bool   `json:"healthy"`
}

// Config returns the handler for GET /v1/config.
//
// agentVersion is the binary build version reported to clients.
// sdkVersion is the wire-protocol version (the spec §2 schema version).
func Config(cache *datafile.Cache, agentVersion, sdkVersion string, d Deps) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !RequireMethod(w, r, http.MethodGet) {
			return
		}
		WriteJSON(w, http.StatusOK, ConfigResponse{
			Version:          agentVersion,
			SDKVersion:       sdkVersion,
			DatafilePolledAt: cache.LastPolledAt(),
			Healthy:          cache.Healthy() && cache.Parsed() != nil,
		})
	})
}
