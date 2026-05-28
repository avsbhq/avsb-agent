package evaluator

import (
	"encoding/json"
	"testing"
)

func parseCtx(t *testing.T, m map[string]interface{}) EvalContext {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var ctx EvalContext
	if err := json.Unmarshal(b, &ctx); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return ctx
}

func TestSingleContextBucketingKey(t *testing.T) {
	ctx := parseCtx(t, map[string]interface{}{
		"kind": "user",
		"key":  "u_42",
	})
	if got := BucketingKey(ctx, "user"); got != "u_42" {
		t.Fatalf("expected u_42, got %q", got)
	}
}

func TestMultiContextLookup(t *testing.T) {
	ctx := parseCtx(t, map[string]interface{}{
		"kind": "multi",
		"user": map[string]interface{}{
			"kind": "user",
			"key":  "u_1",
		},
		"organization": map[string]interface{}{
			"kind": "organization",
			"key":  "o_99",
			"tier": "enterprise",
		},
	})
	if !IsMultiContext(ctx) {
		t.Fatal("expected multi-context")
	}
	if got := BucketingKey(ctx, "organization"); got != "o_99" {
		t.Fatalf("expected o_99, got %q", got)
	}
	raw := ResolveAttribute(ctx, "organization", "tier")
	if rawToString(raw) != "enterprise" {
		t.Fatalf("expected enterprise, got %q", string(raw))
	}
}

func TestResolveAttributeUserIdLegacy(t *testing.T) {
	ctx := parseCtx(t, map[string]interface{}{
		"kind": "user",
		"key":  "u_legacy",
	})
	// userId is a special legacy alias for the primary key.
	if got := LegacyAttribute(ctx, "userId"); got != "u_legacy" {
		t.Fatalf("expected u_legacy, got %q", got)
	}
}

func TestLegacyAttributeDottedPath(t *testing.T) {
	ctx := parseCtx(t, map[string]interface{}{
		"kind": "multi",
		"user": map[string]interface{}{"kind": "user", "key": "u_1"},
		"device": map[string]interface{}{
			"kind": "device", "key": "d_42", "os": "ios",
		},
	})
	if got := LegacyAttribute(ctx, "device.os"); got != "ios" {
		t.Fatalf("expected ios, got %q", got)
	}
}
