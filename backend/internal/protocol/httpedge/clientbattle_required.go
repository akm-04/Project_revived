package httpedge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"regexp"
	"sort"

	"gxb.local/backend/v2/internal/foundation/ids"
)

// ClientBattleRequiredCode is the OTA hook's client-battle deferral control
// code (CLIENT_BATTLE_ROUTE_V3 ruling 14). It is not a message.lua toast: the
// hook intercepts it before the stock success and non-200 paths.
const ClientBattleRequiredCode int64 = 39901

// MaxClientBattleJobsPerReply bounds one 39901 reply (ruling 9's batch size).
const MaxClientBattleJobsPerReply = 8

// clientBattleStreamPolicy is the pinned client stream every job must name
// (CLIENT_BATTLE_ROUTE_V3 ruling 13).
const clientBattleStreamPolicy = "MRG32K3A_CLIENT_V1"

var (
	clientBattleEngineABI = regexp.MustCompile("^GXB_CLIENT_ENGINE_V[0-9]{1,4}$")
	clientBattleHash      = regexp.MustCompile("^[0-9a-f]{64}$")
)

// ClientBattleJob is one wire-ready job descriptor (CLIENT_BATTLE_ROUTE_V3
// ruling 7). The composition edge fills it from the typed domain deferral; the
// protocol layer owns the wire shape only and never imports the domain.
type ClientBattleJob struct {
	AttemptID         string
	Mode              string
	EngineABI         string
	CorpusID          string
	TransformID       string
	SnapshotHash      string
	PreparedInputHash string
	PreparedInput     json.RawMessage
	StreamPolicy      string
	Seed              [6]uint32
	DeadlineUnix      int64
}

// ClientBattleDeferral is the protocol-level deferral: the job batch the edge
// answers with 39901. Malformed marks descriptors the adapter could not pair or
// complete, so the edge refuses the whole batch instead of truncating it.
type ClientBattleDeferral struct {
	Jobs      []ClientBattleJob
	Malformed bool
}

type clientBattleStreamWire struct {
	Policy string    `json:"policy"`
	Seed   [6]uint32 `json:"seed"`
}

// clientBattleJobWire is ruling 7's job descriptor. Field order is the exact
// reply order the hook decodes; do not reorder without a wire revision.
type clientBattleJobWire struct {
	AttemptID         string                 `json:"attempt_id"`
	Mode              string                 `json:"mode"`
	EngineABI         string                 `json:"engine_abi"`
	CorpusID          string                 `json:"corpus_id"`
	TransformID       string                 `json:"transform_id"`
	SnapshotHash      string                 `json:"snapshot_hash"`
	PreparedInputHash string                 `json:"prepared_input_hash"`
	PreparedInput     json.RawMessage        `json:"prepared_input"`
	Stream            clientBattleStreamWire `json:"stream"`
	DeadlineUnix      int64                  `json:"deadline_unix"`
}

// clientBattleRequiredWire is the exact 39901 envelope. error_code is inside
// the body because the stock envelope carries it there and the hook reads it
// before either Backend.lua dispatch path.
type clientBattleRequiredWire struct {
	ErrorCode int64                 `json:"error_code"`
	Jobs      []clientBattleJobWire `json:"jobs"`
}

// clientBattleRequiredReply converts the protocol-level deferral the
// composition edge translated from the dispatcher's typed domain error into the
// 39901 reply (CLIENT_BATTLE_ROUTE_V3 ruling 14). matched is false when the
// response carries no deferral. overflow reports a programming error (more than
// the bounded batch, misaligned prepared inputs or an invalid descriptor); the
// caller answers a SERVER-safe refusal instead of truncating the batch.
func clientBattleRequiredReply(deferral *ClientBattleDeferral) (response Response, matched bool, overflow bool) {
	if deferral == nil {
		return Response{}, false, false
	}
	jobs, valid := clientBattleJobs(deferral)
	if !valid || len(jobs) == 0 || len(jobs) > MaxClientBattleJobsPerReply {
		log.Printf("client battle deferral overflow: %d jobs, valid=%v: never deliver an empty or truncated batch", len(jobs), valid)
		return Response{}, true, true
	}
	reply := clientBattleRequiredWire{ErrorCode: ClientBattleRequiredCode, Jobs: jobs}
	return Response{
		HTTPStatus: http.StatusOK,
		// Body carries the control code so the edge's success classifier and
		// undelivered-reply mark both treat this as a non-success control reply
		// (V3 ruling 14: a 39901 resend must reach its handler again). JSON is
		// the exact encoded job object.
		Body: map[string]any{"error_code": ClientBattleRequiredCode, "jobs": jobs},
		JSON: reply,
	}, true, false
}

// clientBattleJobs deduplicates by attempt, orders by canonical attempt id and
// validates every descriptor against ruling 7. One job is never persisted when
// its only delivery would be silently truncated.
func clientBattleJobs(deferral *ClientBattleDeferral) ([]clientBattleJobWire, bool) {
	if deferral.Malformed {
		return nil, false
	}
	byAttempt := map[ids.UUID]int{}
	jobs := []clientBattleJobWire{}
	for _, job := range deferral.Jobs {
		wire, attempt, valid := clientBattleJob(job)
		if !valid {
			return nil, false
		}
		if existing, seen := byAttempt[attempt]; seen {
			if string(jobs[existing].PreparedInput) != string(wire.PreparedInput) {
				return nil, false
			}
			continue
		}
		byAttempt[attempt] = len(jobs)
		jobs = append(jobs, wire)
	}
	sort.Slice(jobs, func(left, right int) bool { return jobs[left].AttemptID < jobs[right].AttemptID })
	return jobs, true
}

func clientBattleJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}'
}

func clientBattleJob(job ClientBattleJob) (clientBattleJobWire, ids.UUID, bool) {
	attempt, err := ids.ParseUUID(job.AttemptID)
	valid := err == nil && !attempt.IsZero() && job.Mode != "" && clientBattleEngineABI.MatchString(job.EngineABI) &&
		clientBattleHash.MatchString(job.CorpusID) && job.TransformID != "" && clientBattleHash.MatchString(job.SnapshotHash) &&
		clientBattleHash.MatchString(job.PreparedInputHash) && job.StreamPolicy == clientBattleStreamPolicy &&
		job.DeadlineUnix > 0 && len(job.PreparedInput) > 0 && json.Valid(job.PreparedInput) && clientBattleJSONObject(job.PreparedInput)
	if !valid {
		return clientBattleJobWire{}, ids.UUID{}, false
	}
	sum := sha256.Sum256(job.PreparedInput)
	if hex.EncodeToString(sum[:]) != job.PreparedInputHash {
		return clientBattleJobWire{}, ids.UUID{}, false
	}
	return clientBattleJobWire{
		AttemptID:         attempt.String(),
		Mode:              job.Mode,
		EngineABI:         job.EngineABI,
		CorpusID:          job.CorpusID,
		TransformID:       job.TransformID,
		SnapshotHash:      job.SnapshotHash,
		PreparedInputHash: job.PreparedInputHash,
		PreparedInput:     job.PreparedInput,
		Stream:            clientBattleStreamWire{Policy: job.StreamPolicy, Seed: job.Seed},
		DeadlineUnix:      job.DeadlineUnix,
	}, attempt, true
}
