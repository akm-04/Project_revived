package combat

import (
	"bytes"
	"encoding/json"
	"regexp"
)

// Evidence versions of a stored Resolution (CLIENT_BATTLE_ROUTE_V3 ruling 11).
// Version 1 is the legacy SERVER worker payload; its bytes and hash are frozen.
// Version 2 hashes the producer, stream policy and engine ABI explicitly.
const (
	ResolutionEvidenceV1 = 1
	ResolutionEvidenceV2 = 2
)

// Resolution producers recorded by version 2 evidence.
const (
	ProducerServerWorkerV1 = "SERVER_WORKER_V1"
	ProducerClientEngineV1 = "CLIENT_ENGINE_V1"
	// EngineABINone is the derived engine ABI of a version-1 record, which
	// predates the client engine.
	EngineABINone = "none"
	// clientStreamPolicy is the client engine's pinned stream (ruling 13). The
	// stream implementation is a separate leaf; the codec accepts its name.
	clientStreamPolicy = "MRG32K3A_CLIENT_V1"
)

var (
	engineABIPattern = regexp.MustCompile("^GXB_CLIENT_ENGINE_V[0-9]{1,4}$")
	hashPattern      = regexp.MustCompile("^[0-9a-f]{64}$")
)

// ResolutionProvenance is the evidence a version-2 resolution hashes explicitly. A
// version-1 record stores no such bytes: its read model derives these defaults
// only after the legacy canonical bytes and hash verify.
type ResolutionProvenance struct {
	Producer     string `json:"producer"`
	StreamPolicy string `json:"stream_policy"`
	EngineABI    string `json:"engine_abi"`
}

func (p ResolutionProvenance) Validate() error {
	if p.Producer != ProducerServerWorkerV1 && p.Producer != ProducerClientEngineV1 {
		return ErrIntegrity
	}
	if p.StreamPolicy != EntropyPolicyVersion && p.StreamPolicy != clientStreamPolicy {
		return ErrIntegrity
	}
	if p.EngineABI != EngineABINone && !engineABIPattern.MatchString(p.EngineABI) {
		return ErrIntegrity
	}
	return nil
}

type resolutionV2 struct {
	Resolution
	ResolutionProvenance
}

// CanonicalResolution returns the canonical bytes and hash of the given
// evidence version. Version 1 is the legacy codec unchanged; version 2 appends
// the provenance fields to the same payload, so both hash every base field and
// version 2 additionally binds the three provenance fields.
func (r Resolution) CanonicalResolution(version int) (string, []byte, error) {
	if version == ResolutionEvidenceV1 {
		return r.Hash()
	}
	if version != ResolutionEvidenceV2 {
		return "", nil, ErrIntegrity
	}
	provenance := ResolutionProvenance{Producer: r.Producer, StreamPolicy: r.StreamPolicy, EngineABI: r.EngineABI}
	if err := provenance.Validate(); err != nil {
		return "", nil, err
	}
	raw, err := json.Marshal(resolutionV2{Resolution: r, ResolutionProvenance: provenance})
	if err != nil {
		return "", nil, ErrIntegrity
	}
	return ReportHash(raw), raw, nil
}

// DecodeResolution decodes a stored resolution of the given evidence version
// and verifies that its canonical bytes reproduce raw exactly. Version 1 is
// verified with the legacy codec; a version-2 payload must carry a registered
// producer, stream policy and engine ABI. The derived provenance defaults of a
// version-1 record are set only after verification.
func DecodeResolution(version int, raw []byte) (Resolution, string, error) {
	var r Resolution
	var provenance ResolutionProvenance
	switch version {
	case ResolutionEvidenceV1:
		if err := json.Unmarshal(raw, &r); err != nil {
			return Resolution{}, "", ErrIntegrity
		}
		provenance = ResolutionProvenance{Producer: ProducerServerWorkerV1, StreamPolicy: EntropyPolicyVersion, EngineABI: EngineABINone}
	case ResolutionEvidenceV2:
		var payload resolutionV2
		if err := json.Unmarshal(raw, &payload); err != nil || payload.ResolutionProvenance.Validate() != nil {
			return Resolution{}, "", ErrIntegrity
		}
		r, provenance = payload.Resolution, payload.ResolutionProvenance
	default:
		return Resolution{}, "", ErrIntegrity
	}
	r.EvidenceVersion, r.Producer, r.StreamPolicy, r.EngineABI = version, provenance.Producer, provenance.StreamPolicy, provenance.EngineABI
	hash, canonical, err := r.CanonicalResolution(version)
	if err != nil || !bytes.Equal(canonical, raw) {
		return Resolution{}, "", ErrIntegrity
	}
	return r, hash, nil
}

// validHash reports whether value is one lowercase hex SHA-256 digest.
func validHash(value string) bool { return hashPattern.MatchString(value) }

// ValidEngineABI reports the ruling-3 engine ABI grammar (GXB_CLIENT_ENGINE_V<n>).
func ValidEngineABI(value string) bool { return engineABIPattern.MatchString(value) }

// ValidHash reports the canonical lowercase hex64 shape used by corpus ids,
// snapshot hashes and prepared-input hashes.
func ValidHash(value string) bool { return validHash(value) }

// ValidCorpusID reports the frozen corpus shape: one lowercase hex64.
func ValidCorpusID(value string) bool { return validHash(value) }
