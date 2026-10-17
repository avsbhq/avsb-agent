package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/avsbhq/avsb-agent/internal/datafile"
	"github.com/avsbhq/avsb-agent/internal/evaluator"
	"github.com/avsbhq/avsb-agent/internal/metrics"
	"github.com/avsbhq/avsb-agent/internal/store"
)

// banditCache holds one flag served by the shared UCB1 bandit "homepage-hero"
// over three arms. Untrained, UCB1 serves the lowest action id: arm-a, "A".
func banditCache(t *testing.T) *datafile.Cache {
	t.Helper()
	df := &evaluator.Datafile{
		Version: 2,
		SDKKey:  "test_key",
		Flags: []evaluator.FlagEntry{{
			ID: "flag_hero", Key: "hero", Type: "string", Enabled: true, DefaultVariationID: "var_a",
			Variations: []evaluator.Variation{
				{ID: "var_a", Key: "a", Value: json.RawMessage(`"A"`)},
				{ID: "var_b", Key: "b", Value: json.RawMessage(`"B"`)},
				{ID: "var_c", Key: "c", Value: json.RawMessage(`"C"`)},
			},
			Rules: []evaluator.Rule{{ID: "rule_bandit", Type: "bandit", Enabled: true, BanditID: "bandit_1"}},
		}},
		Bandits: []evaluator.Bandit{{ID: "bandit_1", Key: "homepage-hero", Config: evaluator.BanditConfig{
			Algorithm: "ucb1",
			Actions: []evaluator.BanditAction{
				{ID: "arm-a", VariationID: "var_a"},
				{ID: "arm-b", VariationID: "var_b"},
				{ID: "arm-c", VariationID: "var_c"},
			},
		}}},
	}
	raw, err := json.Marshal(df)
	if err != nil {
		t.Fatalf("marshal datafile: %v", err)
	}
	c := &datafile.Cache{}
	c.Set(raw, df)
	return c
}

const armCWins = `{"version":"2026-10-17","algorithm":"ucb1","perAction":{
	"arm-a":{"mean":0.1,"variance":0.2,"samples":500},
	"arm-b":{"mean":0.2,"variance":0.2,"samples":500},
	"arm-c":{"mean":0.9,"variance":0.2,"samples":500}}}`

func serve(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decideHero(t *testing.T, h http.Handler) DecideResponse {
	t.Helper()
	body := `{"flagKey":"hero","defaultValue":"default","context":{"kind":"user","key":"u_1"}}`
	rec := serve(h, http.MethodPost, "/v1/decide", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("decide: %d %s", rec.Code, rec.Body.String())
	}
	var resp DecideResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decide body: %v", err)
	}
	return resp
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var env map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("error envelope: %v (%s)", err, rec.Body.String())
	}
	return env["error"], env["detail"]
}

func TestPutThenDecideReflectsTheModelAndDeleteRestoresColdStart(t *testing.T) {
	st := store.New()
	decide := Decide(banditCache(t), st, metrics.New(), Deps{})
	models := BanditModel(st.BanditModels(), Deps{})
	const path = "/v1/bandits/homepage-hero/model"

	if got := decideHero(t, decide).Flag; string(got.Value) != `"A"` || got.Source != "bandit" {
		t.Fatalf("with no model the bandit serves cold start (A); got %s from %q", got.Value, got.Source)
	}

	if rec := serve(models, http.MethodPut, path, armCWins); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"accepted":true`) {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body.String())
	}
	learned := decideHero(t, decide).Flag
	if string(learned.Value) != `"C"` {
		t.Fatalf("after the PUT the learned best arm serves (C); got %s", learned.Value)
	}
	if !strings.Contains(strings.Join(learned.Reasons, "\n"), `read learned model "2026-10-17"`) {
		t.Errorf("the decision names the model it read: %q", learned.Reasons)
	}

	rec := serve(models, http.MethodGet, path, "")
	var got BanditModelResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("GET: %d %s", rec.Code, rec.Body.String())
	}
	if got.BanditKey != "homepage-hero" || got.Model.Version != "2026-10-17" || got.Model.PerAction["arm-c"].Samples != 500 {
		t.Errorf("GET returns the stored model: %+v", got)
	}

	if rec := serve(models, http.MethodDelete, path, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deleted":true`) {
		t.Fatalf("DELETE: %d %s", rec.Code, rec.Body.String())
	}
	if got := decideHero(t, decide).Flag; string(got.Value) != `"A"` {
		t.Errorf("after the DELETE the bandit is back on cold start (A); got %s", got.Value)
	}
	if rec := serve(models, http.MethodGet, path, ""); rec.Code != http.StatusNotFound {
		t.Errorf("GET after DELETE: want 404, got %d", rec.Code)
	} else if code, _ := errorCode(t, rec); code != "bandit_model_not_found" {
		t.Errorf("GET after DELETE: want bandit_model_not_found, got %q", code)
	}
}

func TestBanditModelRefusals(t *testing.T) {
	cases := []struct {
		name       string
		method     string
		path       string
		body       string
		status     int
		code       string
		detailHint string
	}{
		{"malformed JSON", http.MethodPut, "/v1/bandits/hero/model", `{"version":`, http.StatusBadRequest, "invalid_body", ""},
		{"a misspelled field", http.MethodPut, "/v1/bandits/hero/model", `{"version":"v1","perActions":{}}`, http.StatusBadRequest, "invalid_body", ""},
		{"a negative variance", http.MethodPut, "/v1/bandits/hero/model", `{"version":"v1","perAction":{"a":{"mean":1,"variance":-1,"samples":2}}}`, http.StatusBadRequest, "bandit_model_invalid", "variance"},
		{"no version", http.MethodPut, "/v1/bandits/hero/model", `{"perAction":{}}`, http.StatusBadRequest, "bandit_model_invalid", "version is required"},
		{"a missing model", http.MethodGet, "/v1/bandits/hero/model", "", http.StatusNotFound, "bandit_model_not_found", ""},
		{"deleting a missing model", http.MethodDelete, "/v1/bandits/hero/model", "", http.StatusNotFound, "bandit_model_not_found", ""},
		{"a method the route does not serve", http.MethodPost, "/v1/bandits/hero/model", armCWins, http.StatusMethodNotAllowed, "method_not_allowed", ""},
		{"no /model suffix", http.MethodGet, "/v1/bandits/hero", "", http.StatusNotFound, "not_found", ""},
		{"no key", http.MethodGet, "/v1/bandits//model", "", http.StatusNotFound, "not_found", ""},
		{"an extra segment", http.MethodGet, "/v1/bandits/a/b/model", "", http.StatusNotFound, "not_found", ""},
		{"a control character in the key", http.MethodGet, "/v1/bandits/%01/model", "", http.StatusBadRequest, "bandit_key_invalid", "control character"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := store.New()
			rec := serve(BanditModel(st.BanditModels(), Deps{}), c.method, c.path, c.body)
			if rec.Code != c.status {
				t.Fatalf("want %d, got %d %s", c.status, rec.Code, rec.Body.String())
			}
			code, detail := errorCode(t, rec)
			if code != c.code || !strings.Contains(detail, c.detailHint) {
				t.Errorf("want %q (detail mentioning %q), got %q / %q", c.code, c.detailHint, code, detail)
			}
			if c.status == http.StatusMethodNotAllowed && rec.Header().Get("Allow") != "GET, PUT, DELETE" {
				t.Errorf("a 405 lists the methods that work; Allow is %q", rec.Header().Get("Allow"))
			}
			if st.BanditModels().Len() != 0 {
				t.Errorf("a refused request stores nothing")
			}
		})
	}
}

func TestAKeyWithAReservedCharacterIsAddressedPercentEncoded(t *testing.T) {
	st := store.New()
	h := BanditModel(st.BanditModels(), Deps{})
	if rec := serve(h, http.MethodPut, "/v1/bandits/team%2Fhero/model", armCWins); rec.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body.String())
	}
	if st.BanditModels().GetModel("team/hero") == nil {
		t.Error("the escaped key is stored decoded, as the bandit key the datafile names")
	}
}

func TestABodyOverTheLimitIsRefused(t *testing.T) {
	var big bytes.Buffer
	big.WriteString(`{"version":"v1","perAction":{`)
	// A valid model just over the limit, so only the size can refuse it.
	for i := 0; big.Len() <= maxBanditModelBodyBytes; i++ {
		if i > 0 {
			big.WriteString(",")
		}
		big.WriteString(`"arm-` + strconv.Itoa(i) + `":{"mean":0,"variance":1,"samples":0}`)
	}
	big.WriteString(`}}`)
	st := store.New()
	rec := serve(BanditModel(st.BanditModels(), Deps{}), http.MethodPut, "/v1/bandits/hero/model", big.String())
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a body over 1 MiB: want 400, got %d", rec.Code)
	}
	if code, _ := errorCode(t, rec); code != "invalid_body" || st.BanditModels().Len() != 0 {
		t.Errorf("want invalid_body and nothing stored, got %q", code)
	}
}
