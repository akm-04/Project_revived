package combat

// DisplayedResolutionProducer is the producer every history, defender-log and
// admin reader displays (CLIENT_BATTLE_ROUTE_V3 ruling 1). It stays separate
// from Snapshot.ProducerProfile. A resolution with no recorded producer was
// written by the server worker; a recorded client-engine producer is shown as
// recorded.
func DisplayedResolutionProducer(recorded string) string {
	if recorded == ProducerClientEngineV1 {
		return ProducerClientEngineV1
	}
	return ProducerServerWorkerV1
}
