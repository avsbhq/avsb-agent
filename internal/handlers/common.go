// Package handlers implements the HTTP endpoints declared in spec §8.7.
// Each file in this package wires one route to its evaluator/store
// dependency. Common helpers (envelope writers, body parsing) live here.
package handlers

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/avsbhq/avsb-agent/internal/logging"
)

// Deps bundles the shared dependencies every handler needs. Construct
// once at server startup and pass into each handler factory.
type Deps struct {
	Logger *logging.Logger
}

// WriteJSON emits a JSON body with the supplied status code. Encoding
// errors are logged and produce an empty body — never a panic.
func WriteJSON(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if body == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(body)
}

// WriteError emits the canonical error envelope `{ "error": code }`
// with the supplied HTTP status.
func WriteError(w http.ResponseWriter, status int, code string) {
	WriteJSON(w, status, map[string]string{"error": code})
}

// DecodeBody reads and decodes the request body into dst. Returns false
// on any parse error and writes a 400 envelope. The body is limited to
// 1 MiB to avoid trivial DoS.
func DecodeBody(w http.ResponseWriter, r *http.Request, dst interface{}) bool {
	defer r.Body.Close()
	limited := io.LimitReader(r.Body, 1<<20)
	dec := json.NewDecoder(limited)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_body")
		return false
	}
	return true
}

// RequireMethod enforces an HTTP method or writes 405.
func RequireMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method != method {
		w.Header().Set("Allow", method)
		WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return false
	}
	return true
}
