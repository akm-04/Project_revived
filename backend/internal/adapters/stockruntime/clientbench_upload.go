package stockruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	appcombat "gxb.local/backend/v2/internal/application/combat"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// Client-bench refusal symbols. MID 9903 is now only the phone's one
// end-of-run summary; results travel over the stock MID 9901 path
// (CLIENT_BENCH_V2 rule 3).
const (
	clientBenchForbidden = "CLIENT_BENCH_FORBIDDEN"
	clientBenchUnknown   = "CLIENT_BENCH_UNKNOWN"
	clientBenchInvalid   = "CLIENT_BENCH_INVALID"
)

// ClientBenchUploadPort is the harness's process-local run store.
type ClientBenchUploadPort interface {
	RecordSummaryForActor(context.Context, identity.ActorContext, d.BenchSummary) error
}

// ClientBenchUploadDispatcher serves MID 9903: the one summary a phone sends
// when its bench outbox is empty. It authenticates the stock bearer and the
// gameplay context exactly as the stock dispatchers do and decodes the strict
// summary union.
type ClientBenchUploadDispatcher struct {
	Authority rt.GameplayAuthorityPort
	Service   ClientBenchUploadPort
}

func (dispatcher ClientBenchUploadDispatcher) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	actor, failure := (HeroDispatcher{Authority: dispatcher.Authority}).actor(ctx, req)
	if failure != nil {
		log.Printf("combat bench upload refused: reason=auth status=%d", failure.HTTPStatus)
		return *failure
	}
	if dispatcher.Service == nil {
		log.Printf("combat bench upload refused: account=%s reason=not_composed", actor.AccountID.UUID().String())
		return failureReply(defect(nil))
	}
	summary, err := decodeClientBenchSummary(req.RawPayload)
	if err != nil {
		log.Printf("combat bench upload refused: account=%s reason=decode error=%v", actor.AccountID.UUID().String(), err)
		return failureReply(malformed(clientBenchInvalid))
	}
	if err = dispatcher.Service.RecordSummaryForActor(ctx, actor, summary); err != nil {
		log.Printf("combat bench upload refused: bench_id=%s account=%s reason=%v", summary.BenchID, actor.AccountID.UUID().String(), err)
		return failClientBenchUpload(err)
	}
	log.Printf("combat bench summary accepted: bench_id=%s account=%s runs=%d max_outbox=%d", summary.BenchID, actor.AccountID.UUID().String(), len(summary.Runs), summary.MaxOutboxDepth)
	return httpedge.Response{HTTPStatus: http.StatusOK, Body: map[string]any{"state": string(appcombat.ClientUploadStored)}}
}

func failClientBenchUpload(err error) httpedge.Response {
	switch {
	case errors.Is(err, d.ErrBenchForbidden):
		return clientBattleRefusal(http.StatusForbidden, clientBenchForbidden, err)
	case errors.Is(err, d.ErrBenchUnknownRun):
		return clientBattleRefusal(http.StatusConflict, clientBenchUnknown, err)
	case errors.Is(err, d.ErrBenchJobUnknown), errors.Is(err, d.ErrInvalid), errors.Is(err, d.ErrBenchInvalidRequest):
		response := failureReply(malformed(clientBenchInvalid))
		response.Cause = err
		return response
	default:
		return failureFromRows(nil, err)
	}
}

// clientBenchSummaryEnvelope accepts only the summary fields plus the stock
// request wrapper.
type clientBenchSummaryEnvelope struct {
	MID        json.RawMessage `json:"mid"`
	Token      json.RawMessage `json:"token"`
	Region     json.RawMessage `json:"region"`
	Version    json.RawMessage `json:"v_"`
	AppVersion json.RawMessage `json:"app_v"`
	Platform   json.RawMessage `json:"platform"`

	BenchID        *string               `json:"bench_id"`
	Result         *string               `json:"result"`
	MaxOutboxDepth json.RawMessage       `json:"max_outbox_depth"`
	Runs           []clientBenchRunCount `json:"runs"`
}

type clientBenchRunCount struct {
	AttemptID *string         `json:"attempt_id"`
	Runs      json.RawMessage `json:"runs"`
}

var errClientBenchDecode = errors.New("client bench upload: invalid wire")

// decodeClientBenchSummary is MID 9903's strict decoder: duplicate keys,
// unknown fields, non-integer values and an out-of-range summary are refused
// before the store sees it.
func decodeClientBenchSummary(raw []byte) (d.BenchSummary, error) {
	if len(raw) == 0 || len(raw) > 1<<20 {
		return d.BenchSummary{}, errClientBenchDecode
	}
	if err := validateClientBattlePayload(raw); err != nil {
		return d.BenchSummary{}, errClientBenchDecode
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	var envelope clientBenchSummaryEnvelope
	if err := decoder.Decode(&envelope); err != nil {
		return d.BenchSummary{}, errClientBenchDecode
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return d.BenchSummary{}, errClientBenchDecode
	}
	if envelope.BenchID == nil || envelope.Result == nil || *envelope.Result != d.BenchSummaryKind {
		return d.BenchSummary{}, errClientBenchDecode
	}
	depth, ok := exactInteger(envelope.MaxOutboxDepth, 0, d.BenchMaxJobs)
	if !ok {
		return d.BenchSummary{}, errClientBenchDecode
	}
	if len(envelope.Runs) > d.BenchMaxJobs {
		return d.BenchSummary{}, errClientBenchDecode
	}
	summary := d.BenchSummary{BenchID: *envelope.BenchID, MaxOutboxDepth: depth, Runs: make([]d.BenchRunCount, 0, len(envelope.Runs))}
	for _, row := range envelope.Runs {
		if row.AttemptID == nil {
			return d.BenchSummary{}, errClientBenchDecode
		}
		attemptID, err := ids.ParseUUID(*row.AttemptID)
		if err != nil || attemptID.String() != *row.AttemptID {
			return d.BenchSummary{}, errClientBenchDecode
		}
		runs, ok := exactInteger(row.Runs, 1, d.BenchMaxRunsPerAttempt)
		if !ok {
			return d.BenchSummary{}, errClientBenchDecode
		}
		summary.Runs = append(summary.Runs, d.BenchRunCount{AttemptID: attemptID, Runs: int(runs)})
	}
	if err := summary.Validate(); err != nil {
		return d.BenchSummary{}, errClientBenchDecode
	}
	return summary, nil
}
