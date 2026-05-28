package handlers

import (
	"net/http"

	"github.com/avsbhq/avsb-agent/internal/datafile"
)

// Datafile returns the handler for GET /v1/datafile. Emits the raw
// cached datafile bytes verbatim so consumers see exactly what the
// agent is evaluating against.
func Datafile(cache *datafile.Cache, d Deps) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !RequireMethod(w, r, http.MethodGet) {
			return
		}
		raw := cache.Raw()
		if raw == nil {
			WriteError(w, http.StatusServiceUnavailable, "datafile_not_ready")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	})
}
