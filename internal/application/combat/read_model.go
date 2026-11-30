package combat

import d "gxb.local/backend/v2/internal/domain/combat"

// Producer is the resolution producer a history, defender-log or admin reader
// displays; the evidence codec defaults version-1 rows to SERVER_WORKER_V1.
func (r Resolved) Producer() string {
	return d.DisplayedResolutionProducer(r.Resolution.Producer)
}
