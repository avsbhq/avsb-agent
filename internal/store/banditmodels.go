package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/avsbhq/avsb-agent/internal/evaluator"
)

// Learned bandit models (FD-38).
//
// The datafile carries a bandit's configuration, never what it has learned, so
// without a model the agent can only serve the cold-start decision (the lowest
// action id, in every language). BanditModelStore holds the learned models an
// operator or a sidecar pushes, through PUT /v1/bandits/{key}/model or the
// AVSB_BANDIT_MODELS_FILE seed read at startup, and the decide handler hands it
// to the evaluator. A bandit with no model keeps serving the cold-start
// decision, exactly as before.
//
// It matches packages/avsb-go/core's InMemoryBanditModelStore (GetModel,
// UpdateModel, an optional seed) with one difference: it is safe for
// concurrent use, because every request goroutine reads it. Like the rest of
// the agent's state it lives in this process only: a restart keeps the seed
// file's models and drops pushed ones, and each replica holds its own, so push
// a model to every replica.

const (
	// MaxBanditModelsFileBytes bounds the seed file read at startup.
	MaxBanditModelsFileBytes = 16 << 20
	// maxBanditKeyBytes bounds a bandit key named in a URL or the seed file.
	maxBanditKeyBytes = 256
	// maxModelVersionBytes bounds the version string named in reasons.
	maxModelVersionBytes = 256
)

// knownBanditAlgorithms are the algorithms the evaluator runs.
var knownBanditAlgorithms = map[string]struct{}{
	"epsilon-greedy":    {},
	"thompson-sampling": {},
	"ucb1":              {},
}

// BanditModelStore is the agent's in-memory bandit model store.
type BanditModelStore struct {
	mu     sync.RWMutex
	models map[string]*evaluator.BanditModel
}

// The evaluator reads models through this interface.
var _ evaluator.BanditModelSource = (*BanditModelStore)(nil)

// NewBanditModelStore returns a store seeded with copies of initial, which may
// be nil.
func NewBanditModelStore(initial map[string]evaluator.BanditModel) *BanditModelStore {
	s := &BanditModelStore{models: make(map[string]*evaluator.BanditModel, len(initial))}
	s.Seed(initial)
	return s
}

// Seed stores a copy of every model in models, replacing any held under the
// same key.
func (s *BanditModelStore) Seed(models map[string]evaluator.BanditModel) {
	for key, model := range models {
		s.UpdateModel(key, model)
	}
}

// GetModel returns the model held for banditKey, or nil. The model is shared
// with every other reader and must be treated as read-only; UpdateModel
// replaces it rather than changing it, so a decision in flight keeps the
// model it started with.
func (s *BanditModelStore) GetModel(banditKey string) *evaluator.BanditModel {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.models[banditKey]
}

// UpdateModel stores a copy of model under banditKey, replacing any model
// there. Validate it first (ValidateBanditModel): the store holds what it is
// given.
func (s *BanditModelStore) UpdateModel(banditKey string, model evaluator.BanditModel) {
	stored := copyBanditModel(model)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.models[banditKey] = &stored
}

// DeleteModel removes the model for banditKey and reports whether there was
// one. The bandit goes back to the cold-start decision.
func (s *BanditModelStore) DeleteModel(banditKey string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, held := s.models[banditKey]
	delete(s.models, banditKey)
	return held
}

// Len reports how many models the store holds.
func (s *BanditModelStore) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.models)
}

func copyBanditModel(model evaluator.BanditModel) evaluator.BanditModel {
	out := model
	out.PerAction = copyActionStats(model.PerAction)
	if model.ContextualModels != nil {
		out.ContextualModels = make(map[string]map[string]evaluator.BanditActionStats, len(model.ContextualModels))
		for bucket, stats := range model.ContextualModels {
			out.ContextualModels[bucket] = copyActionStats(stats)
		}
	}
	return out
}

func copyActionStats(stats map[string]evaluator.BanditActionStats) map[string]evaluator.BanditActionStats {
	if stats == nil {
		return nil
	}
	out := make(map[string]evaluator.BanditActionStats, len(stats))
	for id, s := range stats {
		out[id] = s
	}
	return out
}

// ValidateBanditKey reports why key cannot name a bandit model, or nil.
func ValidateBanditKey(key string) error {
	switch {
	case key == "":
		return errors.New("the bandit key is empty")
	case len(key) > maxBanditKeyBytes:
		return fmt.Errorf("the bandit key is longer than %d bytes", maxBanditKeyBytes)
	case !utf8.ValidString(key):
		return errors.New("the bandit key is not valid UTF-8")
	case strings.IndexFunc(key, unicode.IsControl) >= 0:
		return errors.New("the bandit key contains a control character")
	}
	return nil
}

// ValidateBanditModel reports the first reason model cannot be stored, or nil.
// Keys are checked in sorted order, so the same model always gets the same
// message.
func ValidateBanditModel(model evaluator.BanditModel) error {
	if strings.TrimSpace(model.Version) == "" {
		return errors.New("version is required: name the trained model, for example \"2026-10-17\"")
	}
	if len(model.Version) > maxModelVersionBytes {
		return fmt.Errorf("version is longer than %d bytes", maxModelVersionBytes)
	}
	if model.Algorithm != "" {
		if _, ok := knownBanditAlgorithms[model.Algorithm]; !ok {
			return fmt.Errorf("algorithm %q is not one of epsilon-greedy, thompson-sampling, ucb1", model.Algorithm)
		}
	}
	if model.PerAction == nil {
		return errors.New("perAction is required (an empty object means no observations yet)")
	}
	if err := validateActionStats("perAction", model.PerAction); err != nil {
		return err
	}
	for _, bucket := range sortedKeys(model.ContextualModels) {
		if bucket == "" {
			return errors.New("contextualModels has an empty bucket key")
		}
		stats := model.ContextualModels[bucket]
		if stats == nil {
			return fmt.Errorf("contextualModels[%q] must be an object of per-action statistics", bucket)
		}
		if err := validateActionStats(fmt.Sprintf("contextualModels[%q]", bucket), stats); err != nil {
			return err
		}
	}
	return nil
}

func validateActionStats(where string, stats map[string]evaluator.BanditActionStats) error {
	for _, id := range sortedKeys(stats) {
		s := stats[id]
		switch {
		case id == "":
			return fmt.Errorf("%s has an empty action id", where)
		case math.IsNaN(s.Mean) || math.IsInf(s.Mean, 0):
			return fmt.Errorf("%s[%q].mean must be a finite number", where, id)
		case math.IsNaN(s.Variance) || math.IsInf(s.Variance, 0) || s.Variance < 0:
			return fmt.Errorf("%s[%q].variance must be a finite number, zero or more", where, id)
		case s.Samples < 0:
			return fmt.Errorf("%s[%q].samples must be zero or more", where, id)
		}
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// DecodeBanditModel reads one model strictly: an unknown field, a value of the
// wrong type or trailing data is an error, so a typo cannot quietly load a
// model with no statistics.
func DecodeBanditModel(r io.Reader) (evaluator.BanditModel, error) {
	var model evaluator.BanditModel
	if err := decodeStrict(r, &model); err != nil {
		return evaluator.BanditModel{}, err
	}
	return model, nil
}

// ParseBanditModels decodes and validates a seed document: one JSON object
// mapping each bandit key to its model.
func ParseBanditModels(data []byte) (map[string]evaluator.BanditModel, error) {
	var models map[string]evaluator.BanditModel
	if err := decodeStrict(bytes.NewReader(data), &models); err != nil {
		return nil, err
	}
	if models == nil {
		return nil, errors.New("the document must be a JSON object mapping bandit keys to models")
	}
	for _, key := range sortedKeys(models) {
		if err := ValidateBanditKey(key); err != nil {
			return nil, fmt.Errorf("bandit %q: %w", key, err)
		}
		if err := ValidateBanditModel(models[key]); err != nil {
			return nil, fmt.Errorf("bandit %q: %w", key, err)
		}
	}
	return models, nil
}

// LoadBanditModelsFile reads and validates the seed file at path.
func LoadBanditModelsFile(path string) (map[string]evaluator.BanditModel, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxBanditModelsFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxBanditModelsFileBytes {
		return nil, fmt.Errorf("the file is larger than %d bytes", MaxBanditModelsFileBytes)
	}
	return ParseBanditModels(data)
}

func decodeStrict(r io.Reader, dst interface{}) error {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("unexpected data after the JSON value")
	}
	return nil
}
