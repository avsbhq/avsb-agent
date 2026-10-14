// Package evaluator is a Go port of @avsbhq/core. It produces flag
// decisions that are semantically identical to the TypeScript evaluator
// for any (datafile, context, flagKey) tuple in the conformance suite.
//
// Types mirror the JSON wire shapes locked in spec §2. Most fields use
// json.RawMessage or interface{} where TypeScript uses `unknown` because
// the agent does not own the user payload types; it just forwards them.
package evaluator

import "encoding/json"

// Datafile is the §2.15 v2 (and accepted v1) flag datafile.
type Datafile struct {
	Version          int             `json:"version"`
	ProjectType      string          `json:"projectType"`
	SDKKey           string          `json:"sdkKey"`
	EnvironmentKey   string          `json:"environmentKey"`
	PublishedAt      string          `json:"publishedAt"`
	CollectEndpoint  string          `json:"collectEndpoint"`
	HeartbeatEndpt   string          `json:"heartbeatEndpoint,omitempty"`
	Flags            []FlagEntry     `json:"flags"`
	Audiences        []Audience      `json:"audiences"`
	Holdouts         []Holdout       `json:"holdouts,omitempty"`
	Bandits          []Bandit        `json:"bandits,omitempty"`
	BigSegments      []BigSegmentRef `json:"bigSegments,omitempty"`
	ContextKinds     []string        `json:"contextKinds,omitempty"`
	ExposureSampling *float64        `json:"exposureSampling,omitempty"`
	RegAttributes    json.RawMessage `json:"registeredAttributes,omitempty"`
	// CurrencyExponent is the project's money exponent (2 for USD and EUR, 0
	// for JPY). Commerce audience conditions carry money in minor units and
	// convert with it. Absent means 2.
	CurrencyExponent *int `json:"currencyExponent,omitempty"`
}

// FlagEntry is one flag entry in the datafile.
type FlagEntry struct {
	ID                 string      `json:"id"`
	Key                string      `json:"key"`
	Type               string      `json:"type"`
	Enabled            bool        `json:"enabled"`
	DefaultVariationID string      `json:"defaultVariationId"`
	Variations         []Variation `json:"variations"`
	Overrides          []Override  `json:"overrides"`
	Rules              []Rule      `json:"rules"`
}

// Variation is one possible served value for a flag.
type Variation struct {
	ID    string          `json:"id"`
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value"`
}

// Override is a datafile-declared user → variation pinning.
type Override struct {
	UserID      string `json:"userId"`
	VariationID string `json:"variationId"`
}

// Rule covers targeted_delivery, ab_test, holdout, bandit per §2.7.
type Rule struct {
	ID                string          `json:"id"`
	Type              string          `json:"type"`
	Enabled           bool            `json:"enabled"`
	AudienceIDs       []string        `json:"audienceIds"`
	HashAttribute     string          `json:"hashAttribute"`
	HoldoutID         string          `json:"holdoutId,omitempty"`
	TrafficAllocation *float64        `json:"trafficAllocation"`
	Variations        []RuleVariation `json:"variations"`
	Bandit            *BanditConfig   `json:"bandit,omitempty"`
	// BanditID joins a bandit-typed rule to Datafile.Bandits. A shared bandit
	// wins over an inline Bandit, and the shared entry's Key names it.
	BanditID string `json:"banditId,omitempty"`
}

// RuleVariation is the per-rule split of traffic to variations.
type RuleVariation struct {
	VariationID string  `json:"variationId"`
	Percentage  float64 `json:"percentage"`
}

// Audience is a named condition tree.
type Audience struct {
	ID    string         `json:"id"`
	Rules ConditionGroup `json:"rules"`
}

// ConditionGroup is one AND/OR node of an audience tree.
//
// Children are heterogeneous (Condition or ConditionGroup); they round-
// trip via json.RawMessage and are dispatched by a runtime type guard
// that matches the TypeScript `isConditionGroup` predicate.
type ConditionGroup struct {
	ID         string            `json:"id"`
	Logic      string            `json:"logic"`
	Conditions []json.RawMessage `json:"conditions"`
}

// Condition is one leaf node of an audience tree.
type Condition struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	Attribute   string          `json:"attribute,omitempty"`
	Operator    string          `json:"operator"`
	Value       json.RawMessage `json:"value"`
	ContextKind string          `json:"contextKind,omitempty"`
	// Match is "sku" or "category" on a PRODUCTS_VIEWED condition.
	Match string `json:"match,omitempty"`
	// DatasetSlug marks a PRODUCTS_VIEWED condition backed by a dataset,
	// which only the browser can resolve; it evaluates false here.
	DatasetSlug string `json:"datasetSlug,omitempty"`
}

// Holdout is §2.8: a cohort held back from all participating flags.
type Holdout struct {
	ID                     string            `json:"id"`
	Key                    string            `json:"key"`
	TrafficAllocation      float64           `json:"trafficAllocation"`
	FlagIDs                []string          `json:"flagIds"`
	HashAttribute          string            `json:"hashAttribute"`
	DefaultVariationByFlag map[string]string `json:"defaultVariationByFlag"`
}

// Bandit is §2.10, the top-level bandit registry.
type Bandit struct {
	ID     string       `json:"id"`
	Key    string       `json:"key"`
	Config BanditConfig `json:"config"`
}

// BanditConfig describes an adaptive-allocation algorithm.
type BanditConfig struct {
	Algorithm       string         `json:"algorithm"`
	ExplorationRate *float64       `json:"explorationRate,omitempty"`
	RewardMetric    string         `json:"rewardMetric"`
	Actions         []BanditAction `json:"actions"`
}

// BanditAction is one available arm.
type BanditAction struct {
	ID                string                 `json:"id"`
	VariationID       string                 `json:"variationId"`
	ContextAttributes map[string]interface{} `json:"contextAttributes,omitempty"`
}

// BigSegmentRef is §2.9, a reference to an externally-stored segment membership.
type BigSegmentRef struct {
	SegmentKey  string `json:"segmentKey"`
	ContextKind string `json:"contextKind"`
}

// EvalContext is the §2.1 kinded context. Backed by a generic JSON map
// so we accept both SingleContext and MultiContext on the wire.
type EvalContext map[string]json.RawMessage

// Flag mirrors §2.2 Flag<T> as it appears over the wire (methods
// dropped; isEnabled and exists are emitted as derived booleans).
type Flag struct {
	Value          json.RawMessage `json:"value"`
	VariationKey   *string         `json:"variationKey"`
	Source         string          `json:"source"`
	RuleID         *string         `json:"ruleId"`
	RuleType       *string         `json:"ruleType"`
	Reasons        []string        `json:"reasons"`
	EvaluatedAt    int64           `json:"evaluatedAt"`
	DurationMicros int64           `json:"durationMicros"`
	IsEnabled      bool            `json:"isEnabled"`
	Exists         bool            `json:"exists"`
	FlagKey        string          `json:"flagKey"`
}

// StickyAssignment mirrors §2.4.
type StickyAssignment struct {
	VariationID string `json:"variationId"`
	RuleID      string `json:"ruleId"`
	RuleType    string `json:"ruleType"`
	AssignedAt  int64  `json:"assignedAt"`
}

// TrackPayload mirrors §2.6.
type TrackPayload struct {
	Value      *float64               `json:"value,omitempty"`
	Properties map[string]interface{} `json:"properties,omitempty"`
	Context    EvalContext            `json:"context,omitempty"`
}

// ExposureEvent is the analytics event emitted when a user is bucketed
// into an ab_test variation. Mirrors the TS ExposureEvent shape.
type ExposureEvent struct {
	VisitorID    string                 `json:"visitorId"`
	ExperimentID string                 `json:"experimentId"`
	VariationID  string                 `json:"variationId"`
	EventName    string                 `json:"eventName"`
	Revenue      *float64               `json:"revenue"`
	Timestamp    int64                  `json:"timestamp"`
	PageURL      string                 `json:"pageUrl"`
	Properties   map[string]interface{} `json:"properties,omitempty"`
	Attributes   map[string]string      `json:"attributes,omitempty"`
}
