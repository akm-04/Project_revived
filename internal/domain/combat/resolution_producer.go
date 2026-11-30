package combat

// Resolution producers of CLIENT_BATTLE_ROUTE_V3 ruling 1. The producer names
// who computed the stored report; it is evidence of the Resolution and stays a
// separate field from Snapshot.ProducerProfile, which names the battle-input
// producer registry.
const (
	ResolutionProducerServerWorkerV1 = "SERVER_WORKER_V1"
	ResolutionProducerClientEngineV1 = "CLIENT_ENGINE_V1"
)

// DisplayedResolutionProducer is the producer every history, defender-log and
// admin reader displays. A resolution stored before the versioned evidence
// codec records no producer; every one of them was written by the server
// worker. A recorded client-engine producer is shown as recorded.
func DisplayedResolutionProducer(recorded string) string {
	if recorded == ResolutionProducerClientEngineV1 {
		return ResolutionProducerClientEngineV1
	}
	return ResolutionProducerServerWorkerV1
}
