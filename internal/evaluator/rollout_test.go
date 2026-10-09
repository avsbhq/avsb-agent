package evaluator

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

// Targeted delivery rollouts through the agent (N1-1, production QA
// 2026-10-01).
//
// The agent evaluates flags with its own port of the engine, so it needed the
// same fix as every SDK: a TARGETED_DELIVERY rule with trafficAllocation 0.3
// served 100 percent of its audience. The exact counts below were computed by
// the TypeScript reference (@avsbhq/core 1.6.0) over the same keys, so the
// agent and every SDK put the same visitors inside a rollout.

const (
	rolloutFlag = "rollout_feature"
	rolloutRule = "rule_rollout"
)

// rolloutRuleJSON builds one targeted_delivery rule. allocation is a JSON
// literal: "0.3", "1" or "null".
func rolloutRuleJSON(id, allocation, variationID string) string {
	return fmt.Sprintf(`{"id":%q,"type":"targeted_delivery","enabled":true,"audienceIds":[],`+
		`"hashAttribute":"user.key","trafficAllocation":%s,`+
		`"variations":[{"variationId":%q,"percentage":1}]}`, id, allocation, variationID)
}

func rolloutDF(t *testing.T, rules, audiences string) *Datafile {
	t.Helper()
	raw := `{"version":2,"flags":[{"id":"flag_rollout","key":"rollout_feature","type":"boolean",` +
		`"enabled":true,"defaultVariationId":"var_off","variations":[` +
		`{"id":"var_off","key":"off","value":false},{"id":"var_on","key":"on","value":true},` +
		`{"id":"var_fallback","key":"fallback","value":true}],` +
		`"overrides":[],"rules":[` + rules + `]}],"audiences":[` + audiences + `]}`
	var df Datafile
	if err := json.Unmarshal([]byte(raw), &df); err != nil {
		t.Fatalf("parse rollout datafile: %v", err)
	}
	return &df
}

func rolloutEval(t *testing.T, df *Datafile, ctx EvalContext, reasons bool) Flag {
	t.Helper()
	return Evaluate(rolloutFlag, json.RawMessage(`false`), ctx, df, EvaluateOptions{IncludeReasons: reasons})
}

func rolloutServedRule(f Flag) string {
	if f.RuleID == nil {
		return ""
	}
	return *f.RuleID
}

func rolloutServed(t *testing.T, df *Datafile, count int) int {
	t.Helper()
	served := 0
	for i := 0; i < count; i++ {
		if rolloutServedRule(rolloutEval(t, df, mkCtx(t, fmt.Sprintf("user-%d", i)), false)) == rolloutRule {
			served++
		}
	}
	return served
}

func rolloutBucketOf(key string) uint32 {
	return MurmurHash3(key+rolloutFlag+"__"+rolloutRule, 0) % 10000
}

func rolloutKeyFor(t *testing.T, bucket uint32, prefix string) string {
	t.Helper()
	for i := 0; i < 200000; i++ {
		candidate := fmt.Sprintf("%s-%d", prefix, i)
		if rolloutBucketOf(candidate) == bucket {
			return candidate
		}
	}
	t.Fatalf("no key hashed to allocation bucket %d", bucket)
	return ""
}

func TestRolloutServesTheReferenceShares(t *testing.T) {
	want := map[string]int{"0.05": 536, "0.3": 2984, "0.5": 4939}
	for allocation, served := range want {
		df := rolloutDF(t, rolloutRuleJSON(rolloutRule, allocation, "var_on"), "")
		if got := rolloutServed(t, df, 10000); got != served {
			t.Errorf("allocation %s served %d of 10000, want %d (the reference count)", allocation, got, served)
		}
	}
}

func TestRolloutNullAndFullServeEveryoneAndZeroServesNoOne(t *testing.T) {
	cases := map[string]int{"null": 2000, "1": 2000, "0": 0}
	for allocation, served := range cases {
		df := rolloutDF(t, rolloutRuleJSON(rolloutRule, allocation, "var_on"), "")
		if got := rolloutServed(t, df, 2000); got != served {
			t.Errorf("allocation %s served %d of 2000, want %d", allocation, got, served)
		}
	}
}

func TestRolloutMembershipMatchesTheAbTestHash(t *testing.T) {
	asTargeted := rolloutDF(t, rolloutRuleJSON(rolloutRule, "0.3", "var_on"), "")
	abRule := `{"id":"rule_rollout","type":"ab_test","enabled":true,"audienceIds":[],` +
		`"hashAttribute":"user.key","trafficAllocation":0.3,` +
		`"variations":[{"variationId":"var_on","percentage":1}]}`
	asAbTest := rolloutDF(t, abRule, "")
	for i := 0; i < 2000; i++ {
		key := fmt.Sprintf("user-%d", i)
		inRollout := rolloutBucketOf(key) < 3000
		if got := rolloutServedRule(rolloutEval(t, asTargeted, mkCtx(t, key), false)) == rolloutRule; got != inRollout {
			t.Fatalf("targeted delivery: %s served=%v, want %v", key, got, inRollout)
		}
		if got := rolloutServedRule(rolloutEval(t, asAbTest, mkCtx(t, key), false)) == rolloutRule; got != inRollout {
			t.Fatalf("ab_test: %s served=%v, want %v", key, got, inRollout)
		}
	}
}

func TestRolloutThresholdIsTheRawFloat(t *testing.T) {
	df := rolloutDF(t, rolloutRuleJSON(rolloutRule, "0.12345", "var_on"), "")
	inside := rolloutKeyFor(t, 1234, "td-in")
	outside := rolloutKeyFor(t, 1235, "td-out")
	if inside != "td-in-3679" || outside != "td-out-19194" {
		t.Fatalf("searched keys %q and %q, want the reference's td-in-3679 and td-out-19194", inside, outside)
	}
	if got := rolloutServedRule(rolloutEval(t, df, mkCtx(t, inside), false)); got != rolloutRule {
		t.Fatalf("bucket 1234 against 1234.5 served %q, want %q", got, rolloutRule)
	}

	result := rolloutEval(t, df, mkCtx(t, outside), true)
	if result.Source != "default" {
		t.Fatalf("bucket 1235: source %q, want default", result.Source)
	}
	want := []string{
		`rule "rule_rollout" excluded by traffic allocation`,
		"no rules matched, returning default variation",
	}
	if !reflect.DeepEqual(result.Reasons, want) {
		t.Fatalf("reasons:\n got %q\nwant %q", result.Reasons, want)
	}
}

func TestRolloutExcludedVisitorFallsThroughToTheNextRule(t *testing.T) {
	rules := rolloutRuleJSON(rolloutRule, "0.3", "var_on") + "," + rolloutRuleJSON("rule_everyone", "null", "var_fallback")
	df := rolloutDF(t, rules, "")

	result := rolloutEval(t, df, mkCtx(t, rolloutKeyFor(t, 9000, "td-next")), false)
	if rolloutServedRule(result) != "rule_everyone" {
		t.Fatalf("rule %q, want rule_everyone", rolloutServedRule(result))
	}
	if result.VariationKey == nil || *result.VariationKey != "fallback" {
		t.Fatalf("variationKey %v, want fallback", result.VariationKey)
	}
}

func TestRolloutAudienceMissStillSkipsFirst(t *testing.T) {
	paid := `{"id":"aud_paid","rules":{"id":"g_root","logic":"AND","conditions":[` +
		`{"id":"c_plan","type":"CUSTOM_ATTRIBUTE","attribute":"plan","operator":"equals",` +
		`"value":"paid","contextKind":"user"}]}}`
	rule := `{"id":"rule_rollout","type":"targeted_delivery","enabled":true,"audienceIds":["aud_paid"],` +
		`"hashAttribute":"user.key","trafficAllocation":1,` +
		`"variations":[{"variationId":"var_on","percentage":1}]}`
	df := rolloutDF(t, rule, paid)

	var ctx EvalContext
	if err := json.Unmarshal([]byte(`{"kind":"user","key":"free-user","plan":"free"}`), &ctx); err != nil {
		t.Fatal(err)
	}
	result := rolloutEval(t, df, ctx, true)
	if result.Source != "default" {
		t.Fatalf("source %q, want default", result.Source)
	}
	if len(result.Reasons) == 0 || result.Reasons[0] != `rule "rule_rollout" skipped (audience not matched)` {
		t.Fatalf("first reason %q, want the audience miss", result.Reasons)
	}
}

func TestRolloutTargetedDeliveryFiresNoExposure(t *testing.T) {
	df := rolloutDF(t, rolloutRuleJSON(rolloutRule, "0.3", "var_on"), "")
	exposures := 0
	result := Evaluate(rolloutFlag, json.RawMessage(`false`), mkCtx(t, rolloutKeyFor(t, 10, "td-expo")), df,
		EvaluateOptions{OnExposure: func(ExposureEvent) { exposures++ }})
	if result.RuleType == nil || *result.RuleType != "targeted_delivery" {
		t.Fatalf("ruleType %v, want targeted_delivery", result.RuleType)
	}
	if exposures != 0 {
		t.Fatalf("targeted delivery fired %d exposures, want none", exposures)
	}
}
