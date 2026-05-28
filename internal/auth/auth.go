// Package auth provides the X-Avsb-Sdk-Key middleware. Every protected
// endpoint must match the agent's configured SDK key; mismatches return
// a 401 with a JSON error envelope.
package auth

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
)

// HeaderName is the canonical request header carrying the SDK key.
const HeaderName = "X-Avsb-Sdk-Key"

// Middleware returns an http.Handler wrapper that enforces SDK-key
// authentication. When expectedKey is empty, auth is disabled (intended
// for local development and not for production).
func Middleware(expectedKey string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if expectedKey == "" {
			next.ServeHTTP(w, r)
			return
		}
		provided := r.Header.Get(HeaderName)
		if provided == "" {
			writeUnauthorized(w, "missing_sdk_key")
			return
		}
		// Constant-time compare to avoid timing oracle on the key.
		if subtle.ConstantTimeCompare([]byte(provided), []byte(expectedKey)) != 1 {
			writeUnauthorized(w, "invalid_sdk_key")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeUnauthorized(w http.ResponseWriter, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}
