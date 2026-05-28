// avsb-agent is the A vs B polyglot REST gateway. Run as a sidecar
// container or standalone process; clients in any language make HTTP
// calls to evaluate flags, track events, and read the datafile.
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/avsbhq/avsb-agent/internal/config"
	"github.com/avsbhq/avsb-agent/internal/datafile"
	"github.com/avsbhq/avsb-agent/internal/logging"
	"github.com/avsbhq/avsb-agent/internal/metrics"
	"github.com/avsbhq/avsb-agent/internal/notifications"
	"github.com/avsbhq/avsb-agent/internal/server"
	"github.com/avsbhq/avsb-agent/internal/store"
)

func main() {
	cfg, err := config.FromEnv()
	if err != nil {
		fatal("config: " + err.Error())
	}
	logger := logging.New(os.Stdout, cfg.LogLevel)
	logger.Info("starting avsb-agent",
		"port", cfg.Port,
		"datafileUrl", cfg.DatafileURL,
		"tls", cfg.TLSEnabled(),
		"authEnabled", cfg.AuthEnabled(),
	)

	cache := &datafile.Cache{}
	hub := notifications.NewHub()
	st := store.New()
	registry := metrics.New()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if cfg.DatafileURL != "" {
		fetcher, err := datafile.NewFetcher(datafile.FetcherOptions{
			URL:      cfg.DatafileURL,
			Interval: cfg.DatafilePollInterval,
			Cache:    cache,
			Hub:      hub,
			Metrics:  registry,
			Logger:   logger,
			SDKKey:   cfg.SDKKey,
		})
		if err != nil {
			fatal("fetcher: " + err.Error())
		}
		go fetcher.Run(ctx)
	} else {
		logger.Warn("AVSB_DATAFILE_URL not set; agent will serve 503 until a datafile is loaded")
	}

	srv := server.Build(cfg, server.Components{
		Cache:   cache,
		Store:   st,
		Hub:     hub,
		Metrics: registry,
		Logger:  logger,
	}, &http.Client{Timeout: 5 * time.Second})

	errCh := make(chan error, 1)
	go func() {
		if cfg.TLSEnabled() {
			errCh <- srv.ListenAndServeTLS(cfg.TLSCert, cfg.TLSKey)
		} else {
			errCh <- srv.ListenAndServe()
		}
	}()

	signalCh := make(chan os.Signal, 1)
	signal.Notify(signalCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-signalCh:
		logger.Info("shutdown signal received", "signal", sig.String())
		cancel()
		if err := server.Shutdown(srv); err != nil {
			logger.Error("graceful shutdown failed", "err", err.Error())
		}
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server stopped", "err", err.Error())
			os.Exit(1)
		}
	}
}

func fatal(msg string) {
	_, _ = os.Stderr.WriteString(msg + "\n")
	os.Exit(1)
}
