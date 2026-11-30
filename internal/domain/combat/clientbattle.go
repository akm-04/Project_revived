package combat

import (
	"encoding/json"
	"errors"
	"fmt"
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
	Jobs []ClientJob
	// PreparedInputs[i] is the canonical transformed resolver input of Jobs[i]
	// (ruling 7); it is rebuilt at issue and never persisted.
	PreparedInputs []json.RawMessage
}

func (err *ClientBattleRequiredError) Error() string {
	return fmt.Sprintf("combat: client battle required (%d jobs)", len(err.Jobs))
}

func (err *ClientBattleRequiredError) Is(target error) bool {
	return target == ErrClientBattleRequired
}
