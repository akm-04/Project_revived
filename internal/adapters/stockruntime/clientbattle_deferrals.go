package stockruntime

import (
	"context"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

// ClientBattleDeferrals translates the typed domain deferral a MID handler
// returned into the protocol-level descriptors the edge encodes as 39901
// (CLIENT_BATTLE_ROUTE_V3 rulings 2 and 14). It runs at the composition edge so
// the protocol layer never imports the domain.
type ClientBattleDeferrals struct {
	Next httpedge.Dispatcher
}

func (adapter ClientBattleDeferrals) Dispatch(ctx context.Context, req httpedge.DispatchRequest) httpedge.Response {
	response := adapter.Next.Dispatch(ctx, req)
	if response.ClientBattle == nil {
		response.ClientBattle = domainClientBattleDeferral(response.Cause)
	}
	return response
}

// domainClientBattleDeferral collects every typed deferral in an error tree, so
// a wave that joins several attempts into one request still yields one batch.
func domainClientBattleDeferral(cause error) *httpedge.ClientBattleDeferral {
	required := domainClientBattleErrors(cause)
	if len(required) == 0 {
		return nil
	}
	deferral := &httpedge.ClientBattleDeferral{}
	for _, carried := range required {
		if len(carried.Jobs) != len(carried.PreparedInputs) {
			deferral.Malformed = true
		}
		for index, job := range carried.Jobs {
			descriptor := httpedge.ClientBattleJob{
				AttemptID:         job.AttemptID.String(),
				Mode:              job.Mode,
				EngineABI:         job.EngineABI,
				CorpusID:          job.CorpusID,
				TransformID:       job.TransformID,
				SnapshotHash:      job.SnapshotHash,
				PreparedInputHash: job.PreparedInputHash,
				StreamPolicy:      job.StreamPolicy,
				Seed:              job.Seed,
				DeadlineUnix:      job.Deadline.Unix(),
			}
			if index < len(carried.PreparedInputs) {
				descriptor.PreparedInput = carried.PreparedInputs[index]
			}
			deferral.Jobs = append(deferral.Jobs, descriptor)
		}
	}
	return deferral
}

func domainClientBattleErrors(err error) []*d.ClientBattleRequiredError {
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
