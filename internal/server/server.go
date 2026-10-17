// Package server wires the agent's HTTP routing. The mux registers the
// §8.7 endpoints, applies the auth middleware to protected routes, and
// exposes /metrics and /healthz unauthenticated for sidecar probes.
package server

import (
	"context"
	"net/http"
	"time"

	"github.com/avsbhq/avsb-agent/internal/auth"
	"github.com/avsbhq/avsb-agent/internal/config"
	"github.com/avsbhq/avsb-agent/internal/datafile"
	"github.com/avsbhq/avsb-agent/internal/handlers"
	"github.com/avsbhq/avsb-agent/internal/logging"
	"github.com/avsbhq/avsb-agent/internal/metrics"
	"github.com/avsbhq/avsb-agent/internal/notifications"
	"github.com/avsbhq/avsb-agent/internal/store"
)

// SDKWireVersion identifies the wire-protocol revision the agent
// serves. Bumped when §2 ships a breaking change.
const SDKWireVersion = "2"

// Components is the bundle of stateful objects wired into the server.
type Components struct {
	Cache   *datafile.Cache
	Store   *store.Store
	Hub     *notifications.Hub
	Metrics *metrics.Registry
	Logger  *logging.Logger
}

// HTTPClient is the minimal interface used for outbound calls (track).
type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

// Build returns a configured *http.Server. The returned server is not
// started; the caller is responsible for ListenAndServe (or the TLS
// equivalent). It also seeds comp.Store (from store.New) with the learned
// bandit models config.FromEnv read from AVSB_BANDIT_MODELS_FILE, so they
// are in place before the first request.
func Build(cfg *config.Config, comp Components, outbound HTTPClient) *http.Server {
	mux := http.NewServeMux()
	d := handlers.Deps{Logger: comp.Logger}

	banditModels := comp.Store.BanditModels()
	banditModels.Seed(cfg.BanditModels)
	if n := len(cfg.BanditModels); n > 0 && comp.Logger != nil {
		comp.Logger.Info("bandit models loaded", "count", n, "file", cfg.BanditModelsFile)
	}

	// Unprotected endpoints — orchestration probes and metrics.
	mux.Handle("/healthz", healthz(comp.Cache))
	mux.Handle("/metrics", metricsHandler(comp.Metrics))

	// Protected endpoints — wrapped in the SDK-key middleware.
	protected := http.NewServeMux()
	protected.Handle("/v1/decide", handlers.Decide(comp.Cache, comp.Store, comp.Metrics, d))
	protected.Handle("/v1/track", handlers.Track(comp.Cache, outbound, cfg.CollectEndpoint, d))
	protected.Handle("/v1/override/user", handlers.UserOverride(comp.Store, d))
	protected.Handle("/v1/override/global", handlers.GlobalOverride(comp.Store, d))
	protected.Handle("/v1/lookup", handlers.Lookup(comp.Store, d))
	protected.Handle("/v1/save", handlers.Save(comp.Store, d))
	protected.Handle("/v1/config", handlers.Config(comp.Cache, cfg.Version, SDKWireVersion, d))
	protected.Handle("/v1/datafile", handlers.Datafile(comp.Cache, d))
	protected.Handle("/v1/notifications/event-stream", handlers.Notifications(comp.Hub, d))
	protected.Handle(handlers.BanditModelPathPrefix, handlers.BanditModel(banditModels, d))

	mux.Handle("/v1/", auth.Middleware(cfg.SDKKey, protected))

	addr := addressFromPort(cfg.Port)
	return &http.Server{
		Addr:              addr,
		Handler:           recoverer(comp.Logger, mux),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

// Shutdown gracefully drains the server with a 10-second deadline.
func Shutdown(srv *http.Server) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(ctx)
}

func healthz(cache *datafile.Cache) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cache.Healthy() && cache.Parsed() != nil {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("not ready"))
	})
}

func metricsHandler(m *metrics.Registry) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		m.WriteText(w)
	})
}

// recoverer converts a panic in any downstream handler into a 500 JSON
// envelope. Per the spec: "No panic in handler paths".
func recoverer(logger *logging.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if logger != nil {
					logger.Error("panic in handler", "path", r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":"internal_error"}`))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func addressFromPort(port int) string {
	return ":" + itoa(port)
}

// itoa is a tiny zero-alloc int-to-string for ports — avoids importing
// strconv just for one call in the server wiring.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	buf := [6]byte{}
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
