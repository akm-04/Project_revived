package combat

import (
	"context"
	"errors"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/combat/replayschema"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// CLIENT_BATTLE_ROUTE_V3 ruling 5, the winner fence: one client battle result
// per attempt. The four refusals are typed so the later MID 9901 wire leaf can
// map them to 403, 409 and 400 without inspecting a message.
var (
	// ErrClientBattleForbidden is a foreign or unauthenticated upload; the
	// attempt and its job are unchanged.
	ErrClientBattleForbidden = errors.New("combat: client battle upload is not the attempt's actor")
	// ErrClientBattleConflict is an upload the server's stored decision already
	// answered differently; nothing is flipped.
	ErrClientBattleConflict = errors.New("combat: client battle upload conflicts with the stored decision")
	// ErrClientBattleExpired is an upload after the job deadline or against a
	// server-derived resolution; the attempt falls back to SERVER.
	ErrClientBattleExpired = errors.New("combat: client battle job expired")
	// ErrClientBattleInvalid is a structurally invalid upload; its job falls
	// back to SERVER.
	ErrClientBattleInvalid = errors.New("combat: client battle upload is invalid")
)

// ClientUploadState is the MID 9901 acknowledgement: a new decision was
// stored, or the stored decision already matched this upload.
type ClientUploadState string

const (
	ClientUploadStored     ClientUploadState = "STORED"
	ClientUploadIdempotent ClientUploadState = "IDEMPOTENT"
)

// ClientUploadResult is the wire tagged union's discriminant (ruling 14).
type ClientUploadResult string

const (
	ClientUploadUploaded ClientUploadResult = "UPLOADED"
	ClientUploadDeclined ClientUploadResult = "DECLINED"
)

const maxClientUploadCounter = 1<<31 - 1

// ClientUpload is MID 9901's already-decoded request: the common fields plus
// either the UPLOADED result (outcome, report bytes, draws, reseeds) or the
// DECLINED result (its registered decline reason). Hashes, provenance and
// frozen bindings are always built by the server, never taken from here.
type ClientUpload struct {
	AttemptID ids.UUID
	EngineABI string
	CorpusID  string
	EngineMS  int64
	Result    ClientUploadResult
	// Outcome, Report, Draws and Reseeds belong only to UPLOADED.
	Outcome d.Outcome
	Report  []byte
	Draws   uint64
	Reseeds uint64
	// DeclineReason belongs only to DECLINED.
	DeclineReason d.DeclineReason
}

// Validate refuses a decoded upload the fenced transaction must not consider:
// the tagged fields are mutually exclusive and every integer is in ruling 14's
// range. The replay report's own schema and budget are checked later, under
// the attempt lock, because an invalid report falls back instead of vanishing.
func (u ClientUpload) Validate() error {
	if u.AttemptID.IsZero() || u.EngineMS < 0 || u.EngineMS > d.MaxClientJobEngineMS ||
		len(u.CorpusID) != 64 || u.Outcome.Frames < 0 || u.Outcome.Frames > maxClientUploadCounter ||
		u.Draws > maxClientUploadCounter || u.Reseeds > maxClientUploadCounter {
		return ErrClientBattleInvalid
	}
	switch u.Result {
	case ClientUploadUploaded:
		valid := u.Outcome.Star >= 0 && u.Outcome.Star <= 3 && u.DeclineReason == ""
		if !valid {
			return ErrClientBattleInvalid
		}
		return nil
	case ClientUploadDeclined:
		empty := u.DeclineReason.Valid() && len(u.Report) == 0 && u.Outcome == (d.Outcome{}) && u.Draws == 0 && u.Reseeds == 0
		if !empty {
			return ErrClientBattleInvalid
		}
		return nil
	default:
		return ErrClientBattleInvalid
	}
}

// UploadClientResult decides one client battle result under the attempt's row
// lock in ruling 5's order. A refusal that records a durable fallback commits
// that fallback and still returns its error; an internal failure rolls the
// whole transaction back. The returned state is STORED for a new resolution or
// a recorded decline, and IDEMPOTENT for the same complete identity replayed.
func (s Service) UploadClientResult(ctx context.Context, actor identity.ActorContext, gameplayContextID ids.UUID, upload ClientUpload) (ClientUploadState, error) {
	if !actor.PlayerID.Valid() || gameplayContextID.IsZero() {
		return "", ErrClientBattleForbidden
	}
	if err := upload.Validate(); err != nil {
		return "", err
	}
	var decision uploadDecision
	_, err := s.Runner.Run(ctx, operation.Context{}, resolveProfile(), tx.Options{Isolation: tx.RepeatableRead}, tx.RetryPolicy{MaxAttempts: 3, RetryDefiniteAbort: true}, nil, func(transactionContext context.Context, scope tx.Scope) error {
		decided, err := s.uploadTx(transactionContext, scope.Tx, actor, gameplayContextID, upload)
		if err != nil {
			return err
		}
		decision = decided
		return nil
	})
	if err != nil {
		return "", err
	}
	return decision.state, decision.refusal
}

// uploadDecision is one committed fence outcome: either a state and no error,
// or the typed refusal the caller answers. Returning it from the transaction
// body as nil commits any fallback the refusal recorded.
type uploadDecision struct {
	state   ClientUploadState
	refusal error
}

func (s Service) uploadTx(ctx context.Context, t tx.Tx, actor identity.ActorContext, gameplayContextID ids.UUID, upload ClientUpload) (uploadDecision, error) {
	current, err := s.Store.LockAttemptTx(ctx, t, upload.AttemptID)
	if errors.Is(err, ErrAttemptNotFound) {
		return uploadDecision{refusal: ErrClientBattleForbidden}, nil
	}
	if err != nil {
		return uploadDecision{}, err
	}
	if current.ActorPlayer != int64(actor.PlayerID) || current.GameplayContextID != gameplayContextID.String() {
		return uploadDecision{refusal: ErrClientBattleForbidden}, nil
	}
	if current.State == d.Terminal && current.ResolutionHash == "" {
		return uploadDecision{refusal: ErrClientBattleConflict}, nil
	}
	job, jobFound, err := s.Store.LockClientJobTx(ctx, t, current.ID)
	if err != nil {
		return uploadDecision{}, err
	}
	if current.ResolutionHash != "" {
		return s.storedResolutionTx(ctx, t, current, job, jobFound, upload)
	}
	if current.State != d.Staged || !current.Runnable() {
		return uploadDecision{refusal: ErrClientBattleConflict}, nil
	}
	if !jobFound {
		return uploadDecision{refusal: ErrClientBattleInvalid}, nil
	}
	switch job.State {
	case d.ClientJobExpired:
		return uploadDecision{refusal: ErrClientBattleExpired}, nil
	case d.ClientJobDeclined, d.ClientJobUploaded:
		return uploadDecision{refusal: ErrClientBattleConflict}, nil
	case d.ClientJobIssued:
	default:
		return uploadDecision{}, d.ErrIntegrity
	}
	if job.CorpusID != current.RulesCorpusID || job.SnapshotHash != current.SnapshotHash {
		return uploadDecision{}, d.ErrIntegrity
	}
	if upload.EngineABI != job.EngineABI || upload.CorpusID != job.CorpusID {
		return s.invalidUploadTx(ctx, t, current.ID, upload.EngineMS)
	}
	now, err := s.Store.NowTx(ctx, t)
	if err != nil {
		return uploadDecision{}, err
	}
	if !now.Before(job.Deadline) {
		if err = s.expireJobTx(ctx, t, current.ID); err != nil {
			return uploadDecision{}, err
		}
		return uploadDecision{refusal: ErrClientBattleExpired}, nil
	}
	if upload.Result == ClientUploadDeclined {
		if err = s.declineJobTx(ctx, t, current.ID, upload.EngineMS, upload.DeclineReason); err != nil {
			return uploadDecision{}, err
		}
		return uploadDecision{state: ClientUploadStored}, nil
	}
	if err = replayschema.Validate(upload.Report); err != nil {
		return s.invalidUploadTx(ctx, t, current.ID, upload.EngineMS)
	}
	resolution := clientResolution(current, job.EngineABI, upload)
	if err = resolution.Validate(current, upload.Report); err != nil {
		return uploadDecision{}, err
	}
	hash, _, err := resolution.CanonicalResolution(d.ResolutionEvidenceV2)
	if err != nil {
		return uploadDecision{}, err
	}
	next, err := current.Resolve(hash)
	if err != nil {
		return uploadDecision{}, err
	}
	if err = s.Store.InsertResolutionTx(ctx, t, hash, resolution, upload.Report); err != nil {
		return uploadDecision{}, err
	}
	engineMS := upload.EngineMS
	transition := d.ClientJobTransition{From: d.ClientJobIssued, To: d.ClientJobUploaded, EngineMS: &engineMS}
	if err = s.Store.TransitionClientJobTx(ctx, t, current.ID, transition); err != nil {
		return uploadDecision{}, err
	}
	if err = s.Store.SaveAttemptTx(ctx, t, next, current.StateVersion); err != nil {
		return uploadDecision{}, err
	}
	return uploadDecision{state: ClientUploadStored}, nil
}

// storedResolutionTx answers an upload for an attempt that already holds a
// resolution. The complete version-2 identity (outcome, canonical report,
// draws, reseeds, producer, stream policy and engine ABI) decides idempotency;
// a server-derived resolution always wins as expired and nothing is flipped.
func (s Service) storedResolutionTx(ctx context.Context, t tx.Tx, attempt d.Attempt, job d.ClientJob, jobFound bool, upload ClientUpload) (uploadDecision, error) {
	stored, _, err := s.Store.ReadResolutionTx(ctx, t, attempt.ResolutionHash)
	if err != nil {
		return uploadDecision{}, err
	}
	if stored.Producer == d.ProducerServerWorkerV1 {
		return uploadDecision{refusal: ErrClientBattleExpired}, nil
	}
	if upload.Result != ClientUploadUploaded || !jobFound || upload.EngineABI != job.EngineABI {
		return uploadDecision{refusal: ErrClientBattleConflict}, nil
	}
	candidate := clientResolution(attempt, job.EngineABI, upload)
	candidateHash, _, err := candidate.CanonicalResolution(d.ResolutionEvidenceV2)
	if err != nil {
		return uploadDecision{}, err
	}
	if candidateHash == attempt.ResolutionHash {
		return uploadDecision{state: ClientUploadIdempotent}, nil
	}
	return uploadDecision{refusal: ErrClientBattleConflict}, nil
}

// invalidUploadDecline is the registered decline reason recorded when the
// server rejects an UPLOADED report or a capability mismatch: the client run
// produced no usable result. Ruling 11's enum has no server-invalid value.
const invalidUploadDecline = d.DeclineRuntimeError

func (s Service) invalidUploadTx(ctx context.Context, t tx.Tx, attempt ids.UUID, engineMS int64) (uploadDecision, error) {
	if err := s.declineJobTx(ctx, t, attempt, engineMS, invalidUploadDecline); err != nil {
		return uploadDecision{}, err
	}
	return uploadDecision{refusal: ErrClientBattleInvalid}, nil
}

func (s Service) declineJobTx(ctx context.Context, t tx.Tx, attempt ids.UUID, engineMS int64, reason d.DeclineReason) error {
	ms := engineMS
	transition := d.ClientJobTransition{From: d.ClientJobIssued, To: d.ClientJobDeclined, Fallback: d.ClientBattleFallbackServer, DeclineReason: reason, EngineMS: &ms}
	return s.Store.TransitionClientJobTx(ctx, t, attempt, transition)
}

func (s Service) expireJobTx(ctx context.Context, t tx.Tx, attempt ids.UUID) error {
	transition := d.ClientJobTransition{From: d.ClientJobIssued, To: d.ClientJobExpired, Fallback: d.ClientBattleFallbackServer}
	return s.Store.TransitionClientJobTx(ctx, t, attempt, transition)
}

// clientResolution builds the server-owned evidence of one client upload. The
// engine ABI comes from the issued job; every other frozen binding comes from
// the attempt.
func clientResolution(attempt d.Attempt, engineABI string, upload ClientUpload) d.Resolution {
	return d.Resolution{
		AttemptID:       attempt.ID.String(),
		SnapshotHash:    attempt.SnapshotHash,
		RulesCorpusID:   attempt.RulesCorpusID,
		Outcome:         upload.Outcome,
		ReportSHA256:    d.ReportHash(upload.Report),
		ReportBytes:     int64(len(upload.Report)),
		ReportEncoding:  d.ReportEncoding,
		EntropyDraws:    upload.Draws,
		EntropyReseeds:  upload.Reseeds,
		EvidenceVersion: d.ResolutionEvidenceV2,
		Producer:        d.ProducerClientEngineV1,
		StreamPolicy:    d.ClientEntropyPolicyVersion,
		EngineABI:       engineABI,
	}
}

// clientJobBusy classifies an attempt's persisted job decision before a worker
// is dispatched (ruling 5 step 5): an unexpired ISSUED job or an UPLOADED job
// means the client owns the result, so the server caller waits as it does for
// a busy attempt. A declined or expired job, or no job row, runs the worker.
func (s Service) clientJobBusy(ctx context.Context, attempt ids.UUID) (bool, error) {
	job, found, err := s.Store.ReadClientJobTx(ctx, s.Fresh, attempt)
	if err != nil || !found {
		return false, err
	}
	if job.State == d.ClientJobUploaded {
		return true, nil
	}
	if job.State != d.ClientJobIssued {
		return false, nil
	}
	now, err := s.Store.NowTx(ctx, s.Fresh)
	if err != nil {
		return false, err
	}
	return now.Before(job.Deadline), nil
}

// serverFallbackTx is the worker insert's re-check under the attempt row lock
// (ruling 5 step 5). It refuses to insert while the job is ISSUED and before
// its deadline; at the deadline the first caller expires it and records the
// irreversible SERVER fallback, after which the server resolution proceeds.
func (s Service) serverFallbackTx(ctx context.Context, t tx.Tx, attempt ids.UUID) error {
	job, found, err := s.Store.LockClientJobTx(ctx, t, attempt)
	if err != nil || !found {
		return err
	}
	switch job.State {
	case d.ClientJobIssued:
		now, err := s.Store.NowTx(ctx, t)
		if err != nil {
			return err
		}
		if now.Before(job.Deadline) {
			return d.ErrNotReady
		}
		return s.expireJobTx(ctx, t, attempt)
	case d.ClientJobDeclined, d.ClientJobExpired:
		return nil
	default:
		return d.ErrIntegrity
	}
}
