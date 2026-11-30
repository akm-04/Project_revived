package combat

import (
	"errors"
	"fmt"
	"time"

	"gxb.local/backend/v2/internal/foundation/ids"
)

// ErrClientBattleRequired is the typed deferral a player-started battle
// request answers when the client must run the issued jobs
// (CLIENT_BATTLE_ROUTE_V3 ruling 2). It is never retryable: no handler may
// translate it to ErrResolverRetryable, ErrWorkerSaturated, ErrResolverPermanent
// or a NotReady refusal.
var ErrClientBattleRequired = errors.New("combat: client battle required")

// ClientBattleRequiredError carries the issued job descriptors the request
// reply will deliver. It matches ErrClientBattleRequired through errors.Is
// and is found through errors.Join and %w wrapping.
type ClientBattleRequiredError struct {
	Jobs []Job
}

func (err *ClientBattleRequiredError) Error() string {
	return fmt.Sprintf("combat: client battle required (%d jobs)", len(err.Jobs))
}

func (err *ClientBattleRequiredError) Is(target error) bool {
	return target == ErrClientBattleRequired
}

// Job is one issued client battle job as ruling 7 describes it. The prepared
// input itself is not stored: the pinned transform rebuilds it from the frozen
// attempt and it must hash to PreparedInputHash.
type Job struct {
	AttemptID         ids.UUID
	Mode              string
	EngineABI         string
	CorpusID          string
	TransformID       string
	SnapshotHash      string
	PreparedInputHash string
	StreamPolicy      string
	Seed              [6]uint32
	Deadline          time.Time
}

// Validate checks the persisted job fields. It does not inspect prepared
// input bytes, which are rebuilt rather than persisted.
func (j Job) Validate() error {
	if j.AttemptID.IsZero() || j.Mode == "" || len(j.Mode) > 64 || !engineABIPattern.MatchString(j.EngineABI) ||
		!validHash(j.CorpusID) || j.TransformID == "" || len(j.TransformID) > 128 ||
		!validHash(j.SnapshotHash) || !validHash(j.PreparedInputHash) ||
		j.StreamPolicy != clientStreamPolicy || j.Deadline.IsZero() {
		return ErrInvalid
	}
	return nil
}
