package combat

import "testing"

// Every live mode keeps the legacy stream until its route conformance flags it,
// and the flag alone selects the client generator (CLIENT_BATTLE_ROUTE_V3).
func TestEveryModeDefaultsToLegacyStream(t *testing.T) {
	for _, registration := range modeRegistrations {
		if registration.ClientCapable {
			t.Fatalf("%s is client-capable before its conformance", registration.Key)
		}
		if policy := registration.EntropyPolicy(); policy != EntropyPolicyVersion {
			t.Fatalf("%s freezes %q", registration.Key, policy)
		}
	}
}

func TestClientCapableModeFreezesClientStream(t *testing.T) {
	flagged := MustMode(ModeTopFloor)
	flagged.ClientCapable = true
	if policy := flagged.EntropyPolicy(); policy != ClientEntropyPolicyVersion {
		t.Fatalf("flagged mode freezes %q", policy)
	}
	if MustMode(ModeTopFloor).ClientCapable {
		t.Fatal("the registry row changed instead of the test copy")
	}
}
