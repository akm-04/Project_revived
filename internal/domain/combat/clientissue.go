package combat

import (
	"encoding/json"
	"time"
)

// ClientEngineABI is the one client battle engine ABI the server accepts
// (CLIENT_BATTLE_ROUTE_V3 ruling 8; lead ruling 2026-11-30: the accepted set is
// exactly this code constant). Changing any engine file bumps the ABI.
const ClientEngineABI = "GXB_CLIENT_ENGINE_V13"

// AcceptedClientEngineABI reports the ruling-8 accepted set. A declaration
// outside it means SERVER, never a guessed intent.
func AcceptedClientEngineABI(abi string) bool {
	return abi == ClientEngineABI
}

// NoBattleTransform names a prepared input whose registered mode applies no
// battle transform. It keeps the job's transform_id non-empty and pinned, so a
// redeploy that changes or removes a transform still refuses to re-issue.
const NoBattleTransform = "NONE"

// PreparedInput is the canonical transformed resolver input of one frozen
// attempt (CLIENT_BATTLE_ROUTE_V3 ruling 7): the registered transform id, the
// canonical JSON the engine consumes and its sha256. The JSON itself is carried
// by the reply and never persisted; the job stores only the hash.
type PreparedInput struct {
	TransformID string
	Canonical   json.RawMessage
	Hash        string
}

// ClientJobWindow is the issue window of one tuning document plus the ruling-3
// safety margin the attempt's result deadline must still leave.
func ClientJobWindow(deadlineSeconds int) time.Duration {
	return time.Duration(deadlineSeconds)*time.Second + 5*time.Second
}
