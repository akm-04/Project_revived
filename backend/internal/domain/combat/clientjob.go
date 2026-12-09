package combat

import (
	"time"

	"gxb.local/backend/v2/internal/foundation/ids"
)

// ClientJobState is the persisted lifecycle of one client battle job
// (CLIENT_BATTLE_ROUTE_V3 rulings 5 and 11). Only an ISSUED job can move on.
type ClientJobState string

const (
	ClientJobIssued   ClientJobState = "ISSUED"
	ClientJobUploaded ClientJobState = "UPLOADED"
	ClientJobDeclined ClientJobState = "DECLINED"
	ClientJobExpired  ClientJobState = "EXPIRED"
)

// DeclineReason is the client engine's refusal reason carried by MID 9901
// (ruling 14).
type DeclineReason string

const (
	DeclineTimeout        DeclineReason = "TIMEOUT"
	DeclineMemory         DeclineReason = "MEMORY"
	DeclineSelfTest       DeclineReason = "SELF_TEST"
	DeclineLoadError      DeclineReason = "LOAD_ERROR"
	DeclineRuntimeError   DeclineReason = "RUNTIME_ERROR"
	DeclineStreamArgument DeclineReason = "STREAM_ARGUMENT"
)

func (r DeclineReason) Valid() bool {
	switch r {
	case DeclineTimeout, DeclineMemory, DeclineSelfTest, DeclineLoadError, DeclineRuntimeError, DeclineStreamArgument:
		return true
	}
	return false
}

// Durable fallback values ruling 5 records on a declined or expired job
// (CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1 ruling 3).
const (
	ClientBattleFallbackNone   = "NONE"
	ClientBattleFallbackServer = "SERVER"
)

func ValidClientBattleFallback(value string) bool {
	return value == ClientBattleFallbackNone || value == ClientBattleFallbackServer
}

// MaxClientJobEngineMS bounds the engine duration MID 9901 accepts.
const MaxClientJobEngineMS = 600000

// ClientJob is the durable record of one issued client battle job (rulings 7
// and 11). The prepared input itself is not stored: it is rebuilt from the
// frozen attempt by the pinned transform and must hash to PreparedInputHash.
type ClientJob struct {
	AttemptID         ids.UUID
	Mode              string
	EngineABI         string
	CorpusID          string
	TransformID       string
	SnapshotHash      string
	PreparedInputHash string
	StreamPolicy      string
	Seed              [6]uint32
	IssuedAt          time.Time
	Deadline          time.Time
	State             ClientJobState
	Fallback          string
	DeclineReason     DeclineReason
	ExpiryReason      string
	DeviceID          string
	EngineMS          int64
}

// Validate checks a job row's persisted invariants. EngineMS of an UPLOADED
// row is checked by its transition, because the column is nullable and zero
// itself is a valid duration.
func (j ClientJob) Validate() error {
	if j.AttemptID.IsZero() || j.Mode == "" || len(j.Mode) > 64 || !engineABIPattern.MatchString(j.EngineABI) || !validHash(j.CorpusID) ||
		j.TransformID == "" || len(j.TransformID) > 128 || !validHash(j.SnapshotHash) || !validHash(j.PreparedInputHash) ||
		j.StreamPolicy != clientStreamPolicy || j.IssuedAt.IsZero() || !j.Deadline.After(j.IssuedAt) ||
		len(j.ExpiryReason) > 64 || len(j.DeviceID) > 256 || j.EngineMS < 0 || j.EngineMS > MaxClientJobEngineMS {
		return ErrInvalid
	}
	if j.Fallback != "" && !ValidClientBattleFallback(j.Fallback) {
		return ErrInvalid
	}
	switch j.State {
	case ClientJobIssued, ClientJobUploaded:
		if j.Fallback != "" || j.DeclineReason != "" || j.ExpiryReason != "" {
			return ErrInvalid
		}
	case ClientJobDeclined:
		if !ValidClientBattleFallback(j.Fallback) || !j.DeclineReason.Valid() || j.ExpiryReason != "" {
			return ErrInvalid
		}
	case ClientJobExpired:
		if !ValidClientBattleFallback(j.Fallback) || j.DeclineReason != "" {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	return nil
}

// ClientJobTransition is one guarded state change of a persisted job with the
// evidence the change records. EngineMS is nil unless the upload reports it.
type ClientJobTransition struct {
	From          ClientJobState
	To            ClientJobState
	Fallback      string
	DeclineReason DeclineReason
	ExpiryReason  string
	DeviceID      string
	EngineMS      *int64
}

func (t ClientJobTransition) Validate() error {
	if t.From != ClientJobIssued || len(t.ExpiryReason) > 64 || len(t.DeviceID) > 256 {
		return ErrInvalid
	}
	if t.EngineMS != nil && (*t.EngineMS < 0 || *t.EngineMS > MaxClientJobEngineMS) {
		return ErrInvalid
	}
	switch t.To {
	case ClientJobUploaded:
		if t.Fallback != "" || t.DeclineReason != "" || t.ExpiryReason != "" || t.EngineMS == nil {
			return ErrInvalid
		}
	case ClientJobDeclined:
		if !ValidClientBattleFallback(t.Fallback) || !t.DeclineReason.Valid() || t.ExpiryReason != "" || t.EngineMS == nil {
			return ErrInvalid
		}
	case ClientJobExpired:
		if !ValidClientBattleFallback(t.Fallback) || t.DeclineReason != "" || t.EngineMS != nil {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	return nil
}
