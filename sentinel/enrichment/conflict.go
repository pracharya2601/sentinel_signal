// Conflict bubbling — pure function over a Payload.
//
// The LLM is responsible for per-field conflict detection (see the prompt
// in orchestrator.go: "If two tool calls produce DIFFERENT values for the
// same field, surface BOTH in a conflict.alternatives array"). This file
// does NOT redo that work — it just rolls the per-field conflict flags up
// into a single proposal-level boolean for the queue UI / steward filters.
//
// Rationale: keeping conflict logic in two places (LLM prompt + Go code)
// invites drift. The prompt is the contract; the scorer / persister only
// observes the result.
package enrichment

// HasConflict returns true if ANY field in the payload has a non-nil
// Conflict (i.e., the LLM surfaced alternative values during synthesis).
//
// This is the value stored in enrichment_proposals.has_conflict and shown
// as the "conflict" badge in the steward UI's proposal queue.
func HasConflict(p *Payload) bool {
	if p == nil {
		return false
	}
	for _, f := range p.Fields {
		if f.Conflict != nil && len(f.Conflict.Alternatives) > 0 {
			return true
		}
	}
	return false
}
