// Package config loads agent runtime configuration from environment
// variables. All knobs follow the AVSB_ prefix convention from the
// SDK-launch-readiness spec.
package config

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds every runtime knob for the agent process.
type Config struct {
	// Port the HTTP listener binds to. Defaults to 8080.
	Port int
	// SDKKey clients must present via the X-Avsb-Sdk-Key header.
	// Empty disables auth (development only).
	SDKKey string
	// DatafileURL is polled on a background timer for fresh flag data.
	DatafileURL string
	// DatafilePollInterval controls how often the fetcher polls.
	// Defaults to 30 seconds.
	DatafilePollInterval time.Duration
	// CollectEndpoint receives forwarded track events.
	// Falls back to the URL inside the datafile when empty.
	CollectEndpoint string
	// TLSCert and TLSKey enable HTTPS when both are set.
	TLSCert string
	TLSKey  string
	// LogLevel mirrors the spec's pino threshold:
	// debug | info | warn | error.
	LogLevel string
	// Version is reported on /v1/config.
	Version string
}

// FromEnv constructs a Config from process environment variables.
// Missing optional values fall back to sensible defaults; required
// values produce an error so the process refuses to start mis-configured.
func FromEnv() (*Config, error) {
	c := &Config{
		Port:                 8080,
		DatafilePollInterval: 30 * time.Second,
		LogLevel:             "info",
		Version:              defaultVersion,
	}

	if v := strings.TrimSpace(os.Getenv("AVSB_PORT")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > 65535 {
			return nil, errors.New("AVSB_PORT must be a positive integer in 1..65535")
		}
		c.Port = n
	}

	c.SDKKey = strings.TrimSpace(os.Getenv("AVSB_SDK_KEY"))
	c.DatafileURL = strings.TrimSpace(os.Getenv("AVSB_DATAFILE_URL"))
	c.CollectEndpoint = strings.TrimSpace(os.Getenv("AVSB_COLLECT_ENDPOINT"))
	c.TLSCert = strings.TrimSpace(os.Getenv("AVSB_TLS_CERT"))
	c.TLSKey = strings.TrimSpace(os.Getenv("AVSB_TLS_KEY"))

	if v := strings.TrimSpace(os.Getenv("AVSB_LOG_LEVEL")); v != "" {
		switch v {
		case "debug", "info", "warn", "error":
			c.LogLevel = v
		default:
			return nil, errors.New("AVSB_LOG_LEVEL must be debug|info|warn|error")
		}
	}

	if v := strings.TrimSpace(os.Getenv("AVSB_POLL_INTERVAL_SECONDS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return nil, errors.New("AVSB_POLL_INTERVAL_SECONDS must be a positive integer")
		}
		c.DatafilePollInterval = time.Duration(n) * time.Second
	}

	// TLS is opt-in but both halves must agree.
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return nil, errors.New("AVSB_TLS_CERT and AVSB_TLS_KEY must both be set or both unset")
	}

	return c, nil
}

// TLSEnabled reports whether the listener should terminate TLS.
func (c *Config) TLSEnabled() bool {
	return c.TLSCert != "" && c.TLSKey != ""
}

// AuthEnabled reports whether requests must present an SDK key.
func (c *Config) AuthEnabled() bool {
	return c.SDKKey != ""
}

// defaultVersion is the binary build version. It is overridden at
// build time via -ldflags "-X .../config.defaultVersion=<vX.Y.Z>".
var defaultVersion = "dev"
