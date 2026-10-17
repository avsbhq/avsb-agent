package evaluator

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"testing"
)

// mapSource is a BanditModelSource over a plain map.
type mapSource map[string]*BanditModel

func (s mapSource) GetModel(key string) *BanditModel { return s[key] }

// learnedModelCases is testdata/bandit-learned-models.json: one decision per
// evaluation path, made by the TypeScript reference engine.
type learnedModelCase struct {
	Name             string       `json:"name"`
	BanditKey        string       `json:"banditKey"`
	Config           BanditConfig `json:"config"`
	Context          EvalContext  `json:"context"`
	Model            BanditModel  `json:"model"`
	ExpectedActionID string       `json:"expectedActionId"`
}

func TestLearnedModelDecisionsMatchTheReferenceEngine(t *testing.T) {
	raw, err := os.ReadFile("testdata/bandit-learned-models.json")
	if err != nil {
		t.Fatalf("read the pinned reference decisions: %v", err)
	}
	var doc struct {
		Cases []learnedModelCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse the pinned reference decisions: %v", err)
	}
	if len(doc.Cases) < 10 {
		t.Fatalf("want at least 10 pinned paths, got %d", len(doc.Cases))
	}
	for _, c := range doc.Cases {
		t.Run(c.Name, func(t *testing.T) {
			model := c.Model
			perAction, reason := learnedBanditStats(mapSource{c.BanditKey: &model}, c.BanditKey, c.Config, c.Context)
			if reason == "" {
				t.Error("a learned model must name itself in the decision trail")
			}
			action, err := selectBanditAction(c.BanditKey, c.Config, c.Context, perAction)
			if err != nil {
				t.Fatalf("select: %v", err)
			}
			if action.ID != c.ExpectedActionID {
				t.Errorf("served %q, the reference engine serves %q", action.ID, c.ExpectedActionID)
			}
		})
	}
}

func TestJSNumberStringMatchesJavaScript(t *testing.T) {
	// Right-hand sides printed by Node's String(n).
	cases := []struct {
		in   float64
		want string
	}{
		{0, "0"},
		{math.Copysign(0, -1), "0"},
		{30, "30"},
		{2.5, "2.5"},
		{-2.5, "-2.5"},
		{100, "100"},
		{0.5, "0.5"},
		{1e20, "100000000000000000000"},
		{1e21, "1e+21"},
		{123456789012345680000, "123456789012345680000"},
		{0.000001, "0.000001"},
		{1e-7, "1e-7"},
		{-1e-7, "-1e-7"},
		{1.5e-7, "1.5e-7"},
		{0.30000000000000004, "0.30000000000000004"}, // JavaScript's 0.1 + 0.2; Go folds that constant to exactly 0.3
		{5e-324, "5e-324"},
		{1.7976931348623157e308, "1.7976931348623157e+308"},
		{1.234e22, "1.234e+22"},
		{4294967296.5, "4294967296.5"},
	}
	for _, c := range cases {
		if got := jsNumberString(c.in); got != c.want {
			t.Errorf("jsNumberString(%v): want %q, got %q", c.in, c.want, got)
		}
	}
}

func contextOf(t *testing.T, raw string) EvalContext {
	t.Helper()
	var ctx EvalContext
	if err := json.Unmarshal([]byte(raw), &ctx); err != nil {
		t.Fatalf("context %s: %v", raw, err)
	}
	return ctx
}

func TestDeriveContextBucketFollowsTheReference(t *testing.T) {
	config := BanditConfig{Actions: []BanditAction{
		{ID: "a", ContextAttributes: map[string]interface{}{"tier": "x", "device": "x"}},
		{ID: "b", ContextAttributes: map[string]interface{}{"plan": "x", "device": "x"}},
		{ID: "c"},
	}}
	cases := []struct {
		name string
		ctx  string
		want string
	}{
		{"names sorted, a string and a number read as text, a boolean as empty",
			`{"kind":"user","key":"u1","device":"mobile","tier":2,"plan":true}`, "device=mobile;plan=;tier=2"},
		{"a missing attribute reads as empty", `{"kind":"user","key":"u1"}`, "device=;plan=;tier="},
		{"null and objects read as empty", `{"kind":"user","key":"u1","device":null,"plan":{"x":1},"tier":"gold"}`, "device=;plan=;tier=gold"},
		{"numbers print the JavaScript way", `{"kind":"user","key":"u1","device":"d","plan":"p","tier":1e21}`, "device=d;plan=p;tier=1e+21"},
	}
	for _, c := range cases {
		if got := deriveContextBucket(config, contextOf(t, c.ctx)); got != c.want {
			t.Errorf("%s: want %q, got %q", c.name, c.want, got)
		}
	}

	dotted := BanditConfig{Actions: []BanditAction{
		{ID: "a", ContextAttributes: map[string]interface{}{"organization.size": "x", "device": "x"}},
	}}
	multi := contextOf(t, `{"kind":"multi","user":{"kind":"user","key":"u1","device":"mobile"},"organization":{"kind":"organization","key":"o1","size":250}}`)
	if got := deriveContextBucket(dotted, multi); got != "device=;organization.size=250" {
		t.Errorf("a dotted name walks into the sub-context; a bare name reads the top level only: got %q", got)
	}

	if got := deriveContextBucket(BanditConfig{Actions: []BanditAction{{ID: "a"}}}, multi); got != "" {
		t.Errorf("no declared names means the top-level map; got %q", got)
	}
}

func TestLearnedBanditStatsPicksTheRightMapAndNamesIt(t *testing.T) {
	config := BanditConfig{Actions: []BanditAction{
		{ID: "a", ContextAttributes: map[string]interface{}{"device": "x"}},
		{ID: "b"},
	}}
	top := map[string]BanditActionStats{"a": {Mean: 0.1, Variance: 1, Samples: 10}}
	mobile := map[string]BanditActionStats{"b": {Mean: 0.9, Variance: 1, Samples: 10}}
	model := &BanditModel{Version: "v7", PerAction: top, ContextualModels: map[string]map[string]BanditActionStats{"device=mobile": mobile}}
	source := mapSource{"hero": model}

	stats, reason := learnedBanditStats(source, "hero", config, contextOf(t, `{"kind":"user","key":"u1","device":"mobile"}`))
	if !reflect.DeepEqual(stats, mobile) || reason != `bandit "hero" read learned model "v7" for context bucket "device=mobile"` {
		t.Errorf("a bucket hit reads the contextual map: got %v, %q", stats, reason)
	}

	stats, reason = learnedBanditStats(source, "hero", config, contextOf(t, `{"kind":"user","key":"u1","device":"desktop"}`))
	if !reflect.DeepEqual(stats, top) || reason != `bandit "hero" read learned model "v7"` {
		t.Errorf("a bucket miss reads the top-level map: got %v, %q", stats, reason)
	}

	for name, src := range map[string]BanditModelSource{"no source": nil, "no model for the key": mapSource{}} {
		stats, reason = learnedBanditStats(src, "hero", config, contextOf(t, `{"kind":"user","key":"u1"}`))
		if stats != nil || reason != "" {
			t.Errorf("%s is the cold-start model with no reason line: got %v, %q", name, stats, reason)
		}
	}
}

// heroBanditDatafile is one flag served by a shared UCB1 bandit over three arms.
func heroBanditDatafile() *Datafile {
	return &Datafile{
		Version: 2,
		Flags: []FlagEntry{{
			ID: "flag_hero", Key: "hero", Type: "string", Enabled: true, DefaultVariationID: "var_a",
			Variations: []Variation{
				{ID: "var_a", Key: "a", Value: json.RawMessage(`"A"`)},
				{ID: "var_b", Key: "b", Value: json.RawMessage(`"B"`)},
				{ID: "var_c", Key: "c", Value: json.RawMessage(`"C"`)},
			},
			Rules: []Rule{{ID: "rule_bandit", Type: "bandit", Enabled: true, BanditID: "bandit_1"}},
		}},
		Bandits: []Bandit{{ID: "bandit_1", Key: "homepage-hero", Config: BanditConfig{
			Algorithm: "ucb1",
			Actions: []BanditAction{
				{ID: "arm-a", VariationID: "var_a"},
				{ID: "arm-b", VariationID: "var_b"},
				{ID: "arm-c", VariationID: "var_c"},
			},
		}}},
	}
}

func TestEvaluateServesTheLearnedModelAndLeavesColdStartUntouched(t *testing.T) {
	df := heroBanditDatafile()
	ctx := contextOf(t, `{"kind":"user","key":"u1"}`)
	evaluate := func(source BanditModelSource) Flag {
		return Evaluate("hero", json.RawMessage(`"default"`), ctx, df, EvaluateOptions{IncludeReasons: true, BanditModels: source})
	}

	cold := evaluate(nil)
	if cold.Source != "bandit" || string(cold.Value) != `"A"` {
		t.Fatalf("an untrained UCB1 bandit serves the lowest action id: got %s from %q", cold.Value, cold.Source)
	}

	// A store that holds nothing for this bandit changes nothing at all.
	empty := evaluate(mapSource{"another-bandit": {Version: "v1", PerAction: map[string]BanditActionStats{}}})
	if string(empty.Value) != string(cold.Value) || !reflect.DeepEqual(empty.Reasons, cold.Reasons) {
		t.Errorf("no model must be exactly cold start: value %s vs %s, reasons %q vs %q", empty.Value, cold.Value, empty.Reasons, cold.Reasons)
	}

	learned := evaluate(mapSource{"homepage-hero": {Version: "2026-10-17", PerAction: map[string]BanditActionStats{
		"arm-a": {Mean: 0.10, Variance: 0.2, Samples: 500},
		"arm-b": {Mean: 0.20, Variance: 0.2, Samples: 500},
		"arm-c": {Mean: 0.90, Variance: 0.2, Samples: 500},
	}}})
	if learned.Source != "bandit" || string(learned.Value) != `"C"` {
		t.Fatalf("the learned model's best arm serves: got %s from %q", learned.Value, learned.Source)
	}
	if len(learned.Reasons) != len(cold.Reasons)+1 {
		t.Fatalf("a learned model adds exactly one reason line: cold %q, learned %q", cold.Reasons, learned.Reasons)
	}
	if got := learned.Reasons[len(learned.Reasons)-2]; got != `bandit "homepage-hero" read learned model "2026-10-17"` {
		t.Errorf("the model is named just before the match line; got %q", got)
	}
}
