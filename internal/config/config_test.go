package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// clearAgentEnv blanks every variable FromEnv reads, so the developer's own
// shell cannot change a result.
func clearAgentEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"AVSB_PORT", "AVSB_SDK_KEY", "AVSB_DATAFILE_URL", "AVSB_COLLECT_ENDPOINT",
		"AVSB_TLS_CERT", "AVSB_TLS_KEY", "AVSB_LOG_LEVEL", "AVSB_POLL_INTERVAL_SECONDS",
		"AVSB_BANDIT_MODELS_FILE",
	} {
		t.Setenv(name, "")
	}
}

func writeFile(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFromEnvLoadsTheBanditModelsFile(t *testing.T) {
	clearAgentEnv(t)
	path := writeFile(t, "models.json", `{
		"homepage-hero": {"version": "v3", "algorithm": "ucb1", "perAction": {"arm-a": {"mean": 0.4, "variance": 0.1, "samples": 90}}}
	}`)
	t.Setenv("AVSB_BANDIT_MODELS_FILE", "  "+path+"  ")

	cfg, err := FromEnv()
	if err != nil {
		t.Fatalf("a valid seed file starts the agent: %v", err)
	}
	if cfg.BanditModelsFile != path {
		t.Errorf("the trimmed path is kept: got %q", cfg.BanditModelsFile)
	}
	if m, ok := cfg.BanditModels["homepage-hero"]; !ok || m.Version != "v3" || m.PerAction["arm-a"].Samples != 90 {
		t.Errorf("the file's models are loaded: %+v", cfg.BanditModels)
	}
}

func TestFromEnvRefusesToStartOnABadBanditModelsFile(t *testing.T) {
	cases := map[string]string{
		"not JSON":         `{"homepage-hero":`,
		"an invalid model": `{"homepage-hero": {"version": "v1", "perAction": {"a": {"variance": -2}}}}`,
		"an unknown field": `{"homepage-hero": {"version": "v1", "perAction": {}, "weights": []}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			clearAgentEnv(t)
			t.Setenv("AVSB_BANDIT_MODELS_FILE", writeFile(t, "models.json", body))
			cfg, err := FromEnv()
			if err == nil || cfg != nil {
				t.Fatalf("want a refusal, got cfg=%+v err=%v", cfg, err)
			}
			if !strings.HasPrefix(err.Error(), "AVSB_BANDIT_MODELS_FILE: ") {
				t.Errorf("the error names the variable to fix: %v", err)
			}
		})
	}

	t.Run("a missing file", func(t *testing.T) {
		clearAgentEnv(t)
		t.Setenv("AVSB_BANDIT_MODELS_FILE", filepath.Join(t.TempDir(), "absent.json"))
		if _, err := FromEnv(); err == nil {
			t.Fatal("a seed file that is not there must stop the start, not serve cold start silently")
		}
	})
}

func TestFromEnvWithoutAModelsFileHasNoModels(t *testing.T) {
	clearAgentEnv(t)
	cfg, err := FromEnv()
	if err != nil {
		t.Fatalf("the defaults start: %v", err)
	}
	if cfg.BanditModels != nil || cfg.BanditModelsFile != "" {
		t.Errorf("no file, no models: %+v %q", cfg.BanditModels, cfg.BanditModelsFile)
	}
	if cfg.Port != 8080 || cfg.LogLevel != "info" {
		t.Errorf("the other defaults are unchanged: port %d, level %q", cfg.Port, cfg.LogLevel)
	}
}
