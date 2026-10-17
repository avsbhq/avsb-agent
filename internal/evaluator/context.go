package evaluator

import (
	"encoding/json"
	"strings"
)

// reservedContextKeys mirrors the TS set of keys excluded from attribute
// lookup so we never collapse identity fields into targeting attributes.
var reservedContextKeys = map[string]struct{}{
	"kind":  {},
	"key":   {},
	"name":  {},
	"_meta": {},
}

// SingleContext is the parsed form of one kind:key:attrs envelope.
// We keep raw JSON for opaque attribute values so consumers can compare
// arbitrary scalars without a typed schema.
type SingleContext struct {
	Kind       string
	Key        string
	Name       string
	Attributes map[string]json.RawMessage
}

// IsMultiContext reports whether ctx is a multi-context wrapper.
func IsMultiContext(ctx EvalContext) bool {
	raw, ok := ctx["kind"]
	if !ok {
		return false
	}
	var kind string
	if err := json.Unmarshal(raw, &kind); err != nil {
		return false
	}
	return kind == "multi"
}

// ParseSingle reads a SingleContext from raw context kind→value bytes.
// Returns nil when the bytes do not decode into a SingleContext shape.
func ParseSingle(raw json.RawMessage) *SingleContext {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	sc := &SingleContext{Attributes: map[string]json.RawMessage{}}
	if v, ok := m["kind"]; ok {
		_ = json.Unmarshal(v, &sc.Kind)
	}
	if v, ok := m["key"]; ok {
		_ = json.Unmarshal(v, &sc.Key)
	}
	if v, ok := m["name"]; ok {
		_ = json.Unmarshal(v, &sc.Name)
	}
	for k, v := range m {
		if _, reserved := reservedContextKeys[k]; reserved {
			continue
		}
		sc.Attributes[k] = v
	}
	return sc
}

// AsSingle interprets the whole EvalContext as a single-context object.
func (ctx EvalContext) AsSingle() *SingleContext {
	b, err := json.Marshal(ctx)
	if err != nil {
		return nil
	}
	return ParseSingle(b)
}

// ContextByKind returns the sub-context for the supplied kind. For a
// single-context object, returns the receiver when kinds match. For a
// multi-context, dereferences the sibling sub-context.
func ContextByKind(ctx EvalContext, kind string) *SingleContext {
	if IsMultiContext(ctx) {
		raw, ok := ctx[kind]
		if !ok {
			return nil
		}
		sub := ParseSingle(raw)
		if sub == nil || sub.Kind != kind {
			return nil
		}
		return sub
	}
	single := ctx.AsSingle()
	if single == nil || single.Kind != kind {
		return nil
	}
	return single
}

// BucketingKey returns the canonical bucketing identifier for the given
// kind, defaulting to "user". Empty string when no key is available so
// downstream hashing receives a stable sentinel.
func BucketingKey(ctx EvalContext, kind string) string {
	if kind == "" {
		kind = "user"
	}
	sub := ContextByKind(ctx, kind)
	if sub == nil {
		return ""
	}
	return sub.Key
}

// ResolveAttribute looks up a (contextKind, attribute) pair from the
// supplied context. Mirrors the TS resolveAttribute behaviour, including
// the legacy fallback to a flat attribute bag and the special-case
// surfacing of `userId` from the primary single context.
func ResolveAttribute(ctx EvalContext, contextKind, attribute string) json.RawMessage {
	if contextKind != "" {
		sub := ContextByKind(ctx, contextKind)
		if sub == nil {
			return nil
		}
		return readSubAttribute(sub, attribute)
	}
	var primary *SingleContext
	if IsMultiContext(ctx) {
		primary = ContextByKind(ctx, "user")
	} else {
		primary = ctx.AsSingle()
	}
	if primary == nil {
		return nil
	}
	if attribute == "userId" {
		return jsonString(primary.Key)
	}
	return readSubAttribute(primary, attribute)
}

func readSubAttribute(sub *SingleContext, attribute string) json.RawMessage {
	if attribute == "key" {
		return jsonString(sub.Key)
	}
	if attribute == "name" {
		return jsonString(sub.Name)
	}
	if _, reserved := reservedContextKeys[attribute]; reserved {
		return nil
	}
	v, ok := sub.Attributes[attribute]
	if !ok {
		return nil
	}
	return v
}

// LegacyAttribute returns the value at attribute path for either kinded
// or legacy single-bag contexts. Used by the evaluator's hashAttribute
// resolution.
//
// hashAttribute may be a dotted path like "organization.key" or a bare
// "userId"; this helper normalises both shapes.
func LegacyAttribute(ctx EvalContext, attribute string) string {
	if attribute == "" {
		attribute = "userId"
	}
	parts := strings.SplitN(attribute, ".", 2)
	if len(parts) == 2 {
		raw := ResolveAttribute(ctx, parts[0], parts[1])
		return rawToString(raw)
	}
	raw := ResolveAttribute(ctx, "", attribute)
	if raw == nil {
		// Fall back to flat bag — legacy single-context.
		single := ctx.AsSingle()
		if single == nil {
			return ""
		}
		if v, ok := single.Attributes[attribute]; ok {
			return rawToString(v)
		}
		return ""
	}
	return rawToString(raw)
}

func jsonString(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

func rawToString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	// Unwrap JSON string literals; otherwise return raw bytes as text.
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return s
		}
	}
	return string(raw)
}
