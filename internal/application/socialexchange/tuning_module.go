package socialexchange

import (
	"context"
	"sort"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Reads of the social-exchange tuning overlay the CLI and GUI share.
const (
	ReadTuningGet       = "tuning.socialexchange.get"
	ReadTuningStatus    = "tuning.socialexchange.status"
	ReadTuningRevisions = "tuning.socialexchange.revisions"

	DefaultTuningRevisionLimit = 20
	MaxTuningRevisionLimit     = 100
)

// FactoryTuning is the stored factory document (migration 00237 revision 1):
// no product, so the source policy serves. Reset writes it as a new revision.
func FactoryTuning() TuningDocument {
	return TuningDocument{Version: 1, Revision: FactoryRevision, Products: []productOverride{}}
}

// TuningDocumentFields is the set payload and the GUI form.
func TuningDocumentFields() []operator.Field {
	defaults := FactoryTuning()
	return []operator.Field{
		operator.NewField("version", operator.FieldInt, false, "document version; only 1 is accepted").Bounded(1, 1).WithDefault(defaults.Version),
		operator.NewField("revision", operator.FieldString, true, "settings revision recorded in the exchange receipt; 1 to 128 characters").WithDefault(defaults.Revision),
		operator.NewField("products", operator.FieldArray, false, "product overrides {id, off, price, limit, items}; empty keeps the source policy").WithDefault(defaults.Products),
	}
}

// Module is the social-exchange part of the tuning module
// (I11A_OPERATOR_COMMANDS_V1 ruling 10). It is merged onto combat's tuning
// module at composition, so the shared tuning card carries every overlay.
func (commands TuningCommands) Module() operator.Module {
	return operator.Module{
		ID:         "tuning",
		Title:      "Tuning overlays",
		Role:       operator.RoleRoot,
		LogChannel: "tuning",
		Commands: []operator.CommandSpec{
			{Name: CommandTuningSet, Class: operator.ClassLive, Help: "Replace the global social-exchange tuning document; it affects the next exchange.", Fields: TuningDocumentFields(), Handler: commands.setHandler},
			{Name: CommandTuningRestore, Class: operator.ClassLive, Help: "Write a past social-exchange tuning revision as the next revision.", Fields: []operator.Field{
				operator.NewField("revision", operator.FieldInt, true, "history revision to restore").Bounded(1, maxTuningRevision),
			}, Handler: commands.restoreHandler},
			{Name: CommandTuningReset, Class: operator.ClassLive, Help: "Write the factory social-exchange tuning document (source policy) as the next revision.", Handler: commands.resetHandler},
		},
		Reads: []operator.Read{
			{Name: ReadTuningGet, Help: "The social-exchange tuning document in force with the revision, command and time that wrote it."},
			{Name: ReadTuningStatus, Help: "Alias of tuning.socialexchange.get for the GUI card."},
			{Name: ReadTuningRevisions, Help: "Append-only social-exchange tuning history, newest first, for the GUI restore list.", Fields: []operator.Field{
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

// TuningRevisionsResult is the tuning.socialexchange.revisions reply.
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
		row, found, readErr := service.Store.TuningRevisionCurrentTx(ctx, scope.Tx, false)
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
		rows, readErr := service.Store.TuningRevisionHistoryTx(ctx, scope.Tx, limit)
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
	return tx.Profile{Name: "social-exchange-tuning", AcquireTimeout: 500 * time.Millisecond, LockTimeout: 500 * time.Millisecond, StatementTimeout: 1500 * time.Millisecond, TransactionTimeout: 2 * time.Second, CleanupTimeout: 500 * time.Millisecond, ReconcileTimeout: 500 * time.Millisecond, OperationTimeout: 3 * time.Second}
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
