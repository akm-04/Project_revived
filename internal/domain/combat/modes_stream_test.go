package combat

import "testing"

// Every live mode keeps the legacy stream until its route conformance flags it,
// and the flag alone selects the client generator (CLIENT_BATTLE_ROUTE_V3).
func TestEveryModeFreezesTheStreamItsCapabilityDeclares(t *testing.T) {
	qualified := qualifiedClientCapable()
	for _, registration := range modeRegistrations {
		want := EntropyPolicyVersion
		if qualified[registration.Key] {
			want = ClientEntropyPolicyVersion
		}
		if policy := registration.EntropyPolicy(); policy != want {
			t.Fatalf("%s freezes %q, want %q", registration.Key, policy, want)
		}
	}
}

func TestClientCapableModeFreezesClientStream(t *testing.T) {
	flagged := MustMode(ModeArenaPlayoffs)
	flagged.ClientCapable = true
	if policy := flagged.EntropyPolicy(); policy != ClientEntropyPolicyVersion {
		t.Fatalf("flagged mode freezes %q", policy)
	}
	if MustMode(ModeArenaPlayoffs).ClientCapable {
		t.Fatal("the registry row changed instead of the test copy")
	}
}
