package evaluator

import (
	"errors"
	"math"
	"sort"
	"strconv"
)

// Bandit rules (FU-43).
//
// Port of packages/avsb-core/src/bandits.ts, following
// packages/avsb-go/core/bandits.go and bandit_algorithms.go. A bandit with a
// learned model in EvaluateOptions.BanditModels (the agent's model store, FD-38,
// see banditmodel.go) is evaluated against that model. A bandit with none is
// evaluated against the deterministic cold-start model (zero observations for
// every action), exactly as before the store existed. That is the fallback
// every SDK uses when no model is supplied, and it is what the conformance
// corpus locks: the same datafile and context serve the same action through
// the agent as through any SDK. Before this file the agent had no case for
// bandit rules at all, so a configured bandit fell through to the flag's
// default.
//
// Determinism: every stochastic step is seeded from MurmurHash3, and ties
// break alphabetically on action id. That is why an untrained bandit serves
// the lowest action id in every language.

const (
	banditMaxBucket = 10000
	banditHashRange = float64(0x100000000) // 2^32
	// defaultExplorationRate is epsilon for epsilon-greedy when the config
	// declares none. A declared 0 is a real value (exploration off).
	defaultExplorationRate = 0.1
)

// resolvedBandit is a bandit rule's config and the key it is named by.
type resolvedBandit struct {
	Key    string
	Config BanditConfig
}

// resolveRuleBandit joins a bandit rule to its config: a shared bandit by
// BanditID wins over an inline config, and an unknown BanditID resolves to
// nothing (the rule is skipped).
func resolveRuleBandit(rule *Rule, df *Datafile) *resolvedBandit {
	if rule.BanditID != "" {
		for i := range df.Bandits {
			if df.Bandits[i].ID == rule.BanditID {
				return &resolvedBandit{Key: df.Bandits[i].Key, Config: df.Bandits[i].Config}
			}
		}
		return nil
	}
	if rule.Bandit != nil {
		return &resolvedBandit{Key: rule.ID, Config: *rule.Bandit}
	}
	return nil
}

// selectBanditAction picks an action for the context with the configured
// algorithm against perAction: a learned model's statistics (perActionStats),
// or nil for the cold-start model, where every arm reads statsFor's defaults.
func selectBanditAction(
	banditKey string,
	config BanditConfig,
	ctx EvalContext,
	perAction map[string]BanditActionStats,
) (BanditAction, error) {
	if len(config.Actions) == 0 {
		return BanditAction{}, errors.New("actions list is empty")
	}
	// Seeded from the bandit key and the context's bucketing key, matching
	// the reference exactly.
	hashBucket := MurmurHash3(banditKey+":"+BucketingKey(ctx, "user"), 0) % banditMaxBucket
	sorted := sortedBanditActions(config.Actions)

	switch config.Algorithm {
	case "epsilon-greedy":
		return epsilonGreedy(perAction, sorted, hashBucket, config.ExplorationRate), nil
	case "thompson-sampling":
		return thompsonSample(perAction, sorted, hashBucket), nil
	case "ucb1":
		return ucb1(perAction, sorted), nil
	default:
		return BanditAction{}, errors.New(
			"unknown bandit algorithm \"" + config.Algorithm +
				"\". Known algorithms: epsilon-greedy, thompson-sampling, ucb1",
		)
	}
}

func sortedBanditActions(actions []BanditAction) []BanditAction {
	cp := make([]BanditAction, len(actions))
	copy(cp, actions)
	sort.Slice(cp, func(i, j int) bool { return cp[i].ID < cp[j].ID })
	return cp
}

// statsFor defaults an unseen arm to zero mean, zero samples and variance 1,
// so Thompson sampling still has a defined scale.
func statsFor(perAction map[string]BanditActionStats, actionID string) BanditActionStats {
	if s, ok := perAction[actionID]; ok {
		return s
	}
	return BanditActionStats{Mean: 0, Variance: 1, Samples: 0}
}

// uniformFromSeed derives a uniform sample in (0,1] from a seed. The +1 keeps
// it above zero, because Box-Muller takes log(u1).
func uniformFromSeed(seed uint32, salt int) float64 {
	hashed := MurmurHash3(strconv.FormatUint(uint64(seed), 10)+":"+strconv.Itoa(salt), 0)
	return (float64(hashed) + 1) / (banditHashRange + 1)
}

// seededGaussian is one standard-normal sample from a seed, via Box-Muller.
func seededGaussian(seed uint32) float64 {
	u1 := uniformFromSeed(seed, 1)
	u2 := uniformFromSeed(seed, 2)
	return math.Sqrt(-2*math.Log(u1)) * math.Cos(2*math.Pi*u2)
}

func epsilonGreedy(
	perAction map[string]BanditActionStats,
	sorted []BanditAction,
	hashBucket uint32,
	explorationRate *float64,
) BanditAction {
	epsilon := defaultExplorationRate
	if explorationRate != nil {
		epsilon = *explorationRate
	}
	if float64(hashBucket)/banditMaxBucket < epsilon {
		return sorted[int(hashBucket)%len(sorted)]
	}
	// Exploit: highest mean, alphabetical tie-break on id.
	best := sorted[0]
	bestMean := math.Inf(-1)
	for _, action := range sorted {
		if mean := statsFor(perAction, action.ID).Mean; mean > bestMean {
			bestMean = mean
			best = action
		}
	}
	return best
}

func thompsonSample(
	perAction map[string]BanditActionStats,
	sorted []BanditAction,
	hashBucket uint32,
) BanditAction {
	best := sorted[0]
	bestSample := math.Inf(-1)
	for _, action := range sorted {
		stats := statsFor(perAction, action.ID)
		seed := MurmurHash3(strconv.FormatUint(uint64(hashBucket), 10)+":"+action.ID, 0)
		samples := stats.Samples
		if samples < 1 {
			samples = 1
		}
		sample := stats.Mean + seededGaussian(seed)*math.Sqrt(stats.Variance/float64(samples))
		if sample > bestSample {
			bestSample = sample
			best = action
		}
	}
	return best
}

func ucb1(perAction map[string]BanditActionStats, sorted []BanditAction) BanditAction {
	// Cold start: sample every arm at least once, lowest id first.
	for _, action := range sorted {
		if statsFor(perAction, action.ID).Samples == 0 {
			return action
		}
	}
	total := 0
	for _, action := range sorted {
		total += statsFor(perAction, action.ID).Samples
	}
	lnTotal := math.Log(math.Max(float64(total), 1))
	best := sorted[0]
	bestScore := math.Inf(-1)
	for _, action := range sorted {
		stats := statsFor(perAction, action.ID)
		score := stats.Mean + math.Sqrt(2*lnTotal/math.Max(float64(stats.Samples), 1))
		if score > bestScore {
			bestScore = score
			best = action
		}
	}
	return best
}
