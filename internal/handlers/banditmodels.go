package handlers

import (
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/avsbhq/avsb-agent/internal/evaluator"
	"github.com/avsbhq/avsb-agent/internal/store"
)

// BanditModelPathPrefix is the route prefix the bandit model handler serves:
// /v1/bandits/{banditKey}/model. It sits under /v1/ so it takes the same SDK
// key check as every other protected endpoint.
const BanditModelPathPrefix = "/v1/bandits/"

const banditModelPathSuffix = "/model"

// maxBanditModelBodyBytes is the largest model a PUT accepts, the same limit
// DecodeBody puts on every other body. The seed file allows far more.
const maxBanditModelBodyBytes = 1 << 20

// BanditModelResponse is the body returned by GET /v1/bandits/{key}/model.
type BanditModelResponse struct {
	BanditKey string                `json:"banditKey"`
	Model     evaluator.BanditModel `json:"model"`
}

// BanditModel returns the handler for /v1/bandits/{banditKey}/model (FD-38):
//
//	GET     the learned model held for the bandit, or 404 bandit_model_not_found
//	PUT     store the body as the bandit's model, replacing any held
//	DELETE  drop the model, so the bandit serves cold-start decisions again
//
// The key is one path segment, percent-encoded when it holds a reserved
// character. A model is accepted for any key, whether or not the current
// datafile has that bandit yet, so a model can be pushed ahead of a publish.
func BanditModel(models *store.BanditModelStore, d Deps) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, ok := banditKeyFromPath(r.URL.EscapedPath())
		if !ok {
			WriteError(w, http.StatusNotFound, "not_found")
			return
		}
		if err := store.ValidateBanditKey(key); err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "bandit_key_invalid", err.Error())
			return
		}

		switch r.Method {
		case http.MethodGet:
			model := models.GetModel(key)
			if model == nil {
				WriteError(w, http.StatusNotFound, "bandit_model_not_found")
				return
			}
			WriteJSON(w, http.StatusOK, BanditModelResponse{BanditKey: key, Model: *model})

		case http.MethodPut:
			defer r.Body.Close()
			model, err := store.DecodeBanditModel(io.LimitReader(r.Body, maxBanditModelBodyBytes))
			if err != nil {
				WriteError(w, http.StatusBadRequest, "invalid_body")
				return
			}
			if err := store.ValidateBanditModel(model); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "bandit_model_invalid", err.Error())
				return
			}
			models.UpdateModel(key, model)
			if d.Logger != nil {
				d.Logger.Info("bandit model stored", "banditKey", key, "version", model.Version)
			}
			WriteJSON(w, http.StatusOK, map[string]bool{"accepted": true})

		case http.MethodDelete:
			if !models.DeleteModel(key) {
				WriteError(w, http.StatusNotFound, "bandit_model_not_found")
				return
			}
			if d.Logger != nil {
				d.Logger.Info("bandit model deleted", "banditKey", key)
			}
			WriteJSON(w, http.StatusOK, map[string]bool{"deleted": true})

		default:
			w.Header().Set("Allow", "GET, PUT, DELETE")
			WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		}
	})
}

// banditKeyFromPath takes the bandit key out of an escaped request path of
// the form /v1/bandits/{key}/model. It reads the escaped path so a key holding
// a slash can still be addressed as %2F.
func banditKeyFromPath(escapedPath string) (string, bool) {
	rest, ok := strings.CutPrefix(escapedPath, BanditModelPathPrefix)
	if !ok {
		return "", false
	}
	segment, ok := strings.CutSuffix(rest, banditModelPathSuffix)
	if !ok || segment == "" || strings.Contains(segment, "/") {
		return "", false
	}
	key, err := url.PathUnescape(segment)
	if err != nil {
		return "", false
	}
	return key, true
}

// writeErrorDetail is WriteError plus a plain-language detail, for refusals
// an operator can fix from the message alone.
func writeErrorDetail(w http.ResponseWriter, status int, code, detail string) {
	WriteJSON(w, status, map[string]string{"error": code, "detail": detail})
}
