package evaluator

import (
	"encoding/json"
	"fmt"
	"time"
)

// EvaluateOptions controls evaluator behaviour for one decision.
type EvaluateOptions struct {
	// IncludeReasons turns the audit trail in Flag.Reasons on/off. Off
	// matches the per-call DISABLE behaviour from §2.11.
	IncludeReasons bool
	// OverrideKey is an optional runtime user override (set via the
	// /v1/override endpoints). Empty string means no override.
	OverrideKey string
	// RuntimeOverrides map flagKey → variationKey for global runtime
	// overrides shared across users.
	RuntimeOverrides map[string]string
	// UserOverrides map userId → flagKey → variationKey for runtime
	// user-scoped overrides.
	UserOverrides map[string]map[string]string
	// OnExposure receives an ExposureEvent when an ab_test rule
	// allocates a user to a variation. Optional.
	OnExposure func(ExposureEvent)
	// BanditModels supplies learned bandit models (FD-38). Nil, or no model
	// for a bandit, means the cold-start model, exactly as before.
	BanditModels BanditModelSource
}

// Evaluate computes the flag decision for one (flag, context) pair.
// Mirrors the TS evaluator at packages/avsb-core/src/evaluate.ts.
//
// The decision pipeline:
//  1. flag exists?               → not_found
//  2. flag enabled?              → disabled (serve default variation)
//  3. runtime user override?     → runtimeOverride
//  4. runtime global override?   → runtimeOverride
//  5. datafile-declared override → datafileOverride
//  6. holdout participation?     → holdout
//  7. rule iteration             → targeted_delivery | ab_test (rule) | bandit
//  8. fallback default variation → default
func Evaluate(
	flagKey string,
	defaultValue json.RawMessage,
	ctx EvalContext,
	df *Datafile,
	opts EvaluateOptions,
) Flag {
	start := time.Now()
	reasons := []string{}
	addReason := func(format string, args ...interface{}) {
		if !opts.IncludeReasons {
			return
		}
		reasons = append(reasons, fmt.Sprintf(format, args...))
	}

	out := func(f Flag) Flag {
		f.FlagKey = flagKey
		if opts.IncludeReasons {
			f.Reasons = reasons
		} else {
			f.Reasons = []string{}
		}
		f.EvaluatedAt = time.Now().UnixMilli()
		f.DurationMicros = time.Since(start).Microseconds()
		f.Exists = f.Source != "not_found"
		// The six "a real decision was made" sources, as @avsbhq/core's
		// createFlag counts them. This used to be "rule" only, so a holdout,
		// a bandit or an override answered isEnabled=false through the
		// agent and true through every SDK.
		_, decided := decidedSources[f.Source]
		f.IsEnabled = decided && isTruthy(f.Value)
		if len(f.Value) == 0 {
			f.Value = defaultValue
		}
		return f
	}

	// 1. FIND FLAG.
	flag := findFlag(df, flagKey)
	if flag == nil {
		addReason("flag %q not found in datafile", flagKey)
		return out(Flag{Value: defaultValue, Source: "not_found"})
	}

	// 2. CHECK ENABLED.
	if !flag.Enabled {
		addReason("flag %q is disabled, returning default variation", flagKey)
		dv := variationByID(flag, flag.DefaultVariationID)
		return out(buildFlagFromVariation(dv, defaultValue, "disabled", nil, nil))
	}

	// 3. RUNTIME OVERRIDES (user, then global) — set via /v1/override.
	overrideKey := opts.OverrideKey
	if overrideKey == "" {
		overrideKey = primaryKey(ctx)
	}
	if overrideKey != "" {
		if userMap, ok := opts.UserOverrides[overrideKey]; ok {
			if variationKey, ok := userMap[flagKey]; ok {
				if v := variationByKey(flag, variationKey); v != nil {
					addReason("matched runtime user override for %q", overrideKey)
					return out(buildFlagFromVariation(v, defaultValue, "runtimeOverride", nil, nil))
				}
			}
		}
	}
	if variationKey, ok := opts.RuntimeOverrides[flagKey]; ok {
		if v := variationByKey(flag, variationKey); v != nil {
			addReason("matched runtime global override")
			return out(buildFlagFromVariation(v, defaultValue, "runtimeOverride", nil, nil))
		}
	}

	// 4. DATAFILE OVERRIDES (always match on userId).
	hashKey := overrideKey
	for _, o := range flag.Overrides {
		if o.UserID != "" && o.UserID == hashKey {
			addReason(`matched user override for userId=%q`, hashKey)
			v := variationByID(flag, o.VariationID)
			return out(buildFlagFromVariation(v, defaultValue, "datafileOverride", nil, nil))
		}
	}

	// 5. HOLDOUT CHECK — runs before per-rule iteration so an entire
	// flag can be carved out for the held-out cohort.
	if len(df.Holdouts) > 0 {
		if held, ho := isHeldOut(df, flag, ctx); held {
			addReason("flag %q held out by holdout %q", flagKey, ho.Key)
			// A holdout that names no variation for this flag serves the
			// flag's own default variation, never the caller's default.
			variationID := ho.DefaultVariationByFlag[flag.ID]
			if variationID == "" {
				variationID = flag.DefaultVariationID
			}
			v := variationByID(flag, variationID)
			holdoutType := "holdout"
			return out(buildFlagFromVariation(v, defaultValue, "holdout", &ho.ID, &holdoutType))
		}
	}

	audienceMap := make(map[string]*Audience, len(df.Audiences))
	for i := range df.Audiences {
		audienceMap[df.Audiences[i].ID] = &df.Audiences[i]
	}
	audienceOpts := AudienceOptions{CurrencyExponent: df.CurrencyExponent}

	// 6. EVALUATE RULES.
	for ri := range flag.Rules {
		rule := &flag.Rules[ri]
		if !rule.Enabled {
			addReason("rule %q skipped (disabled)", rule.ID)
			continue
		}

		hashAttr := rule.HashAttribute
		if hashAttr == "" {
			hashAttr = "userId"
		}
		hashValue := LegacyAttribute(ctx, hashAttr)

		if len(rule.AudienceIDs) > 0 {
			matched := false
			for _, aID := range rule.AudienceIDs {
				if a, ok := audienceMap[aID]; ok && EvaluateAudience(a, ctx, audienceOpts) {
					matched = true
					break
				}
			}
			if !matched {
				addReason("rule %q skipped (audience not matched)", rule.ID)
				continue
			}
		}

		switch rule.Type {
		case "targeted_delivery":
			if len(rule.Variations) == 0 {
				continue
			}
			// A targeted delivery rule below 100 percent is a ROLLOUT: serve
			// the variation to that share of the audience and let everyone
			// else fall through to the next rule, exactly as an ab_test
			// rule's allocation does (N1-1).
			if excludedByAllocation(rule, hashValue, flagKey) {
				addReason("rule %q excluded by traffic allocation", rule.ID)
				continue
			}
			target := variationByID(flag, rule.Variations[0].VariationID)
			addReason("rule %q matched (targeted_delivery)", rule.ID)
			rt := "targeted_delivery"
			return out(buildFlagFromVariation(target, defaultValue, "rule", &rule.ID, &rt))

		case "ab_test":
			if excludedByAllocation(rule, hashValue, flagKey) {
				addReason("rule %q excluded by traffic allocation", rule.ID)
				continue
			}
			h := MurmurHash3(hashValue+flagKey, 0) % 10000
			cumulative := 0.0
			for _, rv := range rule.Variations {
				cumulative = addSplit(cumulative, rv.Percentage)
				if float64(h) < cumulative {
					expVar := variationByID(flag, rv.VariationID)
					if opts.OnExposure != nil && expVar != nil {
						opts.OnExposure(ExposureEvent{
							VisitorID:    hashValue,
							ExperimentID: rule.ID,
							VariationID:  rv.VariationID,
							EventName:    "flag_exposure",
							Timestamp:    time.Now().UnixMilli(),
							Properties: map[string]interface{}{
								"flagKey": flagKey,
								"flagId":  flag.ID,
							},
						})
					}
					addReason("rule %q matched (ab_test), bucketed into %q", rule.ID, safeVariationKey(expVar))
					rt := "ab_test"
					return out(buildFlagFromVariation(expVar, defaultValue, "rule", &rule.ID, &rt))
				}
			}
			continue

		case "bandit":
			// Every exit names itself in the reasons: a bandit rule must
			// never vanish from the decision trail.
			bandit := resolveRuleBandit(rule, df)
			if bandit == nil {
				addReason("rule %q skipped (bandit rule resolves to no bandit config)", rule.ID)
				continue
			}
			perAction, modelReason := learnedBanditStats(opts.BanditModels, bandit.Key, bandit.Config, ctx)
			action, err := selectBanditAction(bandit.Key, bandit.Config, ctx, perAction)
			if err != nil {
				addReason("rule %q skipped (bandit %q could not select an action: %s)", rule.ID, bandit.Key, err.Error())
				continue
			}
			banditVar := variationByID(flag, action.VariationID)
			if banditVar == nil {
				addReason("rule %q skipped (bandit %q action %q targets unknown variation %q)", rule.ID, bandit.Key, action.ID, action.VariationID)
				continue
			}
			if opts.OnExposure != nil {
				opts.OnExposure(ExposureEvent{
					VisitorID:    hashValue,
					ExperimentID: rule.ID,
					VariationID:  action.VariationID,
					EventName:    "flag_exposure",
					Timestamp:    time.Now().UnixMilli(),
					Properties: map[string]interface{}{
						"flagKey":   flagKey,
						"flagId":    flag.ID,
						"banditKey": bandit.Key,
						"actionId":  action.ID,
					},
				})
			}
			if modelReason != "" {
				addReason("%s", modelReason)
			}
			addReason("rule %q matched (bandit %q), served action %q into variation %q", rule.ID, bandit.Key, action.ID, banditVar.Key)
			rt := "bandit"
			return out(buildFlagFromVariation(banditVar, defaultValue, "bandit", &rule.ID, &rt))

		default:
			addReason("rule %q skipped (unsupported rule type %q)", rule.ID, rule.Type)
			continue
		}
	}

	// 7. DEFAULT.
	addReason("no rules matched, returning default variation")
	dv := variationByID(flag, flag.DefaultVariationID)
	return out(buildFlagFromVariation(dv, defaultValue, "default", nil, nil))
}

func findFlag(df *Datafile, key string) *FlagEntry {
	for i := range df.Flags {
		if df.Flags[i].Key == key {
			return &df.Flags[i]
		}
	}
	return nil
}

func variationByID(flag *FlagEntry, id string) *Variation {
	for i := range flag.Variations {
		if flag.Variations[i].ID == id {
			return &flag.Variations[i]
		}
	}
	return nil
}

func variationByKey(flag *FlagEntry, key string) *Variation {
	for i := range flag.Variations {
		if flag.Variations[i].Key == key {
			return &flag.Variations[i]
		}
	}
	return nil
}

func buildFlagFromVariation(
	v *Variation,
	defaultValue json.RawMessage,
	source string,
	ruleID *string,
	ruleType *string,
) Flag {
	f := Flag{Source: source, RuleID: ruleID, RuleType: ruleType}
	if v == nil {
		f.Value = defaultValue
		return f
	}
	f.Value = v.Value
	k := v.Key
	f.VariationKey = &k
	return f
}

func primaryKey(ctx EvalContext) string {
	if sub := ContextByKind(ctx, "user"); sub != nil {
		return sub.Key
	}
	if single := ctx.AsSingle(); single != nil {
		return single.Key
	}
	return ""
}

func safeVariationKey(v *Variation) string {
	if v == nil {
		return ""
	}
	return v.Key
}

// isTruthy mirrors the JS truthiness rules for the variation value used
// by Flag.isEnabled. JSON null/false/0/empty-string/empty-array/empty-
// object are all falsy.
func isTruthy(raw json.RawMessage) bool {
	s := string(raw)
	switch s {
	case "", "null", "false", "0", `""`, "[]", "{}":
		return false
	}
	return true
}

// decidedSources are the sources that count as "a real decision was made"
// for isEnabled, the same six @avsbhq/core locks in its semantics fixtures.
var decidedSources = map[string]struct{}{
	"rule":             {},
	"holdout":          {},
	"bandit":           {},
	"runtimeOverride":  {},
	"datafileOverride": {},
	"sticky":           {},
}

// isHeldOut returns true when the supplied context falls into a holdout
// that covers this flag, mirroring evaluateHoldout in
// packages/avsb-core/src/holdouts.ts.
//
// Bucketing is murmurhash3(holdout.key + ":" + bucketingKey) % 10000, the
// reference's input, so a visitor held out by an SDK is held out through the
// agent too. The agent used to hash hashValue + "__holdout__" + holdout id,
// which put a different cohort in the holdout. A holdout with an allocation
// of zero or less is switched off. The flag is matched on id, as the
// reference does; the key is still accepted because older agent datafiles
// listed keys, and a flag id never equals another flag's key.
func isHeldOut(df *Datafile, flag *FlagEntry, ctx EvalContext) (bool, *Holdout) {
	for i := range df.Holdouts {
		ho := &df.Holdouts[i]
		participates := false
		for _, fid := range ho.FlagIDs {
			if fid == flag.ID || fid == flag.Key {
				participates = true
				break
			}
		}
		if !participates || ho.TrafficAllocation <= 0 {
			continue
		}
		hashAttr := ho.HashAttribute
		if hashAttr == "" {
			hashAttr = "user.key"
		}
		bucketKey := LegacyAttribute(ctx, hashAttr)
		bucket := float64(MurmurHash3(ho.Key+":"+bucketKey, 0) % 10000)
		if bucket < ho.TrafficAllocation*10000 {
			return true, ho
		}
	}
	return false, nil
}

// addSplit adds one variation's share to the running ab_test boundary.
//
// The explicit float64 conversion forces the product to round before the add.
// Without it the Go compiler may fuse the multiply and add into one FMA
// instruction (it does on arm64), which skips that rounding and lands on a
// boundary JavaScript never computes: 3 + 0.7988*10000 is 7991 in JS and
// 7990.999999999999 fused. A boundary a hair above an integer instead of on it
// would put that bucket in a different variation than every SDK does.
func addSplit(cumulative, percentage float64) float64 {
	return cumulative + float64(percentage*10000)
}
