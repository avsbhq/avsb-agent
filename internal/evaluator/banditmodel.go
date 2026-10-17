package evaluator

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Learned bandit models (FD-38).
//
// Models are learned, not published in the datafile, so an operator or a
// sidecar pushes them to the agent (PUT /v1/bandits/{key}/model, or the
// AVSB_BANDIT_MODELS_FILE seed) and the agent's model store hands them to the
// evaluator through EvaluateOptions.BanditModels. The shapes below are the JSON
// shapes of packages/avsb-go/core's BanditModel and BanditPerActionStats, so a
// model trained for the Go SDK loads into the agent unchanged.

// BanditActionStats is the reward statistics for one arm.
type BanditActionStats struct {
	// Mean is the observed reward mean.
	Mean float64 `json:"mean"`
	// Variance is the observed reward variance.
	Variance float64 `json:"variance"`
	// Samples is the observation count. Zero means unseen (cold start).
	Samples int `json:"samples"`
}

// BanditModel is the learned reward model for one bandit.
type BanditModel struct {
	// Version identifies the trained model; it is named in the decision's
	// reasons.
	Version string `json:"version"`
	// Algorithm is the algorithm the model was trained for. Informational:
	// the datafile's bandit config decides which algorithm runs.
	Algorithm string `json:"algorithm,omitempty"`
	// PerAction is the top-level per-arm statistics, keyed by action id. An
	// arm with no entry reads the cold-start defaults.
	PerAction map[string]BanditActionStats `json:"perAction"`
	// ContextualModels are per-context-bucket overrides of PerAction, keyed
	// by the bucket string deriveContextBucket builds ("device=mobile;tier=pro").
	ContextualModels map[string]map[string]BanditActionStats `json:"contextualModels,omitempty"`
}

// BanditModelSource supplies the learned model for a bandit key, or nil when
// there is none. The evaluator only reads the returned model and never keeps
// it past the decision.
type BanditModelSource interface {
	GetModel(banditKey string) *BanditModel
}

// learnedBanditStats looks up the bandit's learned model and picks the
// statistics its decision reads. The reason names the model (and the context
// bucket, when one matched) for the decision trail; it is "" for the
// cold-start model, so a decision without a model keeps exactly the reasons
// it always had.
func learnedBanditStats(
	source BanditModelSource,
	banditKey string,
	config BanditConfig,
	ctx EvalContext,
) (map[string]BanditActionStats, string) {
	if source == nil {
		return nil, ""
	}
	model := source.GetModel(banditKey)
	if model == nil {
		return nil, ""
	}
	perAction, bucket := perActionStats(model, config, ctx)
	if bucket != "" {
		return perAction, fmt.Sprintf("bandit %q read learned model %q for context bucket %q", banditKey, model.Version, bucket)
	}
	return perAction, fmt.Sprintf("bandit %q read learned model %q", banditKey, model.Version)
}

// perActionStats picks the statistics a bandit decision reads: the model's
// contextual map for this context's bucket when the model declares one, else
// its top-level map, else none, which is the cold-start model. It also returns
// the bucket it used, or "" for the top-level map.
func perActionStats(model *BanditModel, config BanditConfig, ctx EvalContext) (map[string]BanditActionStats, string) {
	if model == nil {
		return nil, ""
	}
	if len(model.ContextualModels) > 0 {
		if bucket := deriveContextBucket(config, ctx); bucket != "" {
			if contextual, ok := model.ContextualModels[bucket]; ok {
				return contextual, bucket
			}
		}
	}
	return model.PerAction, ""
}

// deriveContextBucket is the contextual-model key for a context: every
// attribute name the config's actions declare in contextAttributes, sorted,
// each joined to the context's value as name=value, the pairs joined by ";".
// "" when no action declares any, which means the top-level map. Port of
// deriveContextBucket in packages/avsb-core/src/bandits.ts.
func deriveContextBucket(config BanditConfig, ctx EvalContext) string {
	seen := map[string]struct{}{}
	names := []string{}
	for _, action := range config.Actions {
		for name := range action.ContextAttributes {
			if _, dup := seen[name]; dup {
				continue
			}
			seen[name] = struct{}{}
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	// JavaScript's default sort compares UTF-16 code units; sorting by UTF-8
	// bytes would order some non-ASCII names differently.
	sort.Slice(names, func(i, j int) bool { return lessUTF16(names[i], names[j]) })
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, name+"="+resolveContextAttribute(ctx, name))
	}
	return strings.Join(parts, ";")
}

// resolveContextAttribute reads a dotted attribute path off the raw context,
// so "organization.tier" resolves inside the organization sub-context of a
// multi-context. A string reads as itself and a number the way JavaScript's
// String(number) prints it; anything else, or a path that does not resolve,
// reads as "". Port of resolveContextAttribute in
// packages/avsb-core/src/bandits.ts. (The reference would also index into an
// array by a numeric segment; no contextual bandit addresses one.)
func resolveContextAttribute(ctx EvalContext, path string) string {
	object := map[string]json.RawMessage(ctx)
	segments := strings.Split(path, ".")
	for i, segment := range segments {
		raw, ok := object[segment]
		if !ok {
			return ""
		}
		if i < len(segments)-1 {
			if object, ok = jsonObject(raw); !ok {
				return ""
			}
			continue
		}
		switch jsonKind(raw) {
		case "string":
			value, _ := jsonStringValue(raw)
			return value
		case "number":
			if n, ok := jsonNumber(raw); ok {
				return jsNumberString(n)
			}
		}
	}
	return ""
}

// jsMaxPlainExponent is the largest decimal exponent JavaScript's
// Number.prototype.toString still prints without exponent notation.
const jsMaxPlainExponent = 21

// jsMinPlainExponent is the smallest one: 0.000001 prints in full, 1e-7 does
// not.
const jsMinPlainExponent = -6

// jsNumberString prints a finite number the way JavaScript's String(number)
// does (ECMAScript Number::toString): the shortest digits that round-trip,
// in plain notation for exponents in (-7, 21] and exponent notation outside.
func jsNumberString(n float64) string {
	switch {
	case n == 0:
		return "0" // also negative zero
	case math.IsNaN(n):
		return "NaN"
	case math.IsInf(n, 1):
		return "Infinity"
	case math.IsInf(n, -1):
		return "-Infinity"
	}
	sign := ""
	if n < 0 {
		sign = "-"
		n = -n
	}
	mantissa, exponentText, _ := strings.Cut(strconv.FormatFloat(n, 'e', -1, 64), "e")
	digits := strings.Replace(mantissa, ".", "", 1)
	exponent, _ := strconv.Atoi(exponentText)
	k := len(digits)
	// The value is 0.<digits> times 10^point.
	point := exponent + 1
	switch {
	case k <= point && point <= jsMaxPlainExponent:
		return sign + digits + strings.Repeat("0", point-k)
	case 0 < point && point <= jsMaxPlainExponent:
		return sign + digits[:point] + "." + digits[point:]
	case jsMinPlainExponent < point && point <= 0:
		return sign + "0." + strings.Repeat("0", -point) + digits
	}
	exponentSign := "+"
	if exponent < 0 {
		exponentSign = "-"
		exponent = -exponent
	}
	if k == 1 {
		return sign + digits + "e" + exponentSign + strconv.Itoa(exponent)
	}
	return sign + digits[:1] + "." + digits[1:] + "e" + exponentSign + strconv.Itoa(exponent)
}

// lessUTF16 orders two strings by UTF-16 code units, as JavaScript does.
func lessUTF16(a, b string) bool {
	ua := utf16.Encode([]rune(a))
	ub := utf16.Encode([]rune(b))
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			return ua[i] < ub[i]
		}
	}
	return len(ua) < len(ub)
}
