package evaluator

// Parity with @avsbhq/core on the paths the conformance corpus cannot pin by
// value alone (FU-43): the holdout bucketing input, isEnabled on decided
// sources other than "rule", and the named skips of a bandit rule.

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func userCtx(key string) EvalContext {
	return EvalContext{
		"kind": json.RawMessage(`"user"`),
		"key":  json.RawMessage(fmt.Sprintf("%q", key)),
	}
}

func holdoutDatafile(allocation float64) *Datafile {
	df := newDatafile()
	df.Flags[0].Overrides = nil
	df.Holdouts = []Holdout{{
		ID:                     "ho_1",
		Key:                    "q4-holdout",
		TrafficAllocation:      allocation,
		FlagIDs:                []string{"flag_1"},
		HashAttribute:          "user.key",
		DefaultVariationByFlag: map[string]string{"flag_1": "var_on"},
	}}
	return df
}

func TestHoldoutBucketsOnTheReferenceInput(t *testing.T) {
	df := holdoutDatafile(0.5)
	heldOut := 0
	for i := 0; i < 400; i++ {
		key := fmt.Sprintf("visitor-%d", i)
		// The reference: murmurhash3(holdout.key + ":" + bucketingKey) % 10000.
		want := float64(MurmurHash3("q4-holdout:"+key, 0)%10000) < 0.5*10000
		got := Evaluate("checkout-v2", json.RawMessage(`false`), userCtx(key), df, EvaluateOptions{})
		if (got.Source == "holdout") != want {
			t.Fatalf("%s: held out %v, the reference says %v", key, got.Source == "holdout", want)
		}
		if want {
			heldOut++
		}
	}
	// A 50 percent holdout over 400 visitors holds out a real share, so the
	// loop above compared both outcomes, not one.
	if heldOut < 150 || heldOut > 250 {
		t.Fatalf("held out %d of 400 at 50 percent", heldOut)
	}
}

func TestHoldoutWithZeroAllocationIsSwitchedOff(t *testing.T) {
	df := holdoutDatafile(0)
	for i := 0; i < 50; i++ {
		got := Evaluate("checkout-v2", json.RawMessage(`false`), userCtx(fmt.Sprintf("v-%d", i)), df, EvaluateOptions{})
		if got.Source == "holdout" {
			t.Fatalf("a zero-allocation holdout held out %v", got)
		}
	}
}

func TestIsEnabledCountsEveryDecidedSource(t *testing.T) {
	// Full holdout serving a truthy variation: a decision, so isEnabled.
	held := Evaluate("checkout-v2", json.RawMessage(`false`), userCtx("u_1"), holdoutDatafile(1), EvaluateOptions{})
	if held.Source != "holdout" || !held.IsEnabled {
		t.Fatalf("holdout serving true: source %q isEnabled %v, want holdout and true", held.Source, held.IsEnabled)
	}
	// Datafile override serving true.
	over := Evaluate("checkout-v2", json.RawMessage(`false`), userCtx("u_admin"), newDatafile(), EvaluateOptions{})
	if over.Source != "datafileOverride" || !over.IsEnabled {
		t.Fatalf("override serving true: source %q isEnabled %v, want datafileOverride and true", over.Source, over.IsEnabled)
	}
	// Not found is never enabled, whatever the caller's default.
	missing := Evaluate("nope", json.RawMessage(`true`), userCtx("u_1"), newDatafile(), EvaluateOptions{})
	if missing.IsEnabled {
		t.Fatal("a not_found flag answered isEnabled true")
	}
}

func banditDatafile(rule Rule, bandits []Bandit) *Datafile {
	df := newDatafile()
	df.Flags[0].Overrides = nil
	df.Flags[0].Rules = []Rule{rule}
	df.Bandits = bandits
	return df
}

func TestBanditColdStartServesTheLowestActionID(t *testing.T) {
	config := BanditConfig{
		Algorithm: "ucb1",
		Actions: []BanditAction{
			{ID: "b-action", VariationID: "var_off"},
			{ID: "a-action", VariationID: "var_on"},
		},
	}
	df := banditDatafile(Rule{ID: "rule_bandit", Type: "bandit", Enabled: true, Bandit: &config}, nil)
	got := Evaluate("checkout-v2", json.RawMessage(`false`), userCtx("u_1"), df, EvaluateOptions{IncludeReasons: true})
	if got.Source != "bandit" || got.VariationKey == nil || *got.VariationKey != "on" {
		t.Fatalf("got source %q variation %v, want bandit serving a-action (on)", got.Source, got.VariationKey)
	}
	if got.RuleType == nil || *got.RuleType != "bandit" || !got.IsEnabled {
		t.Fatalf("got ruleType %v isEnabled %v", got.RuleType, got.IsEnabled)
	}
}

func TestBanditSkipsAreNamed(t *testing.T) {
	cases := []struct {
		name   string
		rule   Rule
		reason string
	}{
		{
			name:   "unknown shared bandit",
			rule:   Rule{ID: "r1", Type: "bandit", Enabled: true, BanditID: "missing"},
			reason: "resolves to no bandit config",
		},
		{
			name: "unknown algorithm",
			rule: Rule{ID: "r2", Type: "bandit", Enabled: true, Bandit: &BanditConfig{
				Algorithm: "softmax",
				Actions:   []BanditAction{{ID: "a", VariationID: "var_on"}},
			}},
			reason: "unknown bandit algorithm",
		},
		{
			name:   "no actions",
			rule:   Rule{ID: "r3", Type: "bandit", Enabled: true, Bandit: &BanditConfig{Algorithm: "ucb1"}},
			reason: "actions list is empty",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Evaluate("checkout-v2", json.RawMessage(`false`), userCtx("u_1"), banditDatafile(tc.rule, nil), EvaluateOptions{IncludeReasons: true})
			if got.Source != "default" {
				t.Fatalf("source %q, want default after the skip", got.Source)
			}
			if !strings.Contains(strings.Join(got.Reasons, " | "), tc.reason) {
				t.Fatalf("reasons %q do not name %q", got.Reasons, tc.reason)
			}
		})
	}
}

func TestSplitBoundaryRoundsLikeJavaScript(t *testing.T) {
	// Runtime values, so the compiler cannot fold the arithmetic away: JS
	// computes 3 + 0.7988*10000 as exactly 7991, and an FMA-fused Go build
	// computed 7990.999999999999.
	percentages := []float64{0.0003, 0.7988}
	cumulative := 0.0
	for _, p := range percentages {
		cumulative = addSplit(cumulative, p)
	}
	if cumulative != 7991 {
		t.Fatalf("cumulative boundary %v, want 7991 as JavaScript computes it", cumulative)
	}
	if got := fmt.Sprint(addSplit(3, percentages[1])); got != "7991" {
		t.Fatalf("3 + 0.7988*10000 printed %s, want 7991", got)
	}
}
