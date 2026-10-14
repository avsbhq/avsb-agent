package evaluator

import (
	"encoding/json"
	"testing"
)

func mustMarshal(t *testing.T, v interface{}) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func makeCtx(t *testing.T, plan string) EvalContext {
	t.Helper()
	raw, err := json.Marshal(map[string]interface{}{
		"kind": "user",
		"key":  "u_1",
		"plan": plan,
	})
	if err != nil {
		t.Fatalf("ctx: %v", err)
	}
	var m EvalContext
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("ctx unmarshal: %v", err)
	}
	return m
}

func TestEvaluateConditionEquals(t *testing.T) {
	ctx := makeCtx(t, "pro")
	c := &Condition{
		Type:      "CUSTOM_ATTRIBUTE",
		Attribute: "plan",
		Operator:  "equals",
		Value:     mustMarshal(t, "pro"),
	}
	if !EvaluateCondition(c, ctx, AudienceOptions{}) {
		t.Fatal("expected equals(pro)=pro to match")
	}
}

func TestEvaluateConditionInList(t *testing.T) {
	ctx := makeCtx(t, "team")
	c := &Condition{
		Type:      "CUSTOM_ATTRIBUTE",
		Attribute: "plan",
		Operator:  "in_list",
		Value:     mustMarshal(t, []string{"pro", "team"}),
	}
	if !EvaluateCondition(c, ctx, AudienceOptions{}) {
		t.Fatal("expected in_list to match")
	}
}

func TestEvaluateConditionNotExists(t *testing.T) {
	ctx := makeCtx(t, "pro")
	c := &Condition{
		Type:      "CUSTOM_ATTRIBUTE",
		Attribute: "missingAttr",
		Operator:  "not_exists",
		Value:     mustMarshal(t, ""),
	}
	if !EvaluateCondition(c, ctx, AudienceOptions{}) {
		t.Fatal("expected not_exists for missing attribute")
	}
}

func TestEvaluateConditionBrowserAlwaysFalse(t *testing.T) {
	ctx := makeCtx(t, "pro")
	c := &Condition{
		Type:     "DEVICE",
		Operator: "equals",
		Value:    mustMarshal(t, "desktop"),
	}
	if EvaluateCondition(c, ctx, AudienceOptions{}) {
		t.Fatal("browser-only condition must evaluate false in agent")
	}
}

func TestEvaluateAudienceAndOr(t *testing.T) {
	ctx := makeCtx(t, "pro")
	a := &Audience{
		ID: "aud_1",
		Rules: ConditionGroup{
			Logic: "AND",
			Conditions: []json.RawMessage{
				mustMarshal(t, Condition{
					Type: "CUSTOM_ATTRIBUTE", Attribute: "plan", Operator: "equals", Value: mustMarshal(t, "pro"),
				}),
				mustMarshal(t, Condition{
					Type: "CUSTOM_ATTRIBUTE", Attribute: "plan", Operator: "not_equals", Value: mustMarshal(t, "free"),
				}),
			},
		},
	}
	if !EvaluateAudience(a, ctx, AudienceOptions{}) {
		t.Fatal("AND audience should match")
	}
}
