package store

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/avsbhq/avsb-agent/internal/evaluator"
)

func validModel(version string) evaluator.BanditModel {
	return evaluator.BanditModel{
		Version:   version,
		Algorithm: "ucb1",
		PerAction: map[string]evaluator.BanditActionStats{
			"arm-a": {Mean: 0.1, Variance: 0.2, Samples: 40},
			"arm-b": {Mean: 0.3, Variance: 0.2, Samples: 60},
		},
		ContextualModels: map[string]map[string]evaluator.BanditActionStats{
			"device=mobile": {"arm-b": {Mean: 0.9, Variance: 0.1, Samples: 12}},
		},
	}
}

func TestNewStoreHasAnEmptyModelStore(t *testing.T) {
	st := New()
	if st.BanditModels() == nil || st.BanditModels().Len() != 0 {
		t.Fatal("store.New must come with an empty bandit model store")
	}
	if got := (&Store{}).BanditModels().GetModel("any"); got != nil {
		t.Errorf("a Store built without New has no models, and reading it is a miss; got %+v", got)
	}
}

func TestSeedAndUpdateStoreCopiesTheCallerCannotChange(t *testing.T) {
	seed := map[string]evaluator.BanditModel{"hero": validModel("v1")}
	s := NewBanditModelStore(seed)

	seed["hero"].PerAction["arm-a"] = evaluator.BanditActionStats{Mean: 99}
	seed["other"] = validModel("v9")

	got := s.GetModel("hero")
	if got == nil || got.Version != "v1" || got.PerAction["arm-a"].Mean != 0.1 {
		t.Fatalf("the seed is copied in; got %+v", got)
	}
	if s.GetModel("other") != nil || s.Len() != 1 {
		t.Errorf("keys added to the caller's map after seeding are not in the store")
	}

	update := validModel("v2")
	s.UpdateModel("hero", update)
	update.ContextualModels["device=mobile"]["arm-b"] = evaluator.BanditActionStats{Mean: -1}
	if s.GetModel("hero").ContextualModels["device=mobile"]["arm-b"].Mean != 0.9 {
		t.Error("an updated model is copied in, contextual maps included")
	}
}

func TestUpdateReplacesWithoutChangingAModelAReaderHolds(t *testing.T) {
	s := NewBanditModelStore(map[string]evaluator.BanditModel{"hero": validModel("v1")})
	held := s.GetModel("hero")

	s.UpdateModel("hero", validModel("v2"))

	if held.Version != "v1" {
		t.Errorf("a decision in flight keeps the model it read; it now says %q", held.Version)
	}
	if s.GetModel("hero").Version != "v2" {
		t.Errorf("the next read sees the replacement")
	}
}

func TestDeleteModelReportsWhetherThereWasOne(t *testing.T) {
	s := NewBanditModelStore(map[string]evaluator.BanditModel{"hero": validModel("v1")})
	if !s.DeleteModel("hero") {
		t.Error("deleting a held model reports true")
	}
	if s.GetModel("hero") != nil || s.Len() != 0 {
		t.Error("a deleted model is gone")
	}
	if s.DeleteModel("hero") {
		t.Error("deleting a missing model reports false")
	}
	var none *BanditModelStore
	if none.GetModel("hero") != nil {
		t.Error("a nil store reads as a miss rather than panicking")
	}
}

func TestValidateBanditModelRefusesWhatCannotServe(t *testing.T) {
	mutate := func(f func(*evaluator.BanditModel)) evaluator.BanditModel {
		m := validModel("v1")
		f(&m)
		return m
	}
	cases := []struct {
		name  string
		model evaluator.BanditModel
		want  string
	}{
		{"no version", mutate(func(m *evaluator.BanditModel) { m.Version = "  " }), "version is required"},
		{"a long version", mutate(func(m *evaluator.BanditModel) { m.Version = strings.Repeat("v", 257) }), "longer than 256"},
		{"an unknown algorithm", mutate(func(m *evaluator.BanditModel) { m.Algorithm = "softmax" }), `algorithm "softmax"`},
		{"no perAction", mutate(func(m *evaluator.BanditModel) { m.PerAction = nil }), "perAction is required"},
		{"an empty action id", mutate(func(m *evaluator.BanditModel) { m.PerAction[""] = evaluator.BanditActionStats{} }), "empty action id"},
		{"a NaN mean", mutate(func(m *evaluator.BanditModel) { m.PerAction["arm-a"] = evaluator.BanditActionStats{Mean: math.NaN()} }), `perAction["arm-a"].mean`},
		{"a negative variance", mutate(func(m *evaluator.BanditModel) { m.PerAction["arm-b"] = evaluator.BanditActionStats{Variance: -0.5} }), `perAction["arm-b"].variance`},
		{"negative samples", mutate(func(m *evaluator.BanditModel) { m.PerAction["arm-a"] = evaluator.BanditActionStats{Samples: -1} }), `perAction["arm-a"].samples`},
		{"an empty bucket key", mutate(func(m *evaluator.BanditModel) { m.ContextualModels[""] = map[string]evaluator.BanditActionStats{} }), "empty bucket key"},
		{"a null bucket", mutate(func(m *evaluator.BanditModel) { m.ContextualModels["device=tv"] = nil }), `contextualModels["device=tv"] must be an object`},
		{"a bad contextual stat", mutate(func(m *evaluator.BanditModel) {
			m.ContextualModels["device=mobile"]["arm-b"] = evaluator.BanditActionStats{Variance: math.Inf(1)}
		}), `contextualModels["device=mobile"]["arm-b"].variance`},
	}
	for _, c := range cases {
		err := ValidateBanditModel(c.model)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want an error naming %q, got %v", c.name, c.want, err)
		}
	}

	for name, ok := range map[string]evaluator.BanditModel{
		"the full model":                    validModel("v1"),
		"no observations yet":               {Version: "v0", PerAction: map[string]evaluator.BanditActionStats{}},
		"no algorithm, which is only a tag": {Version: "v1", PerAction: map[string]evaluator.BanditActionStats{"a": {Samples: 0}}},
	} {
		if err := ValidateBanditModel(ok); err != nil {
			t.Errorf("%s must be accepted: %v", name, err)
		}
	}
}

func TestValidateBanditKey(t *testing.T) {
	for _, bad := range []string{"", strings.Repeat("k", 257), "tab\there", "bad\xffutf8"} {
		if ValidateBanditKey(bad) == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
	for _, good := range []string{"homepage-hero", "rule_cl9x2abc", "with space", "a/b", "ünïcode"} {
		if err := ValidateBanditKey(good); err != nil {
			t.Errorf("%q must be accepted: %v", good, err)
		}
	}
}

func TestDecodeBanditModelIsStrict(t *testing.T) {
	if _, err := DecodeBanditModel(strings.NewReader(`{"version":"v1","perAction":{"a":{"mean":1,"variance":0,"samples":3}}}`)); err != nil {
		t.Fatalf("a well-formed model decodes: %v", err)
	}
	for name, body := range map[string]string{
		"a misspelled field":      `{"version":"v1","perActions":{}}`,
		"a misspelled stat":       `{"version":"v1","perAction":{"a":{"means":1}}}`,
		"fractional samples":      `{"version":"v1","perAction":{"a":{"samples":2.5}}}`,
		"a second value":          `{"version":"v1","perAction":{}} {}`,
		"not an object":           `["v1"]`,
		"a number out of range":   `{"version":"v1","perAction":{"a":{"mean":1e400}}}`,
		"a truncated body":        `{"version":"v1","perAction":{`,
		"a string where a number": `{"version":"v1","perAction":{"a":{"variance":"0.2"}}}`,
	} {
		if _, err := DecodeBanditModel(strings.NewReader(body)); err == nil {
			t.Errorf("%s must be refused: %s", name, body)
		}
	}
}

func TestParseBanditModelsNamesTheBanditAtFault(t *testing.T) {
	models, err := ParseBanditModels([]byte(`{
		"homepage-hero": {"version": "v3", "perAction": {"arm-a": {"mean": 0.4, "variance": 0.1, "samples": 90}}},
		"pricing": {"version": "v1", "perAction": {}}
	}`))
	if err != nil || len(models) != 2 || models["homepage-hero"].PerAction["arm-a"].Samples != 90 {
		t.Fatalf("a valid seed parses: %v, %+v", err, models)
	}

	for name, doc := range map[string]string{
		"null":                `null`,
		"an array":            `[]`,
		"an invalid model":    `{"pricing": {"version": "", "perAction": {}}}`,
		"an empty bandit key": `{"": {"version": "v1", "perAction": {}}}`,
		"an unknown field":    `{"pricing": {"version": "v1", "perAction": {}, "weights": [1]}}`,
	} {
		_, err := ParseBanditModels([]byte(doc))
		if err == nil {
			t.Errorf("%s must be refused", name)
		}
		if name == "an invalid model" && (err == nil || !strings.Contains(err.Error(), `bandit "pricing"`)) {
			t.Errorf("the error names the bandit: %v", err)
		}
	}
}

func TestLoadBanditModelsFile(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "models.json")
	if err := os.WriteFile(good, []byte(`{"hero": {"version": "v1", "perAction": {}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if models, err := LoadBanditModelsFile(good); err != nil || models["hero"].Version != "v1" {
		t.Fatalf("a valid file loads: %v, %+v", err, models)
	}

	if _, err := LoadBanditModelsFile(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("a missing file is an error, never an empty store")
	}

	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, make([]byte, MaxBanditModelsFileBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBanditModelsFile(big); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("an oversized file is refused by size, before parsing: %v", err)
	}
}

func TestTheStoreIsSafeForConcurrentReadersAndWriters(t *testing.T) {
	s := NewBanditModelStore(nil)
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				switch (w + i) % 3 {
				case 0:
					s.UpdateModel("hero", validModel("v"))
				case 1:
					if m := s.GetModel("hero"); m != nil && m.PerAction["arm-a"].Samples != 40 {
						t.Errorf("a reader saw a half-written model: %+v", m)
						return
					}
				default:
					s.DeleteModel("hero")
				}
			}
		}(w)
	}
	wg.Wait()
}
