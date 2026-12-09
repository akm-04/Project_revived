package itemsenergy

import (
	"context"
	"sort"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Reads of the items-energy tuning overlay the CLI and GUI share.
const (
	ReadTuningGet       = "tuning.itemsenergy.get"
	ReadTuningStatus    = "tuning.itemsenergy.status"
	ReadTuningRevisions = "tuning.itemsenergy.revisions"

	DefaultTuningRevisionLimit = 20
	MaxTuningRevisionLimit     = 100
)

// maxTuningValue bounds the GUI numeric fields; no energy or price is anywhere
// near it.
const maxTuningValue int64 = 1 << 40

// FactoryTuning is the stored factory document (migration 00237 revision 1):
// every field zero, so the source catalog serves. Reset writes it as a new
// revision.
func FactoryTuning() d.Tuning {
	return d.Tuning{Version: 1}
}

// TuningDocumentFields is the set payload and the GUI form: every accepted
// field with its factory default.
func TuningDocumentFields() []operator.Field {
	defaults := FactoryTuning()
	return []operator.Field{
		operator.NewField("version", operator.FieldInt, false, "document version; only 1 is accepted").Bounded(1, 1).WithDefault(defaults.Version),
		operator.NewField("buy_energy_num", operator.FieldInt, false, "energy bought per purchase; 0 keeps the source").Bounded(0, maxTuningValue),
		operator.NewField("energy_max_limit", operator.FieldInt, false, "energy cap; 0 keeps the source").Bounded(0, maxTuningValue),
		operator.NewField("midas_base", operator.FieldInt, false, "golden-hand base; 0 keeps the source").Bounded(0, maxTuningValue),
		operator.NewField("midas_lv_increase", operator.FieldInt, false, "golden-hand per-level increase; 0 keeps the source").Bounded(0, maxTuningValue),
		operator.NewField("midas_float_up", operator.FieldInt, false, "golden-hand up basis points; 0 keeps the source").Bounded(0, maxTuningValue),
		operator.NewField("midas_float_down", operator.FieldInt, false, "golden-hand down basis points; 0 keeps the source").Bounded(0, maxTuningValue),
		operator.NewField("midas_crit_type", operator.FieldArray, false, "golden-hand crit types; empty keeps the source"),
		operator.NewField("midas_crit_rate", operator.FieldArray, false, "golden-hand crit rates; empty keeps the source"),
		operator.NewField("buy_mana_cost", operator.FieldArray, false, "mana-buy ladder; empty keeps the source"),
		operator.NewField("buy_energy_cost", operator.FieldArray, false, "energy-buy ladder; empty keeps the source"),
		operator.NewField("buy_skill_cost", operator.FieldArray, false, "skill-buy ladder; empty keeps the source"),
		operator.NewField("vip_skill_buy", operator.FieldObject, false, "VIP level -> skill-buy flag; absent levels keep the source"),
		operator.NewField("skill_point_item_amount", operator.FieldInt, false, "skill points of the stock skill-point item; 0 keeps the source").Bounded(0, maxTuningValue),
		operator.NewField("hero_sell_gifts", operator.FieldObject, false, "gift id -> {off, min_vip, min_level}; absent gifts keep the source"),
	}
}

// Module is the items-energy part of the tuning module
// (I11A_OPERATOR_COMMANDS_V1 ruling 10). It is merged onto combat's tuning
// module at composition, so the shared tuning card carries every overlay.
func (commands TuningCommands) Module() operator.Module {
	return operator.Module{
		ID:         "tuning",
		Title:      "Tuning overlays",
		Role:       operator.RoleRoot,
		LogChannel: "tuning",
		Commands: []operator.CommandSpec{
			{Name: CommandTuningSet, Class: operator.ClassLive, Help: "Replace the global items-energy tuning document; it affects the next items-energy read.", Fields: TuningDocumentFields(), Handler: commands.setHandler},
			{Name: CommandTuningRestore, Class: operator.ClassLive, Help: "Write a past items-energy tuning revision as the next revision.", Fields: []operator.Field{
				operator.NewField("revision", operator.FieldInt, true, "history revision to restore").Bounded(1, maxTuningRevision),
			}, Handler: commands.restoreHandler},
			{Name: CommandTuningReset, Class: operator.ClassLive, Help: "Write the factory items-energy tuning document (source policy) as the next revision.", Handler: commands.resetHandler},
		},
		Reads: []operator.Read{
			{Name: ReadTuningGet, Help: "The items-energy tuning document in force with the revision, command and time that wrote it."},
			{Name: ReadTuningStatus, Help: "Alias of tuning.itemsenergy.get for the GUI card."},
			{Name: ReadTuningRevisions, Help: "Append-only items-energy tuning history, newest first, for the GUI restore list.", Fields: []operator.Field{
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

// TuningRevisionsResult is the tuning.itemsenergy.revisions reply.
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
	return tx.Profile{Name: "items-energy-tuning", AcquireTimeout: 500 * time.Millisecond, LockTimeout: 500 * time.Millisecond, StatementTimeout: 1500 * time.Millisecond, TransactionTimeout: 2 * time.Second, CleanupTimeout: 500 * time.Millisecond, ReconcileTimeout: 500 * time.Millisecond, OperationTimeout: 3 * time.Second}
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
