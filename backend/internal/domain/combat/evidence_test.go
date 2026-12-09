package combat

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// evidenceFixtureHash is the hash captured from the pre-upgrade legacy codec
// before the versioned decoder existed. It must never change.
const evidenceFixtureHash = "9dfefd3a5df56b2849a86e6ac395aef1d259565f995c8ad5cbfee691f8e3024a"

func evidenceFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "client_battle_route", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestResolutionEvidenceV1Fixture drives a record captured before the versioned
// codec through the real decoder: the legacy canonical bytes and hash stay
// byte-identical and the provenance defaults appear only in the read model.
func TestResolutionEvidenceV1Fixture(t *testing.T) {
	raw, report := evidenceFixture(t, "resolution_v1.json"), evidenceFixture(t, "report_v1.json")
	decoded, hash, err := DecodeResolution(ResolutionEvidenceV1, raw)
	if err != nil {
		t.Fatal(err)
	}
	if hash != evidenceFixtureHash {
		t.Fatalf("fixture hash %s, want %s", hash, evidenceFixtureHash)
	}
	canonical, again, err := decoded.CanonicalResolution(ResolutionEvidenceV1)
	if err != nil || canonical != hash {
		t.Fatalf("canonical hash %s err %v, want %s", canonical, err, hash)
	}
	if !bytes.Equal(again, raw) {
		t.Fatalf("canonical bytes changed: %s", again)
	}
	legacyHash, legacyRaw, err := decoded.Hash()
	if err != nil || legacyHash != hash || !bytes.Equal(legacyRaw, raw) {
		t.Fatalf("legacy Hash() moved: %s %v", legacyHash, err)
	}
	withoutEvidence, err := json.Marshal(decoded)
	if err != nil || !bytes.Equal(withoutEvidence, raw) {
		t.Fatalf("read-model fields entered the version-1 bytes: %s", withoutEvidence)
	}
	if decoded.EvidenceVersion != ResolutionEvidenceV1 || decoded.Producer != ProducerServerWorkerV1 ||
		decoded.StreamPolicy != EntropyPolicyVersion || decoded.EngineABI != EngineABINone {
		t.Fatalf("derived defaults %+v", decoded)
	}
	if decoded.ReportSHA256 != ReportHash(report) || decoded.ReportBytes != int64(len(report)) {
		t.Fatal("fixture report does not match its resolution")
	}
}

func versionTwoFixture(t *testing.T) Resolution {
	t.Helper()
	decoded, _, err := DecodeResolution(ResolutionEvidenceV1, evidenceFixture(t, "resolution_v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	decoded.EvidenceVersion = ResolutionEvidenceV2
	decoded.Producer = ProducerClientEngineV1
	decoded.StreamPolicy = clientStreamPolicy
	decoded.EngineABI = "GXB_CLIENT_ENGINE_V1"
	return decoded
}

// TestResolutionEvidenceV2BindsProvenance proves version 2 hashes the producer,
// the stream policy and the engine ABI explicitly: changing any one of them
// changes the evidence hash.
func TestResolutionEvidenceV2BindsProvenance(t *testing.T) {
	resolution := versionTwoFixture(t)
	baseHash, raw, err := resolution.CanonicalResolution(ResolutionEvidenceV2)
	if err != nil {
		t.Fatal(err)
	}
	if baseHash == evidenceFixtureHash {
		t.Fatal("version 2 has the version 1 hash")
	}
	decoded, hash, err := DecodeResolution(ResolutionEvidenceV2, raw)
	if err != nil || hash != baseHash {
		t.Fatalf("version 2 round trip: %s %v", hash, err)
	}
	if decoded.EvidenceVersion != ResolutionEvidenceV2 || decoded.Producer != ProducerClientEngineV1 ||
		decoded.StreamPolicy != clientStreamPolicy || decoded.EngineABI != "GXB_CLIENT_ENGINE_V1" {
		t.Fatalf("version 2 read model %+v", decoded)
	}
	tampered := []Resolution{resolution, resolution, resolution}
	tampered[0].Producer = ProducerServerWorkerV1
	tampered[1].StreamPolicy = EntropyPolicyVersion
	tampered[2].EngineABI = "GXB_CLIENT_ENGINE_V2"
	for position, changed := range tampered {
		otherHash, _, err := changed.CanonicalResolution(ResolutionEvidenceV2)
		if err != nil {
			t.Fatalf("field %d: %v", position, err)
		}
		if otherHash == baseHash {
			t.Fatalf("field %d is not hashed", position)
		}
	}
}

// verifyStored mirrors the store: a payload is accepted only when the decoder
// reproduces the row's stored evidence hash. A canonical but altered payload
// hashes differently, so a field tamper fails this check.
func verifyStored(version int, storedHash string, raw []byte) error {
	_, hash, err := DecodeResolution(version, raw)
	if err != nil {
		return err
	}
	if hash != storedHash {
		return ErrIntegrity
	}
	return nil
}

// TestResolutionEvidenceV2FieldTamperRejected changes one provenance field of
// an otherwise valid version-2 payload; each tamper must fail verification
// against the stored evidence hash.
func TestResolutionEvidenceV2FieldTamperRejected(t *testing.T) {
	baseHash, raw, err := versionTwoFixture(t).CanonicalResolution(ResolutionEvidenceV2)
	if err != nil {
		t.Fatal(err)
	}
	tampers := []struct {
		name   string
		before string
		after  string
	}{
		{"producer", "\"producer\":\"CLIENT_ENGINE_V1\"", "\"producer\":\"SERVER_WORKER_V1\""},
		{"stream_policy", "\"stream_policy\":\"MRG32K3A_CLIENT_V1\"", "\"stream_policy\":\"HMAC_SHA256_COUNTER_LUA_RANDOM_COMPAT_V1\""},
		{"engine_abi", "\"engine_abi\":\"GXB_CLIENT_ENGINE_V1\"", "\"engine_abi\":\"GXB_CLIENT_ENGINE_V2\""},
	}
	for _, tamper := range tampers {
		t.Run(tamper.name, func(t *testing.T) {
			changed := bytes.Replace(raw, []byte(tamper.before), []byte(tamper.after), 1)
			if bytes.Equal(changed, raw) {
				t.Fatalf("tamper did not change the payload")
			}
			if err := verifyStored(ResolutionEvidenceV2, baseHash, changed); !errors.Is(err, ErrIntegrity) {
				t.Fatalf("tampered %s accepted: %v", tamper.name, err)
			}
		})
	}
	unknownKey := bytes.Replace(raw, []byte("\"engine_abi\":"), []byte("\"extra\":1,\"engine_abi\":"), 1)
	if err := verifyStored(ResolutionEvidenceV2, baseHash, unknownKey); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("unknown key accepted: %v", err)
	}
}

// TestResolutionEvidenceVersionMismatchRejected keeps the two codecs apart: a
// version-1 record carries no provenance bytes and a version-2 payload cannot
// be read as legacy.
func TestResolutionEvidenceVersionMismatchRejected(t *testing.T) {
	legacyRaw := evidenceFixture(t, "resolution_v1.json")
	if _, _, err := DecodeResolution(ResolutionEvidenceV2, legacyRaw); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("version 1 payload accepted as version 2: %v", err)
	}
	_, modernRaw, err := versionTwoFixture(t).CanonicalResolution(ResolutionEvidenceV2)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecodeResolution(ResolutionEvidenceV1, modernRaw); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("version 2 payload accepted as version 1: %v", err)
	}
	tamperedLegacy := bytes.Replace(legacyRaw, []byte("\"frames\":1234"), []byte("\"frames\":4321"), 1)
	if err := verifyStored(ResolutionEvidenceV1, evidenceFixtureHash, tamperedLegacy); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("tampered version 1 payload accepted: %v", err)
	}
	if _, _, err := DecodeResolution(7, legacyRaw); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("unknown evidence version accepted: %v", err)
	}
}

// TestResolutionEvidenceProvenanceValidation refuses an unregistered producer,
// stream policy or engine ABI before any bytes are written.
func TestResolutionEvidenceProvenanceValidation(t *testing.T) {
	for _, provenance := range []ResolutionProvenance{
		{Producer: "SERVER_WORKER_V2", StreamPolicy: clientStreamPolicy, EngineABI: EngineABINone},
		{Producer: ProducerClientEngineV1, StreamPolicy: "MRG32K3A_CLIENT_V2", EngineABI: EngineABINone},
		{Producer: ProducerClientEngineV1, StreamPolicy: clientStreamPolicy, EngineABI: "GXB_CLIENT_ENGINE_LATEST"},
		{Producer: ProducerClientEngineV1, StreamPolicy: clientStreamPolicy, EngineABI: "GXB_CLIENT_ENGINE_V12345"},
	} {
		if provenance.Validate() == nil {
			t.Fatalf("unregistered provenance accepted: %+v", provenance)
		}
	}
	valid := ResolutionProvenance{Producer: ProducerServerWorkerV1, StreamPolicy: EntropyPolicyVersion, EngineABI: EngineABINone}
	if valid.Validate() != nil {
		t.Fatal("registered provenance refused")
	}
}
