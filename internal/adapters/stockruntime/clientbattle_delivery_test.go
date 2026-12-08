package stockruntime

import (
	"encoding/json"
	"net/http"
	"testing"

	appcombat "gxb.local/backend/v2/internal/application/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
)

// clientBattleDeliveryFake is the combat service plus the optional harness
// delivery port the dispatcher type-asserts.
type clientBattleDeliveryFake struct {
	*clientBattleFakeService
	plan         appcombat.DeliveryRequestPlan
	planned      bool
	attemptIDs   []ids.UUID
	observations []appcombat.DeliveryRequestObservation
}

func (fake *clientBattleDeliveryFake) PlanClientBattleDelivery(attemptIDs []ids.UUID) (appcombat.DeliveryRequestPlan, bool) {
	fake.attemptIDs = append([]ids.UUID(nil), attemptIDs...)
	return fake.plan, fake.planned
}

func (fake *clientBattleDeliveryFake) RecordClientBattleDelivery(plan appcombat.DeliveryRequestPlan, observation appcombat.DeliveryRequestObservation) {
	fake.observations = append(fake.observations, observation)
}

func clientBattleDeliveryBatchPayload(t *testing.T) []byte {
	t.Helper()
	first := clientBattleUploadFields()
	second := clientBattleUploadFields()
	second["attempt_id"] = "87654321-4321-4321-8321-876543218765"
	raw, err := json.Marshal(map[string]any{"mid": 9901, "uploads": []any{first, second}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func newClientBattleDeliveryFake(t *testing.T, plan appcombat.DeliveryRequestPlan) (*clientBattleDeliveryFake, ClientBattleUploadDispatcher) {
	t.Helper()
	actor := clientBattleTestActor(t)
	fake := &clientBattleDeliveryFake{
		clientBattleFakeService: &clientBattleFakeService{state: appcombat.ClientUploadStored},
		plan:                    plan, planned: true,
	}
	return fake, ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: fake}
}

func TestClientBattleDeliveryInjectedRetryableError(t *testing.T) {
	fake, dispatcher := newClientBattleDeliveryFake(t, appcombat.DeliveryRequestPlan{Bench: true, Fault: appcombat.DeliveryFaultRetryableError})
	response := clientBattleDispatch(dispatcher, clientBattleDeliveryBatchPayload(t), "bearer")
	if response.HTTPStatus != http.StatusServiceUnavailable || response.Body["error_code"] != int64(35033) {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	if fake.calls != 0 {
		t.Fatalf("a retryable fault stored %d entries", fake.calls)
	}
	if len(fake.observations) != 1 || fake.observations[0].Results != 2 || fake.observations[0].Fault != appcombat.DeliveryFaultRetryableError {
		t.Fatalf("observations %+v", fake.observations)
	}
	if len(fake.attemptIDs) != 2 {
		t.Fatalf("plan attempt ids %v", fake.attemptIDs)
	}
}

func TestClientBattleDeliveryInjectedDropReply(t *testing.T) {
	fake, dispatcher := newClientBattleDeliveryFake(t, appcombat.DeliveryRequestPlan{Bench: true, Fault: appcombat.DeliveryFaultDropReply})
	response := clientBattleDispatch(dispatcher, clientBattleDeliveryBatchPayload(t), "bearer")
	if response.HTTPStatus != http.StatusServiceUnavailable || response.Body["error_code"] != int64(35033) {
		t.Fatalf("response=%d %#v", response.HTTPStatus, response.Body)
	}
	if fake.calls != 2 {
		t.Fatalf("a dropped reply stored %d of 2 entries", fake.calls)
	}
	if len(fake.observations) != 1 || fake.observations[0].Results != 2 || fake.observations[0].Fault != appcombat.DeliveryFaultDropReply {
		t.Fatalf("observations %+v", fake.observations)
	}
}

func TestClientBattleDeliveryInjectedPartialAck(t *testing.T) {
	fake, dispatcher := newClientBattleDeliveryFake(t, appcombat.DeliveryRequestPlan{Bench: true, Fault: appcombat.DeliveryFaultPartialAck, AckLimit: 1})
	response := clientBattleDispatch(dispatcher, clientBattleDeliveryBatchPayload(t), "bearer")
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("status=%d body=%#v", response.HTTPStatus, response.Body)
	}
	results, _ := response.Body["results"].([]clientBattleResult)
	if len(results) != 1 {
		t.Fatalf("acknowledged %d results, want the first half only: %#v", len(results), response.Body["results"])
	}
	if fake.calls != 2 {
		t.Fatalf("partial ack processed %d entries", fake.calls)
	}
	if len(fake.observations) != 1 || fake.observations[0].Results != 2 || len(fake.observations[0].States) != 2 {
		t.Fatalf("observations %+v", fake.observations)
	}
}

func TestClientBattleDeliveryNoBenchPortKeepsOldShape(t *testing.T) {
	actor := clientBattleTestActor(t)
	service := &clientBattleFakeService{state: appcombat.ClientUploadStored}
	dispatcher := ClientBattleUploadDispatcher{Authority: clientBattleFakeAuthority{actor: actor}, Service: service}
	response := clientBattleDispatch(dispatcher, clientBattleDeliveryBatchPayload(t), "bearer")
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("status=%d body=%#v", response.HTTPStatus, response.Body)
	}
	results, _ := response.Body["results"].([]clientBattleResult)
	if len(results) != 2 {
		t.Fatalf("results %#v", response.Body["results"])
	}
	if service.calls != 2 {
		t.Fatalf("calls %d", service.calls)
	}
}
