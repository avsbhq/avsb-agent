package evaluator

import (
	"encoding/json"
	"testing"
)

func ptrFloat(v float64) *float64 { return &v }

func newDatafile() *Datafile {
	return &Datafile{
		Version:         2,
		ProjectType:     "FEATURE_FLAG",
		SDKKey:          "test_key",
		EnvironmentKey:  "test",
		PublishedAt:     "2026-01-01T00:00:00Z",
		CollectEndpoint: "https://collect.example/v1",
		Flags: []FlagEntry{
			{
				ID:                 "flag_1",
				Key:                "checkout-v2",
				Type:               "boolean",
				Enabled:            true,
				DefaultVariationID: "var_off",
				Variations: []Variation{
					{ID: "var_off", Key: "off", Value: json.RawMessage(`false`)},
					{ID: "var_on", Key: "on", Value: json.RawMessage(`true`)},
				},
				Overrides: []Override{
					{UserID: "u_admin", VariationID: "var_on"},
				},
				Rules: []Rule{
					{
						ID:                "rule_ab",
						Type:              "ab_test",
						Enabled:           true,
						HashAttribute:     "userId",
						TrafficAllocation: ptrFloat(1.0),
						Variations: []RuleVariation{
							{VariationID: "var_off", Percentage: 0.5},
							{VariationID: "var_on", Percentage: 0.5},
						},
					},
				},
			},
			{
				ID:                 "flag_disabled",
				Key:                "disabled-flag",
				Type:               "boolean",
				Enabled:            false,
				DefaultVariationID: "var_x",
				Variations: []Variation{
					{ID: "var_x", Key: "x", Value: json.RawMessage(`"x"`)},
				},
			},
		},
	}
}

func mkCtx(t *testing.T, userID string) EvalContext {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"kind": "user", "key": userID})
	var ctx EvalContext
	if err := json.Unmarshal(b, &ctx); err != nil {
		t.Fatal(err)
	}
	return ctx
}

func TestEvaluateNotFound(t *testing.T) {
	df := newDatafile()
	out := Evaluate("missing", json.RawMessage(`null`), mkCtx(t, "u1"), df, EvaluateOptions{IncludeReasons: true})
	if out.Source != "not_found" {
		t.Fatalf("expected not_found, got %s", out.Source)
	}
	if out.Exists {
		t.Fatal("not_found should have Exists=false")
	}
}

func TestEvaluateDisabled(t *testing.T) {
	df := newDatafile()
	out := Evaluate("disabled-flag", json.RawMessage(`null`), mkCtx(t, "u1"), df, EvaluateOptions{})
	if out.Source != "disabled" {
		t.Fatalf("expected disabled, got %s", out.Source)
	}
}

func TestEvaluateDatafileOverride(t *testing.T) {
	df := newDatafile()
	out := Evaluate("checkout-v2", json.RawMessage(`false`), mkCtx(t, "u_admin"), df, EvaluateOptions{})
	if out.Source != "datafileOverride" {
		t.Fatalf("expected datafileOverride, got %s", out.Source)
	}
	if out.VariationKey == nil || *out.VariationKey != "on" {
		t.Fatalf("expected variation 'on', got %v", out.VariationKey)
	}
}

func TestEvaluateABTestBucketStable(t *testing.T) {
	df := newDatafile()
	a := Evaluate("checkout-v2", json.RawMessage(`false`), mkCtx(t, "stable_user"), df, EvaluateOptions{})
	b := Evaluate("checkout-v2", json.RawMessage(`false`), mkCtx(t, "stable_user"), df, EvaluateOptions{})
	if a.Source != "rule" || b.Source != "rule" {
		t.Fatalf("expected rule source, got %s/%s", a.Source, b.Source)
	}
	if a.VariationKey == nil || b.VariationKey == nil {
		t.Fatal("expected variation keys on rule match")
	}
	if *a.VariationKey != *b.VariationKey {
		t.Fatalf("ab_test bucketing not stable: %s vs %s", *a.VariationKey, *b.VariationKey)
	}
}

func TestEvaluateRuntimeOverride(t *testing.T) {
	df := newDatafile()
	opts := EvaluateOptions{RuntimeOverrides: map[string]string{"checkout-v2": "on"}}
	out := Evaluate("checkout-v2", json.RawMessage(`false`), mkCtx(t, "anyone"), df, opts)
	if out.Source != "runtimeOverride" {
		t.Fatalf("expected runtimeOverride, got %s", out.Source)
	}
}

func TestEvaluateDefaultFallback(t *testing.T) {
	df := newDatafile()
	// Disable the only rule so we fall through to default.
	df.Flags[0].Rules[0].Enabled = false
	out := Evaluate("checkout-v2", json.RawMessage(`false`), mkCtx(t, "u_xyz"), df, EvaluateOptions{})
	if out.Source != "default" {
		t.Fatalf("expected default, got %s", out.Source)
	}
	if out.VariationKey == nil || *out.VariationKey != "off" {
		t.Fatalf("expected default variation 'off', got %v", out.VariationKey)
	}
}
