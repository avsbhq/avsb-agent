// Package store holds the agent's in-memory state: runtime overrides,
// sticky assignments and learned bandit models (banditmodels.go). Lives in
// the process; intentionally not persisted because the gateway is a
// stateless sidecar.
package store

import (
	"sync"

	"github.com/avsbhq/avsb-agent/internal/evaluator"
)

// Store is the agent-local state container.
type Store struct {
	mu               sync.RWMutex
	userOverrides    map[string]map[string]string                     // userId → flagKey → variationKey
	globalOverrides  map[string]string                                // flagKey → variationKey
	stickyAssignment map[string]map[string]evaluator.StickyAssignment // userId → flagKey → assignment
	banditModels     *BanditModelStore                                // banditKey → learned model, own lock
}

// New returns an empty Store.
func New() *Store {
	return &Store{
		userOverrides:    map[string]map[string]string{},
		globalOverrides:  map[string]string{},
		stickyAssignment: map[string]map[string]evaluator.StickyAssignment{},
		banditModels:     NewBanditModelStore(nil),
	}
}

// BanditModels returns the store's learned bandit models. A Store built
// without New has none, and the evaluator then serves cold-start decisions.
func (s *Store) BanditModels() *BanditModelStore {
	return s.banditModels
}

// SetUserOverride pins a (userId, flagKey) pair to a variation.
func (s *Store) SetUserOverride(userID, flagKey, variationKey string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.userOverrides[userID]
	if !ok {
		m = map[string]string{}
		s.userOverrides[userID] = m
	}
	m[flagKey] = variationKey
}

// SetGlobalOverride pins a flag for every user (until cleared).
func (s *Store) SetGlobalOverride(flagKey, variationKey string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.globalOverrides[flagKey] = variationKey
}

// SnapshotOverrides returns deep copies of both override maps. The
// returned maps are owned by the caller.
func (s *Store) SnapshotOverrides() (
	user map[string]map[string]string,
	global map[string]string,
) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	user = make(map[string]map[string]string, len(s.userOverrides))
	for u, flags := range s.userOverrides {
		dup := make(map[string]string, len(flags))
		for k, v := range flags {
			dup[k] = v
		}
		user[u] = dup
	}
	global = make(map[string]string, len(s.globalOverrides))
	for k, v := range s.globalOverrides {
		global[k] = v
	}
	return user, global
}

// LookupSticky returns the sticky assignment for (userId, flagKey).
func (s *Store) LookupSticky(userID, flagKey string) (evaluator.StickyAssignment, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.stickyAssignment[userID]
	if !ok {
		return evaluator.StickyAssignment{}, false
	}
	a, ok := m[flagKey]
	return a, ok
}

// SaveSticky writes one assignment.
func (s *Store) SaveSticky(userID, flagKey string, a evaluator.StickyAssignment) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.stickyAssignment[userID]
	if !ok {
		m = map[string]evaluator.StickyAssignment{}
		s.stickyAssignment[userID] = m
	}
	m[flagKey] = a
}
