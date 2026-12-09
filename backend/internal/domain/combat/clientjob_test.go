package combat

import (
	"testing"
	"time"

	"gxb.local/backend/v2/internal/foundation/ids"
)

func clientJobFixture(t *testing.T) ClientJob {
	t.Helper()
	attemptID, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	issued := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	return ClientJob{
		AttemptID:         attemptID,
		Mode:              string(ModeTopFloor),
		EngineABI:         ClientEngineABI,
		CorpusID:          "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		TransformID:       NoBattleTransform,
		SnapshotHash:      "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		PreparedInputHash: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		StreamPolicy:      ClientEntropyPolicyVersion,
		Seed:              [6]uint32{1, 2, 3, 4, 5, 6},
		IssuedAt:          issued,
		Deadline:          issued.Add(30 * time.Second),
		State:             ClientJobIssued,
	}
}

// TestClientJobFallbackNoneIsDurable pins ruling 3's widened job validation: a
// declined or expired job accepts NONE exactly where it accepts SERVER, and an
// unknown value stays refused.
func TestClientJobFallbackNoneIsDurable(t *testing.T) {
	declined := clientJobFixture(t)
	declined.State, declined.Fallback, declined.DeclineReason = ClientJobDeclined, ClientBattleFallbackNone, DeclineTimeout
	if err := declined.Validate(); err != nil {
		t.Fatalf("a NONE decline was refused: %v", err)
	}
	expired := clientJobFixture(t)
	expired.State, expired.Fallback, expired.ExpiryReason = ClientJobExpired, ClientBattleFallbackNone, "deadline"
	if err := expired.Validate(); err != nil {
		t.Fatalf("a NONE expiry was refused: %v", err)
	}
	unknown := declined
	unknown.Fallback = "MAYBE"
	if err := unknown.Validate(); err == nil {
		t.Fatal("an unknown fallback was accepted")
	}
	missing := declined
	missing.Fallback = ""
	if err := missing.Validate(); err == nil {
		t.Fatal("a decline without a fallback was accepted")
	}
}

func TestClientJobTransitionAcceptsNoFallback(t *testing.T) {
	engineMS := int64(120)
	declined := ClientJobTransition{From: ClientJobIssued, To: ClientJobDeclined, Fallback: ClientBattleFallbackNone, DeclineReason: DeclineRuntimeError, EngineMS: &engineMS}
	if err := declined.Validate(); err != nil {
		t.Fatalf("NONE decline transition refused: %v", err)
	}
	expired := ClientJobTransition{From: ClientJobIssued, To: ClientJobExpired, Fallback: ClientBattleFallbackNone, ExpiryReason: "deadline"}
	if err := expired.Validate(); err != nil {
		t.Fatalf("NONE expiry transition refused: %v", err)
	}
	unknown := declined
	unknown.Fallback = "MAYBE"
	if err := unknown.Validate(); err == nil {
		t.Fatal("an unknown transition fallback was accepted")
	}
}
