package combat

import d "gxb.local/backend/v2/internal/domain/combat"

// Producer is the resolution producer a history, defender-log or admin reader
// displays. The version-1 evidence codec stores no producer field, so every
// existing resolution reads SERVER_WORKER_V1 (CLIENT_BATTLE_ROUTE_V3 ruling 1);
// the version-2 codec records it on the Resolution.
func (r Resolved) Producer() string {
	return d.DisplayedResolutionProducer("")
}
