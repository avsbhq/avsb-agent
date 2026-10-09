package evaluator

// excludedByAllocation is the traffic-allocation gate shared by ab_test and
// targeted_delivery rules, mirroring allocationExclusion in
// packages/avsb-core/src/evaluate.ts. It reports whether the context falls
// OUTSIDE the rule's allocation.
//
// A nil TrafficAllocation means no gate, and so does a field missing from an
// old datafile, which decodes to nil.
//
// One hash input serves both rule types, hashValue + flagKey + "__" + ruleID,
// so a visitor's rollout membership through the agent matches every SDK and
// does not move when a rule changes type. The threshold is a FLOAT comparison
// against the raw product, never a truncated integer: a 0.12345 rollout puts it
// at 1234.5, and bucket 1234 is inside.
func excludedByAllocation(rule *Rule, hashValue, flagKey string) bool {
	if rule.TrafficAllocation == nil {
		return false
	}
	bucket := MurmurHash3(hashValue+flagKey+"__"+rule.ID, 0) % 10000
	return float64(bucket) >= *rule.TrafficAllocation*10000
}
