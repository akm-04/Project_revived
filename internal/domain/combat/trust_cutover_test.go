package combat

import (
	"fmt"
	"testing"
	"time"
)

// The new profile carries exactly ServerReport's mechanics: server resolution,
// no supersede, the same duplicate-terminal replay and terminal rule.
func TestServerIssuedProfileMechanicsMatchServerReport(t *testing.T) {
	start := time.Unix(1700000000, 0).UTC()
	if !ServerIssuedClientOrServer.Registered() {
		t.Fatal("the server-issued profile is not registered")
	}
	if ServerIssuedClientOrServer.ServerResolution() != ServerReport.ServerResolution() || !ServerIssuedClientOrServer.ServerResolution() {
		t.Fatal("the server-issued profile must be server-resolved like ServerReport")
	}
	if ServerIssuedClientOrServer.Supersedes() != ServerReport.Supersedes() || ServerIssuedClientOrServer.Supersedes() {
		t.Fatal("the server-issued profile must never supersede")
	}
	if ServerIssuedClientOrServer.SettlesValue() != ServerReport.SettlesValue() || !ServerIssuedClientOrServer.SettlesValue() {
		t.Fatal("the server-issued profile settles value")
	}
	attempt := fixtureAttemptEnvelope(start)
	attempt.TrustProfile = ServerIssuedClientOrServer
	if err := attempt.Validate(); err != nil {
		t.Fatal(err)
	}
	if !attempt.Runnable() {
		t.Fatal("a PENDING server-issued attempt must be runnable")
	}
	if _, err := attempt.Supersede(successorAttempt, start); err == nil {
		t.Fatal("a server-issued attempt was superseded")
	}
	if _, err := attempt.Attest("WIN", "receipt", start); err == nil {
		t.Fatal("a server-issued attempt was attested")
	}
	ready, err := attempt.Resolve(fmt.Sprintf("%064x", 8))
	if err != nil || ready.ResolverStatus != ResolverReady {
		t.Fatal("resolve", err)
	}
	if !ready.Replay.valid(ready.ResolverStatus) {
		t.Fatal("the stored-report replay answer must stay valid once resolved")
	}
	if _, err = ready.Terminate("WIN", "receipt", start); err != nil {
		t.Fatal("terminal", err)
	}
}

func TestServerIssuedTrustProfileFreezesInASnapshot(t *testing.T) {
	snapshot := fixtureSnapshot()
	snapshot.TrustProfile = ServerIssuedClientOrServer.ID
	snapshot.EntropyPolicy = ClientEntropyPolicyVersion
	if err := snapshot.Validate(); err != nil {
		t.Fatal(err)
	}
	raw, hash, err := snapshot.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeSnapshot(raw, hash)
	if err != nil || decoded.TrustProfile != ServerIssuedClientOrServer.ID || decoded.EntropyPolicy != ClientEntropyPolicyVersion {
		t.Fatalf("snapshot round trip: %+v %v", decoded, err)
	}
}

// A CLIENT_CAPABLE mode builds new attempts with the server-issued trust and
// keeps ServerReport as the accepted frozen trust of attempts opened before
// the flag. Every unflagged mode is untouched.
func TestClientCapableModeSelectsServerIssuedTrust(t *testing.T) {
	flagged := MustMode(ModeTopFloor)
	flagged.ClientCapable = true
	if trust := flagged.NewAttemptTrust(); trust != ServerIssuedClientOrServer {
		t.Fatalf("flagged mode builds %+v", trust)
	}
	if !flagged.AcceptsTrust(ServerIssuedClientOrServer) || !flagged.AcceptsTrust(ServerReport) {
		t.Fatal("a flagged mode must accept its new trust and the ServerReport legacy trust")
	}
	if flagged.AcceptsTrust(ClientSummaryAttested) {
		t.Fatal("a flagged mode accepted an unrelated trust")
	}
	if policy := flagged.EntropyPolicy(); policy != ClientEntropyPolicyVersion {
		t.Fatalf("flagged mode freezes %q", policy)
	}
	if flagged.Retention != MustMode(ModeTopFloor).Retention {
		t.Fatal("the cutover must not change the registered retention")
	}
	qualified := qualifiedClientCapable()
	for _, registration := range modeRegistrations {
		if registration.ClientCapable != qualified[registration.Key] {
			t.Fatalf("%s ClientCapable=%v, want %v", registration.Key, registration.ClientCapable, qualified[registration.Key])
		}
		if registration.ClientCapable {
			if registration.NewAttemptTrust() != ServerIssuedClientOrServer || !registration.AcceptsTrust(ServerReport) || !registration.AcceptsTrust(ServerIssuedClientOrServer) {
				t.Fatalf("%s is flagged but does not build and accept the server-issued trust", registration.Key)
			}
			continue
		}
		if registration.NewAttemptTrust() != registration.Trust || registration.AcceptsTrust(ServerIssuedClientOrServer) && registration.Trust != ServerReport {
			t.Fatalf("%s changed its trust while unflagged", registration.Key)
		}
	}
	serverIssued := MustMode(ModeTopFloor)
	serverIssued.Trust = ServerIssuedClientOrServer
	if err := validateModeRegistrations([]ModeRegistration{serverIssued}); err == nil {
		t.Fatal("a live row may not register the new profile without the flag")
	}
	superseding := MustMode(ModeTopFloor)
	superseding.Trust, superseding.OnChoiceChange = ServerIssuedClientOrServer, ChoiceSupersedes
	if err := validateModeRegistrations([]ModeRegistration{superseding}); err == nil {
		t.Fatal("a server-resolution profile may not supersede on a choice change")
	}
	attestedFlagged := MustMode(ModeCampaign)
	attestedFlagged.ClientCapable = true
	if err := validateModeRegistrations([]ModeRegistration{attestedFlagged}); err == nil {
		t.Fatal("a client-attested mode may not be client-capable")
	}
}

func TestDisplayedResolutionProducer(t *testing.T) {
	cases := map[string]string{
		"":                     ProducerServerWorkerV1,
		ProducerServerWorkerV1: ProducerServerWorkerV1,
		ProducerClientEngineV1: ProducerClientEngineV1,
		"UNRECORDED":           ProducerServerWorkerV1,
	}
	for recorded, want := range cases {
		if got := DisplayedResolutionProducer(recorded); got != want {
			t.Fatalf("displayed producer %q = %q, want %q", recorded, got, want)
		}
	}
}
