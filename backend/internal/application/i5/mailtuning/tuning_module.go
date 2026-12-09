package mailtuning

import (
	"context"
	"sort"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Reads of the mail tuning overlay the CLI and GUI share.
const (
	ReadTuningGet       = "tuning.mail.get"
	ReadTuningStatus    = "tuning.mail.status"
	ReadTuningRevisions = "tuning.mail.revisions"

	DefaultTuningRevisionLimit = 20
	MaxTuningRevisionLimit     = 100
)

// FactoryTuning is the stored factory document (migration 00237 revision 1),
// the same seeded row migration 00108 writes: the built-in lifetimes.
func FactoryTuning() d.Tuning {
	return d.Tuning{
		Version:                   1,
		OverflowAfterLoginSeconds: d.DefaultOverflowAfterLoginSeconds,
		OrdinarySeconds:           d.DefaultOrdinarySeconds,
	}
}

// TuningDocumentFields is the set payload and the GUI form.
func TuningDocumentFields() []operator.Field {
	defaults := FactoryTuning()
	return []operator.Field{
		operator.NewField("version", operator.FieldInt, false, "document version; 1 is the current shape").Bounded(0, 1).WithDefault(defaults.Version),
		operator.NewField("overflow_after_login_seconds", operator.FieldInt, false, "overflow mail lifetime at login; 0 keeps the built-in 3600").Bounded(0, maxTuningValue).WithDefault(defaults.OverflowAfterLoginSeconds),
		operator.NewField("ordinary_seconds", operator.FieldInt, false, "ordinary reward mail lifetime; 0 keeps the built-in 604800").Bounded(0, maxTuningValue).WithDefault(defaults.OrdinarySeconds),
	}
}

// maxTuningValue bounds the GUI duration fields; a lifetime is nowhere near it.
const maxTuningValue int64 = 1 << 40

// Module is the mail part of the tuning module (I11A_OPERATOR_COMMANDS_V1
// ruling 10). It is merged onto combat's tuning module at composition, so the
// shared tuning card carries every overlay.
func (commands TuningCommands) Module() operator.Module {
	return operator.Module{
		ID:         "tuning",
		Title:      "Tuning overlays",
		Role:       operator.RoleRoot,
		LogChannel: "tuning",
		Commands: []operator.CommandSpec{
			{Name: CommandTuningSet, Class: operator.ClassLive, Help: "Replace the global mail tuning document; it affects the next mail read.", Fields: TuningDocumentFields(), Handler: commands.setHandler},
			{Name: CommandTuningRestore, Class: operator.ClassLive, Help: "Write a past mail tuning revision as the next revision.", Fields: []operator.Field{
				operator.NewField("revision", operator.FieldInt, true, "history revision to restore").Bounded(1, maxTuningRevision),
			}, Handler: commands.restoreHandler},
			{Name: CommandTuningReset, Class: operator.ClassLive, Help: "Write the factory mail tuning document (the seeded built-in lifetimes) as the next revision.", Handler: commands.resetHandler},
		},
		Reads: []operator.Read{
			{Name: ReadTuningGet, Help: "The mail tuning document in force with the revision, command and time that wrote it."},
			{Name: ReadTuningStatus, Help: "Alias of tuning.mail.get for the GUI card."},
			{Name: ReadTuningRevisions, Help: "Append-only mail tuning history, newest first, for the GUI restore list.", Fields: []operator.Field{
				operator.NewField("limit", operator.FieldInt, false, "history revisions to read").Bounded(1, MaxTuningRevisionLimit).WithDefault(DefaultTuningRevisionLimit),
			}},
		},
	}
}

// TuningRevisionSummary is one history row without the document body.
type TuningRevisionSummary struct {
	Revision     int64     `json:"revision"`
	Command      string    `json:"command"`
	CommandKey   string    `json:"command_key"`
	RestoredFrom int64     `json:"restored_from,omitempty"`
	AppliedAt    time.Time `json:"applied_at"`
	Digest       string    `json:"digest"`
}

// TuningRevisionsResult is the tuning.mail.revisions reply.
type TuningRevisionsResult struct {
	Revisions []TuningRevisionSummary `json:"revisions"`
}

// TuningReadService answers the three reads in bounded read-only transactions.
type TuningReadService struct {
	Runner     tx.Runner
	Operations operation.Factory
	Store      TuningStore
}

// Current reads the document in force.
func (service TuningReadService) Current(ctx context.Context) (TuningResult, error) {
	if service.Store == nil || service.Runner.DB == nil {
		return TuningResult{}, operator.ErrUnavailable
	}
	current, err := service.Operations.New(policy.Set{})
	if err != nil {
		return TuningResult{}, err
	}
	var stored TuningRevision
	_, err = service.Runner.Run(ctx, current, tuningProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		row, found, readErr := service.Store.MailTuningRevisionCurrentTx(ctx, scope.Tx, false)
		if readErr != nil {
			return readErr
		}
		if !found {
			return operator.ErrUnavailable
		}
		stored = row
		return nil
	})
	if err != nil {
		return TuningResult{}, err
	}
	return TuningResult{
		Revision:     stored.Revision,
		Document:     stored.Document,
		Source:       stored.Command,
		RestoredFrom: stored.RestoredFrom,
		CommandKey:   stored.CommandKey,
		AppliedAt:    stored.AppliedAt,
	}, nil
}

// Revisions returns the newest revisions first. The read adapter refuses an
// out-of-bounds limit; a direct caller outside the bounds gets the default.
func (service TuningReadService) Revisions(ctx context.Context, limit int) (TuningRevisionsResult, error) {
	if service.Store == nil || service.Runner.DB == nil {
		return TuningRevisionsResult{}, operator.ErrUnavailable
	}
	if limit < 1 || limit > MaxTuningRevisionLimit {
		limit = DefaultTuningRevisionLimit
	}
	current, err := service.Operations.New(policy.Set{})
	if err != nil {
		return TuningRevisionsResult{}, err
	}
	var revisions []TuningRevision
	_, err = service.Runner.Run(ctx, current, tuningProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		rows, readErr := service.Store.MailTuningRevisionHistoryTx(ctx, scope.Tx, limit)
		if readErr != nil {
			return readErr
		}
		revisions = rows
		return nil
	})
	if err != nil {
		return TuningRevisionsResult{}, err
	}
	return tuningRevisionsResult(revisions, limit), nil
}

func tuningProfile() tx.Profile {
	return tx.Profile{Name: "mail-tuning", AcquireTimeout: 500 * time.Millisecond, LockTimeout: 500 * time.Millisecond, StatementTimeout: 1500 * time.Millisecond, TransactionTimeout: 2 * time.Second, CleanupTimeout: 500 * time.Millisecond, ReconcileTimeout: 500 * time.Millisecond, OperationTimeout: 3 * time.Second}
}

// tuningRevisionsResult orders newest first and bounds the answer, independent
// of a store that returns rows in another order.
func tuningRevisionsResult(revisions []TuningRevision, limit int) TuningRevisionsResult {
	ordered := append([]TuningRevision(nil), revisions...)
	sort.Slice(ordered, func(left, right int) bool { return ordered[left].Revision > ordered[right].Revision })
	if limit > 0 && len(ordered) > limit {
		ordered = ordered[:limit]
	}
	result := TuningRevisionsResult{Revisions: make([]TuningRevisionSummary, 0, len(ordered))}
	for _, revision := range ordered {
		result.Revisions = append(result.Revisions, TuningRevisionSummary{
			Revision: revision.Revision, Command: revision.Command, CommandKey: revision.CommandKey,
			RestoredFrom: revision.RestoredFrom, AppliedAt: revision.AppliedAt, Digest: revision.Digest,
		})
	}
	return result
}
