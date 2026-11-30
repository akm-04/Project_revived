package httpedge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"sort"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
)

// ClientBattleRequiredCode is the OTA hook's client-battle deferral control
// code (CLIENT_BATTLE_ROUTE_V3 ruling 14). It is not a message.lua toast: the
// hook intercepts it before the stock success and non-200 paths.
const ClientBattleRequiredCode int64 = 39901

// MaxClientBattleJobsPerReply bounds one 39901 reply (ruling 9's batch size).
const MaxClientBattleJobsPerReply = 8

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

// clientBattleRequiredReply converts the typed deferral a MID handler returned
// into the 39901 reply (CLIENT_BATTLE_ROUTE_V3 ruling 14). matched is false for
// every other error. overflow reports a programming error (more than the
// bounded batch, misaligned prepared inputs or an invalid descriptor); the
// caller answers a SERVER-safe refusal instead of truncating the batch.
func clientBattleRequiredReply(cause error) (response Response, matched bool, overflow bool) {
	deferrals := clientBattleDeferrals(cause)
	if len(deferrals) == 0 {
		return Response{}, false, false
	}
	jobs, valid := clientBattleJobs(deferrals)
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

// clientBattleDeferrals collects every typed deferral in an error tree, so a
// wave that joins several attempts into one request still yields one batch.
func clientBattleDeferrals(err error) []*d.ClientBattleRequiredError {
	var found []*d.ClientBattleRequiredError
	var visit func(error, int)
	visit = func(current error, depth int) {
		if current == nil || depth > 64 {
			return
		}
		if required, ok := current.(*d.ClientBattleRequiredError); ok {
			found = append(found, required)
			return
		}
		if joined, ok := current.(interface{ Unwrap() []error }); ok {
			for _, child := range joined.Unwrap() {
				visit(child, depth+1)
			}
			return
		}
		if wrapped, ok := current.(interface{ Unwrap() error }); ok {
			visit(wrapped.Unwrap(), depth+1)
		}
	}
	visit(err, 0)
	return found
}

// clientBattleJobs deduplicates by attempt, orders by canonical attempt id and
// validates every descriptor against ruling 7. One job is never persisted when
// its only delivery would be silently truncated.
func clientBattleJobs(deferrals []*d.ClientBattleRequiredError) ([]clientBattleJobWire, bool) {
	byAttempt := map[ids.UUID]int{}
	jobs := []clientBattleJobWire{}
	for _, deferral := range deferrals {
		if len(deferral.Jobs) != len(deferral.PreparedInputs) {
			return nil, false
		}
		for index, job := range deferral.Jobs {
			wire, valid := clientBattleJob(job, deferral.PreparedInputs[index])
			if !valid {
				return nil, false
			}
			if existing, seen := byAttempt[job.AttemptID]; seen {
				if string(jobs[existing].PreparedInput) != string(wire.PreparedInput) {
					return nil, false
				}
				continue
			}
			byAttempt[job.AttemptID] = len(jobs)
			jobs = append(jobs, wire)
		}
	}
	sort.Slice(jobs, func(left, right int) bool { return jobs[left].AttemptID < jobs[right].AttemptID })
	return jobs, true
}

func clientBattleJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}'
}

func clientBattleJob(job d.ClientJob, prepared json.RawMessage) (clientBattleJobWire, bool) {
	valid := !job.AttemptID.IsZero() && job.Mode != "" && d.ValidEngineABI(job.EngineABI) &&
		d.ValidCorpusID(job.CorpusID) && job.TransformID != "" && d.ValidHash(job.SnapshotHash) &&
		d.ValidHash(job.PreparedInputHash) && job.StreamPolicy == d.ClientEntropyPolicyVersion &&
		job.Deadline.Unix() > 0 && len(prepared) > 0 && json.Valid(prepared) && clientBattleJSONObject(prepared)
	if !valid {
		return clientBattleJobWire{}, false
	}
	sum := sha256.Sum256(prepared)
	if hex.EncodeToString(sum[:]) != job.PreparedInputHash {
		return clientBattleJobWire{}, false
	}
	return clientBattleJobWire{
		AttemptID:         job.AttemptID.String(),
		Mode:              job.Mode,
		EngineABI:         job.EngineABI,
		CorpusID:          job.CorpusID,
		TransformID:       job.TransformID,
		SnapshotHash:      job.SnapshotHash,
		PreparedInputHash: job.PreparedInputHash,
		PreparedInput:     prepared,
		Stream:            clientBattleStreamWire{Policy: job.StreamPolicy, Seed: job.Seed},
		DeadlineUnix:      job.Deadline.Unix(),
	}, true
}
