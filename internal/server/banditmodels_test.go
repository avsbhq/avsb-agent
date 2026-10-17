package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/avsbhq/avsb-agent/internal/config"
	"github.com/avsbhq/avsb-agent/internal/datafile"
	"github.com/avsbhq/avsb-agent/internal/evaluator"
	"github.com/avsbhq/avsb-agent/internal/metrics"
	"github.com/avsbhq/avsb-agent/internal/notifications"
	"github.com/avsbhq/avsb-agent/internal/store"
)

// banditWarmCache holds one flag served by the shared UCB1 bandit
// "homepage-hero"; untrained it serves arm-a, "A".
func banditWarmCache(t *testing.T) *datafile.Cache {
	t.Helper()
	df := &evaluator.Datafile{
		Version: 2,
		SDKKey:  "k",
		Flags: []evaluator.FlagEntry{{
			ID: "f_hero", Key: "hero", Type: "string", Enabled: true, DefaultVariationID: "v_a",
			Variations: []evaluator.Variation{
				{ID: "v_a", Key: "a", Value: json.RawMessage(`"A"`)},
				{ID: "v_c", Key: "c", Value: json.RawMessage(`"C"`)},
			},
			Rules: []evaluator.Rule{{ID: "r_bandit", Type: "bandit", Enabled: true, BanditID: "b_1"}},
		}},
		Bandits: []evaluator.Bandit{{ID: "b_1", Key: "homepage-hero", Config: evaluator.BanditConfig{
			Algorithm: "ucb1",
			Actions: []evaluator.BanditAction{
				{ID: "arm-a", VariationID: "v_a"},
				{ID: "arm-c", VariationID: "v_c"},
			},
		}}},
	}
	raw, _ := json.Marshal(df)
	c := &datafile.Cache{}
	c.Set(raw, df)
	return c
}

var armCLeads = evaluator.BanditModel{
	Version: "seeded-v1",
	PerAction: map[string]evaluator.BanditActionStats{
		"arm-a": {Mean: 0.1, Variance: 0.2, Samples: 300},
		"arm-c": {Mean: 0.8, Variance: 0.2, Samples: 300},
	},
}

func send(t *testing.T, srv *http.Server, method, path, key, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("X-Avsb-Sdk-Key", key)
	}
	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, req)
	return rec
}

func TestTheBanditModelRouteTakesTheSDKKey(t *testing.T) {
	st := store.New()
	srv := Build(&config.Config{SDKKey: "secret"}, Components{
		Cache: banditWarmCache(t), Store: st, Hub: notifications.NewHub(), Metrics: metrics.New(),
	}, noopClient{})
	model, _ := json.Marshal(armCLeads)
	const path = "/v1/bandits/homepage-hero/model"

	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		if rec := send(t, srv, method, path, "", string(model)); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without the SDK key: want 401, got %d", method, rec.Code)
		}
		if rec := send(t, srv, method, path, "wrong", string(model)); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s with the wrong SDK key: want 401, got %d", method, rec.Code)
		}
	}
	if st.BanditModels().Len() != 0 {
		t.Fatal("an unauthenticated PUT stored a model")
	}

	if rec := send(t, srv, http.MethodPut, path, "secret", string(model)); rec.Code != http.StatusOK {
		t.Fatalf("PUT with the key: %d %s", rec.Code, rec.Body.String())
	}
	if rec := send(t, srv, http.MethodGet, path, "secret", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"seeded-v1"`) {
		t.Fatalf("GET with the key: %d %s", rec.Code, rec.Body.String())
	}
}

func TestSeededModelsServeFromTheFirstRequest(t *testing.T) {
	cfg := &config.Config{
		SDKKey:           "secret",
		BanditModelsFile: "/etc/avsb/models.json",
		BanditModels:     map[string]evaluator.BanditModel{"homepage-hero": armCLeads},
	}
	srv := Build(cfg, Components{
		Cache: banditWarmCache(t), Store: store.New(), Hub: notifications.NewHub(), Metrics: metrics.New(),
	}, noopClient{})

	rec := send(t, srv, http.MethodPost, "/v1/decide", "secret",
		`{"flagKey":"hero","defaultValue":"default","context":{"kind":"user","key":"u_1"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("decide: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Flag evaluator.Flag `json:"flag"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decide body: %v", err)
	}
	if string(resp.Flag.Value) != `"C"` {
		t.Errorf("the seeded model decides the very first request (C); got %s", resp.Flag.Value)
	}
}
