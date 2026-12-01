package stockruntime

import (
	"testing"

	"gxb.local/backend/v2/internal/domain/identity"
	domainrt "gxb.local/backend/v2/internal/domain/realtimeauth"
	"gxb.local/backend/v2/internal/foundation/ids"
)

func TestNewestBenchSessionPicksTheNewestGeneration(t *testing.T) {
	account, err := ids.ParseUUID("11111111-1111-4111-8111-111111111111")
	if err != nil {
		t.Fatal(err)
	}
	accountID, err := identity.AccountIDFrom(account)
	if err != nil {
		t.Fatal(err)
	}
	makeActor := func(contextUUID, sessionUUID string) identity.ActorContext {
		context, err := ids.ParseUUID(contextUUID)
		if err != nil {
			t.Fatal(err)
		}
		session, err := ids.ParseUUID(sessionUUID)
		if err != nil {
			t.Fatal(err)
		}
		contextID, _ := identity.ContextIDFrom(context)
		sessionID, _ := identity.SessionIDFrom(session)
		return identity.ActorContext{AccountID: accountID, AccountUID: identity.AccountUID("20000007"), SessionID: sessionID,
			ContextID: contextID, LogicalServerID: 1, PlayerID: 100004, ContextGeneration: 3, SessionLivenessVersion: 4, ContextLivenessVersion: 5}
	}
	registry := NewConnectionRegistry()
	older := makeActor("33333333-3333-4333-8333-333333333331", "22222222-2222-4222-8222-222222222221")
	newer := makeActor("33333333-3333-4333-8333-333333333332", "22222222-2222-4222-8222-222222222222")
	writerOld, _, clientOld := newRegistryPipeWriter(t)
	defer clientOld.Close()
	writerNew, _, clientNew := newRegistryPipeWriter(t)
	defer clientNew.Close()
	handleOld, err := registry.Replace(domainrt.Admission{Role: domainrt.World, RoomID: 1, Actor: older}, writerOld)
	if err != nil {
		t.Fatal(err)
	}
	handleNew, err := registry.Replace(domainrt.Admission{Role: domainrt.World, RoomID: 1, Actor: newer}, writerNew)
	if err != nil {
		t.Fatal(err)
	}
	handles := registry.ByAccountRole(accountID, domainrt.World)
	if len(handles) != 2 {
		t.Fatalf("handles %d", len(handles))
	}
	chosen, ok := newestBenchSession(handles)
	if !ok {
		t.Fatal("no session")
	}
	meta, _ := chosen.Metadata()
	if meta.ContextID != newer.ContextID {
		t.Fatalf("newestBenchSession picked context %s, want the newer %s", meta.ContextID.UUID().String(), newer.ContextID.UUID().String())
	}
	olderMeta, _ := handleOld.Metadata()
	t.Logf("old generation %d new generation %d", olderMeta.RegistryGeneration, meta.RegistryGeneration)
	_ = handleNew
}
