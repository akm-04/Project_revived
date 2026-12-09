package socialrecall

import "time"

// ReturningEligible reports whether a player may confirm the summoner who
// brought them back (MID 2730): the owner already holds a recall task that
// targets them, or their last offline transition is older than the limit that
// qualifies a recall target in CanStart.
func ReturningEligible(summoned bool, lastSeenAt time.Time, limits Limits, at time.Time) bool {
	if summoned {
		return true
	}
	if limits.Validate() != nil {
		return false
	}
	seen, seenOK := canonicalTime(lastSeenAt)
	observed, observedOK := canonicalTime(at)
	if !seenOK || !observedOK || seen.After(observed) {
		return false
	}
	return observed.Sub(seen) > limits.RequiredOffline
}
