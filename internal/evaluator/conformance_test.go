package evaluator

// Conformance: the agent's evaluator against the shared corpus (FU-43).
//
// The agent is a Go port of @avsbhq/core that answers flag reads over HTTP,
// so a visitor must land on the same value through the agent as through any
// SDK. This harness replays the single-context corpus and the allocation
// family that every language SDK replays (packages/avsb-go/conformance is the
// model), asserting the three fields the agent's HTTP answer is judged by:
// value, source and rule id. Reasons and the variation key are not asserted
// here; the agent's reason strings are its own, and the SDK suites own the
// full six-field contract.
//
// FAIL-HARD RULE (conformance README): a missing manifest, an empty or
// miscounted corpus, a missing file or a case that differs from its manifest
// entry fails the run. Nothing skips, so the published avsb-agent repo, where
// only the vendored copy under testdata exists, cannot pass by running
// nothing.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

const conformanceRegenerateHint = "run `npm run generate` then `npm run vendor` in packages/avsb-conformance"

// The corpus sizes today. A drop means fixtures went missing; a rise means
// the corpus grew and these numbers should be raised with it.
const (
	minConformanceCases   = 115
	allocationEvaluations = 1200
)

type conformanceManifestCase struct {
	Case     string `json:"case"`
	Expected string `json:"expected"`
}

type conformanceManifest struct {
	CaseCount int                       `json:"caseCount"`
	Cases     []conformanceManifestCase `json:"cases"`
}

type conformanceExpected struct {
	Value  json.RawMessage `json:"value"`
	Source *string         `json:"source"`
	RuleID *string         `json:"ruleId"`
}

type conformanceCaseFile struct {
	Case         string              `json:"case"`
	Datafile     string              `json:"datafile"`
	Context      string              `json:"context"`
	FlagKey      string              `json:"flagKey"`
	DefaultValue json.RawMessage     `json:"defaultValue"`
	Expected     conformanceExpected `json:"expected"`
}

type allocationFamilyManifest struct {
	FixtureCount       int `json:"fixtureCount"`
	ContextsPerFixture int `json:"contextsPerFixture"`
	Fixtures           []struct {
		Case string `json:"case"`
		File string `json:"file"`
	} `json:"fixtures"`
}

type allocationFamilyFixture struct {
	Case         string          `json:"case"`
	FlagKey      string          `json:"flagKey"`
	DefaultValue json.RawMessage `json:"defaultValue"`
	Datafile     json.RawMessage `json:"datafile"`
	Evaluations  []struct {
		Context  json.RawMessage     `json:"context"`
		Expected conformanceExpected `json:"expected"`
	} `json:"evaluations"`
}

// resolveConformanceFixtures prefers the monorepo corpus and falls back to the
// copy vendored under testdata for the published repo.
func resolveConformanceFixtures(t *testing.T) string {
	t.Helper()
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed; cannot locate conformance fixtures")
	}
	// filename = .../packages/avsb-agent/internal/evaluator/conformance_test.go
	dir := filepath.Dir(filename)
	candidates := []string{
		filepath.Join(dir, "..", "..", "..", "avsb-conformance", "fixtures"),
		filepath.Join(dir, "testdata", "avsb-conformance", "fixtures"),
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(filepath.Join(candidate, "manifest.json")); err == nil && !info.IsDir() {
			return candidate
		}
	}
	t.Fatalf(
		"conformance fixtures not found. Looked for manifest.json in:\n  %s\n  %s\n(%s, and commit internal/evaluator/testdata)",
		candidates[0], candidates[1], conformanceRegenerateHint,
	)
	return ""
}

func readJSONFile(t *testing.T, path string, into interface{}) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (%s)", path, err, conformanceRegenerateHint)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
}

// conformanceMismatch names the first asserted field that differs, or "".
func conformanceMismatch(want conformanceExpected, got Flag) string {
	if !sameJSON(want.Value, got.Value) {
		return "value " + string(got.Value) + ", want " + string(want.Value)
	}
	if want.Source == nil {
		return "fixture carries no expected source"
	}
	if *want.Source != got.Source {
		return "source " + got.Source + ", want " + *want.Source
	}
	if !sameOptionalString(want.RuleID, got.RuleID) {
		return "ruleId " + describeOptional(got.RuleID) + ", want " + describeOptional(want.RuleID)
	}
	return ""
}

func sameJSON(want, got json.RawMessage) bool {
	var wantVal, gotVal interface{}
	if json.Unmarshal(want, &wantVal) != nil || json.Unmarshal(got, &gotVal) != nil {
		return false
	}
	wantJSON, _ := json.Marshal(wantVal)
	gotJSON, _ := json.Marshal(gotVal)
	return string(wantJSON) == string(gotJSON)
}

func sameOptionalString(want, got *string) bool {
	if want == nil || got == nil {
		return want == nil && got == nil
	}
	return *want == *got
}

func describeOptional(s *string) string {
	if s == nil {
		return "null"
	}
	return `"` + *s + `"`
}

func TestConformanceCorpus(t *testing.T) {
	fixturesDir := resolveConformanceFixtures(t)
	var m conformanceManifest
	readJSONFile(t, filepath.Join(fixturesDir, "manifest.json"), &m)

	if len(m.Cases) < minConformanceCases {
		t.Fatalf("conformance manifest at %s lists %d cases, want at least %d", fixturesDir, len(m.Cases), minConformanceCases)
	}
	if m.CaseCount != 0 && m.CaseCount != len(m.Cases) {
		t.Fatalf("conformance manifest says caseCount=%d but carries %d cases", m.CaseCount, len(m.Cases))
	}

	ran := 0
	for _, tc := range m.Cases {
		tc := tc
		t.Run(tc.Case, func(t *testing.T) {
			var cf conformanceCaseFile
			readJSONFile(t, filepath.Join(fixturesDir, tc.Expected), &cf)
			if cf.Case != tc.Case {
				t.Fatalf("fixture %s declares case %q but the manifest names it %q", tc.Expected, cf.Case, tc.Case)
			}
			var df Datafile
			readJSONFile(t, filepath.Join(fixturesDir, cf.Datafile), &df)
			var ctx EvalContext
			readJSONFile(t, filepath.Join(fixturesDir, cf.Context), &ctx)

			got := Evaluate(cf.FlagKey, cf.DefaultValue, ctx, &df, EvaluateOptions{IncludeReasons: true})
			if problem := conformanceMismatch(cf.Expected, got); problem != "" {
				t.Errorf("%s", problem)
			}
		})
		ran++
	}
	if ran != len(m.Cases) {
		t.Fatalf("ran %d of %d manifest cases", ran, len(m.Cases))
	}
}

func TestConformanceAllocationFamily(t *testing.T) {
	dir := filepath.Join(resolveConformanceFixtures(t), "allocation")
	var m allocationFamilyManifest
	readJSONFile(t, filepath.Join(dir, "manifest.json"), &m)

	if len(m.Fixtures) == 0 {
		t.Fatalf("allocation manifest in %s lists no fixtures; an empty family guarantees nothing", dir)
	}
	if m.FixtureCount != len(m.Fixtures) {
		t.Fatalf("allocation manifest says fixtureCount=%d but lists %d fixtures", m.FixtureCount, len(m.Fixtures))
	}
	if m.ContextsPerFixture <= 0 {
		t.Fatal("allocation manifest declares no contextsPerFixture")
	}

	total := 0
	for _, entry := range m.Fixtures {
		entry := entry
		var f allocationFamilyFixture
		readJSONFile(t, filepath.Join(dir, entry.File), &f)
		if f.Case != entry.Case {
			t.Fatalf("allocation fixture %s declares case %q but the manifest names it %q", entry.File, f.Case, entry.Case)
		}
		if len(f.Evaluations) != m.ContextsPerFixture {
			t.Fatalf("allocation fixture %s carries %d evaluations, want %d", entry.File, len(f.Evaluations), m.ContextsPerFixture)
		}
		t.Run(f.Case, func(t *testing.T) {
			var df Datafile
			if err := json.Unmarshal(f.Datafile, &df); err != nil {
				t.Fatalf("parse inline datafile: %v", err)
			}
			drifted := 0
			first := ""
			for _, e := range f.Evaluations {
				var ctx EvalContext
				if err := json.Unmarshal(e.Context, &ctx); err != nil {
					t.Fatalf("parse context %s: %v", e.Context, err)
				}
				got := Evaluate(f.FlagKey, f.DefaultValue, ctx, &df, EvaluateOptions{IncludeReasons: true})
				if problem := conformanceMismatch(e.Expected, got); problem != "" {
					if drifted == 0 {
						first = string(e.Context) + ": " + problem
					}
					drifted++
				}
			}
			if drifted > 0 {
				t.Fatalf("%d of %d contexts drifted from the reference; first: %s", drifted, len(f.Evaluations), first)
			}
		})
		total += len(f.Evaluations)
	}

	// Nothing can pass by running nothing.
	if want := m.FixtureCount * m.ContextsPerFixture; total != want || total != allocationEvaluations {
		t.Fatalf("ran %d allocation evaluations, want %d (%d today)", total, want, allocationEvaluations)
	}
}
