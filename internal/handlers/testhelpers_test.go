package handlers

import (
	"encoding/json"
	"testing"

	"github.com/avsbhq/avsb-agent/internal/datafile"
	"github.com/avsbhq/avsb-agent/internal/evaluator"
)

func ptrFloat(v float64) *float64 { return &v }

func warmCache(t *testing.T) *datafile.Cache {
	t.Helper()
	df := &evaluator.Datafile{
		Version:         2,
		ProjectType:     "FEATURE_FLAG",
		SDKKey:          "test_key",
		PublishedAt:     "2026-01-01T00:00:00Z",
		CollectEndpoint: "https://collect.example/v1",
		Flags: []evaluator.FlagEntry{
			{
				ID:                 "flag_1",
				Key:                "checkout-v2",
				Type:               "boolean",
				Enabled:            true,
				DefaultVariationID: "var_off",
				Variations: []evaluator.Variation{
					{ID: "var_off", Key: "off", Value: json.RawMessage(`false`)},
					{ID: "var_on", Key: "on", Value: json.RawMessage(`true`)},
				},
				Rules: []evaluator.Rule{
					{
						ID:                "rule_ab",
						Type:              "ab_test",
						Enabled:           true,
						HashAttribute:     "userId",
						TrafficAllocation: ptrFloat(1.0),
						Variations: []evaluator.RuleVariation{
							{VariationID: "var_off", Percentage: 0.5},
							{VariationID: "var_on", Percentage: 0.5},
						},
					},
				},
			},
		},
	}
	raw, err := json.Marshal(df)
	if err != nil {
		t.Fatalf("marshal datafile: %v", err)
	}
	c := &datafile.Cache{}
	c.Set(raw, df)
	return c
}
