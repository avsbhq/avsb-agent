package evaluator

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// AudienceOptions carries the datafile-level facts an audience needs.
type AudienceOptions struct {
	// CurrencyExponent is the project's money exponent, from the datafile.
	// Commerce money conditions carry minor units and convert with it. nil
	// means the default of 2.
	CurrencyExponent *int
}

// EvaluateAudience returns true when the supplied context satisfies the
// audience condition tree. Mirrors the TS audience evaluator semantics
// including the "empty audience matches everyone" rule.
func EvaluateAudience(a *Audience, ctx EvalContext, opts AudienceOptions) bool {
	if a == nil {
		return true
	}
	return evaluateGroup(&a.Rules, ctx, opts)
}

func evaluateGroup(g *ConditionGroup, ctx EvalContext, opts AudienceOptions) bool {
	if g == nil || len(g.Conditions) == 0 {
		return true
	}
	if g.Logic == "AND" {
		for _, child := range g.Conditions {
			if !evaluateChild(child, ctx, opts) {
				return false
			}
		}
		return true
	}
	// OR (and default).
	for _, child := range g.Conditions {
		if evaluateChild(child, ctx, opts) {
			return true
		}
	}
	return false
}

func evaluateChild(raw json.RawMessage, ctx EvalContext, opts AudienceOptions) bool {
	if isConditionGroup(raw) {
		var g ConditionGroup
		if err := json.Unmarshal(raw, &g); err != nil {
			return false
		}
		return evaluateGroup(&g, ctx, opts)
	}
	var c Condition
	if err := json.Unmarshal(raw, &c); err != nil {
		return false
	}
	return EvaluateCondition(&c, ctx, opts)
}

// isConditionGroup mirrors the TS `isConditionGroup` predicate:
// `'logic' in item && 'conditions' in item`. We probe for both
// fields being present in the JSON object — empty arrays are still
// considered groups, matching the TS `in` operator semantics.
func isConditionGroup(raw json.RawMessage) bool {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return false
	}
	_, hasLogic := probe["logic"]
	_, hasConditions := probe["conditions"]
	return hasLogic && hasConditions
}

// EvaluateCondition dispatches one leaf condition. Browser-detected
// condition types (device/browser/platform/language/cookie/query_param)
// always evaluate to false because the agent runs server-side; matches
// the TS "isBrowser" gate behaviour for non-browser environments.
func EvaluateCondition(c *Condition, ctx EvalContext, opts AudienceOptions) bool {
	switch c.Type {
	case "CUSTOM_ATTRIBUTE":
		return evalCustomAttribute(c, ctx)
	case "CART_VALUE", "PRODUCTS_VIEWED", "PURCHASE_HISTORY":
		return evaluateCommerceCondition(c, func(attribute string) json.RawMessage {
			return ResolveAttribute(ctx, c.ContextKind, attribute)
		}, opts.CurrencyExponent)
	case "DEVICE", "BROWSER", "PLATFORM", "LANGUAGE", "COOKIE", "QUERY_PARAM":
		// Server-side: no browser context available, mirror TS isBrowser==false branch.
		return false
	default:
		return false
	}
}

func evalCustomAttribute(c *Condition, ctx EvalContext) bool {
	if c.Attribute == "" {
		return false
	}

	// Match TS "missing kind is a hard no-match" gate.
	if c.ContextKind != "" {
		if ContextByKind(ctx, c.ContextKind) == nil {
			return false
		}
	}

	actualRaw := ResolveAttribute(ctx, c.ContextKind, c.Attribute)
	expected := firstStringValue(c.Value)

	// The alias spellings (is, is_not, does_not_contain, does_not_exist) are
	// what the dashboard's audience builder writes for the device and browser
	// families, and they reach CUSTOM_ATTRIBUTE conditions too. Before the
	// agent handled them, an audience saved with "is" matched nobody here
	// while every SDK matched it.
	switch c.Operator {
	case "exists":
		return actualRaw != nil && !isJSONNull(actualRaw)
	case "not_exists", "does_not_exist":
		return actualRaw == nil || isJSONNull(actualRaw)
	}

	// Version operators read the raw JSON too: a number converts the way
	// JavaScript's String(n) prints it, and any other type is no match
	// (semver.go). An agent that predates them reaches the default branch.
	if isSemverOperator(c.Operator) {
		return evalSemverOperator(c.Operator, actualRaw, c.Value)
	}

	actual := rawToString(actualRaw)

	switch c.Operator {
	case "equals", "is":
		return actual == expected
	case "not_equals", "is_not":
		return actual != expected
	case "contains":
		return strings.Contains(strings.ToLower(actual), strings.ToLower(expected))
	case "not_contains", "does_not_contain":
		return !strings.Contains(strings.ToLower(actual), strings.ToLower(expected))
	case "starts_with":
		return strings.HasPrefix(strings.ToLower(actual), strings.ToLower(expected))
	case "ends_with":
		return strings.HasSuffix(strings.ToLower(actual), strings.ToLower(expected))
	case "regex":
		re, err := regexp.Compile("(?i)" + expected)
		if err != nil {
			return false
		}
		return re.MatchString(actual)
	case "greater_than":
		return numericCompare(actual, expected, func(a, b float64) bool { return a > b })
	case "less_than":
		return numericCompare(actual, expected, func(a, b float64) bool { return a < b })
	case "gte":
		return numericCompare(actual, expected, func(a, b float64) bool { return a >= b })
	case "lte":
		return numericCompare(actual, expected, func(a, b float64) bool { return a <= b })
	case "in_list":
		for _, v := range listValues(c.Value) {
			if actual == v {
				return true
			}
		}
		return false
	case "not_in_list":
		for _, v := range listValues(c.Value) {
			if actual == v {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// firstStringValue mirrors TS `Array.isArray(value) ? value[0] : value`
// behaviour for picking a single comparison target out of the Condition.
func firstStringValue(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	if raw[0] == '[' {
		var arr []string
		if err := json.Unmarshal(raw, &arr); err == nil && len(arr) > 0 {
			return arr[0]
		}
		var anyArr []json.RawMessage
		if err := json.Unmarshal(raw, &anyArr); err == nil && len(anyArr) > 0 {
			return rawToString(anyArr[0])
		}
		return ""
	}
	return rawToString(raw)
}

func listValues(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	if raw[0] == '[' {
		var arr []json.RawMessage
		if err := json.Unmarshal(raw, &arr); err != nil {
			return nil
		}
		out := make([]string, 0, len(arr))
		for _, v := range arr {
			out = append(out, rawToString(v))
		}
		return out
	}
	return []string{rawToString(raw)}
}

func numericCompare(actual, expected string, cmp func(a, b float64) bool) bool {
	a, err := strconv.ParseFloat(strings.TrimSpace(actual), 64)
	if err != nil {
		return false
	}
	b, err := strconv.ParseFloat(strings.TrimSpace(expected), 64)
	if err != nil {
		return false
	}
	return cmp(a, b)
}

func isJSONNull(raw json.RawMessage) bool {
	return string(raw) == "null"
}
