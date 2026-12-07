package summon

import (
	"context"
	"sort"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/summon"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Reads of the summon tuning overlay the CLI and GUI share.
const (
	ReadTuningGet       = "tuning.summon.get"
	ReadTuningStatus    = "tuning.summon.status"
	ReadTuningRevisions = "tuning.summon.revisions"

	DefaultTuningRevisionLimit = 20
	MaxTuningRevisionLimit     = 100
)

// FactoryTuning is the stored factory document (migration 00231 revision 1):
// every field zero, so I9_GACHA_PRIVATE_POLICY_V1 serves. Reset writes it as a
// new revision.
func FactoryTuning() d.Tuning {
	return d.Tuning{Version: 1}
}

// TuningDocumentFields is the set payload and the GUI form: every accepted
// field with its factory default.
func TuningDocumentFields() []operator.Field {
	defaults := FactoryTuning()
	return []operator.Field{
		operator.NewField("version", operator.FieldInt, false, "document version; only 1 is accepted").Bounded(1, 1).WithDefault(defaults.Version),
		operator.NewField("small_super_chance_per_10000", operator.FieldInt, false, "Small super chance in ten-thousandths; 0 keeps the source").Bounded(0, 10000),
		operator.NewField("medium_super_chance_per_10000", operator.FieldInt, false, "Medium super chance in ten-thousandths; 0 keeps the source").Bounded(0, 10000),
		operator.NewField("medium_featured_chance_per_10000", operator.FieldInt, false, "featured chance in ten-thousandths; 0 keeps the source").Bounded(0, 10000),
		operator.NewField("medium_featured_pity_slots", operator.FieldInt, false, "featured pity in slots; 0 keeps the source").Bounded(0, maxTuningValue),
		operator.NewField("medium_extension_weight", operator.FieldInt, false, "extension weight; 0 keeps the source").Bounded(0, maxTuningValue),
		operator.NewField("medium_featured_cohort", operator.FieldArray, false, "featured rotation hero ids; empty keeps the source"),
		operator.NewField("medium_extension_cohort", operator.FieldArray, false, "extension rotation hero ids; empty keeps the source"),
		operator.NewField("sx_cohort", operator.FieldArray, false, "SX rotation hero ids; empty keeps the source"),
		operator.NewField("partner_id", operator.FieldInt, false, "pinned partner hero id; 0 keeps the source").Bounded(0, maxTuningValue),
		operator.NewField("pet_id", operator.FieldInt, false, "pinned pet id; 0 keeps the source").Bounded(0, maxTuningValue),
		operator.NewField("juice_per_pull", operator.FieldInt, false, "juice per pull; 0 disables juice, omit to keep the source").Bounded(0, d.MaxJuicePerPull),
		operator.NewField("trading_card_small_per_20_pulls", operator.FieldInt, false, "trading card tokens per twenty Small pulls; 0 disables, omit to keep the source").Bounded(0, d.MaxTradingCardPerPull),
		operator.NewField("trading_card_medium_paid_per_pull", operator.FieldInt, false, "trading card tokens per paid Medium pull; 0 disables, omit to keep the source").Bounded(0, d.MaxTradingCardPerPull),
		operator.NewField("trading_card_ticket_per_pull", operator.FieldInt, false, "trading card tokens per ticket pull; 0 disables, omit to keep the source").Bounded(0, d.MaxTradingCardPerPull),
		operator.NewField("trading_card_medium_free_per_pull", operator.FieldInt, false, "trading card tokens per daily free Medium pull; 0 disables, omit to keep the source").Bounded(0, d.MaxTradingCardPerPull),
		operator.NewField("trading_card_sx_per_pull", operator.FieldInt, false, "trading card tokens per SX purchase; 0 disables, omit to keep the source").Bounded(0, d.MaxTradingCardPerPull),
		operator.NewField("trading_card_magic_per_pull", operator.FieldInt, false, "trading card tokens per Magic pull; 0 disables, omit to keep the source").Bounded(0, d.MaxTradingCardPerPull),
		operator.NewField("trading_card_gachapon_per_pull", operator.FieldInt, false, "trading card tokens per event gachapon pull (1068, 1187); 0 disables, omit to keep the source").Bounded(0, d.MaxTradingCardPerPull),
		operator.NewField("main_ids", operator.FieldArray, false, "rotation main ids: exactly two when set"),
		operator.NewField("second_ids", operator.FieldArray, false, "rotation second ids: exactly three when set"),
		operator.NewField("sx_class_weights", operator.FieldObject, false, "per SX class weight; every class key is required when set"),
		operator.NewField("sx_hotspot_share_per_10000", operator.FieldInt, false, "SX hotspot share in ten-thousandths; 0 keeps the source").Bounded(0, 10000),
		operator.NewField("sx_hotspot_pity", operator.FieldInt, false, "SX hotspot pity; 0 keeps the source").Bounded(0, maxTuningValue),
		operator.NewField("medium_featured_order", operator.FieldString, false, "Medium featured order: hash (default), manual or shuffle").WithEnum("hash", "manual", "shuffle"),
		operator.NewField("medium_featured_schedule", operator.FieldArray, false, "manual featured hero ids in day order, 1 to 60 ids from the effective Medium featured cohort"),
		operator.NewField("medium_featured_schedule_start", operator.FieldString, false, "game date YYYY-MM-DD when the manual schedule or shuffle cycle starts; required for manual and shuffle"),
		operator.NewField("small_ten_super_chance_per_10000", operator.FieldInt, false, "Small girl chance in ten-pulls out of 10000; 0 keeps the single value").Bounded(0, 10000),
		operator.NewField("medium_ten_super_chance_per_10000", operator.FieldInt, false, "Medium girl chance in ten-pulls out of 10000; 0 keeps the single value").Bounded(0, 10000),
		operator.NewField("medium_ten_featured_chance_per_10000", operator.FieldInt, false, "Medium featured chance in ten-pulls out of 10000; 0 keeps the single value").Bounded(0, 10000),
		operator.NewField("hero_star_weights", operator.FieldObject, false, "per-star hero weight out of 10000 with keys 1, 2 and 3; every key is required"),
		operator.NewField("ten_hero_star_weights", operator.FieldObject, false, "per-star hero weight out of 10000 for ten-pulls; absent keeps hero_star_weights"),
		operator.NewField("small_ten_guarantee", operator.FieldString, false, "Small ten-block guarantee: source (default), hero, item or none").WithEnum("hero", "item", "none"),
		operator.NewField("medium_ten_guarantee", operator.FieldString, false, "Medium ten-block guarantee: source (default), hero, item or none").WithEnum("hero", "item", "none"),
		operator.NewField("magic_fragment_weights", operator.FieldObject, false, "Magic ten-pull fragment weights out of 10000 keyed by the source fragment counts; every source key is required"),
		operator.NewField("small_single_cost", operator.FieldInt, false, "paid Small single-pull mana cost; 0 or absent keeps the source").Bounded(0, d.MaxPullCost),
		operator.NewField("small_ten_cost", operator.FieldInt, false, "paid Small ten-pull mana cost; 0 or absent keeps the source").Bounded(0, d.MaxPullCost),
		operator.NewField("medium_single_cost", operator.FieldInt, false, "paid Medium single-pull crystal cost; 0 or absent keeps the source").Bounded(0, d.MaxPullCost),
		operator.NewField("medium_ten_cost", operator.FieldInt, false, "paid Medium ten-pull crystal cost; 0 or absent keeps the source").Bounded(0, d.MaxPullCost),
		operator.NewField("sx_single_cost", operator.FieldInt, false, "SX purchase crystal cost; 0 or absent keeps the source").Bounded(0, d.MaxPullCost),
		operator.NewField("magic_single_cost", operator.FieldInt, false, "Magic single-pull crystal cost; 0 or absent keeps the source").Bounded(0, d.MaxPullCost),
		operator.NewField("magic_ten_cost", operator.FieldInt, false, "Magic ten-pull crystal cost; 0 or absent keeps the source").Bounded(0, d.MaxPullCost),
	}
}

// Module is the summon part of the tuning module (I11A_OPERATOR_COMMANDS_V1
// ruling 10). It is merged onto combat's tuning module at composition, so the
// shared tuning card carries every overlay.
func (commands TuningCommands) Module() operator.Module {
	return operator.Module{
		ID:         "tuning",
		Title:      "Tuning overlays",
		Role:       operator.RoleRoot,
		LogChannel: "tuning",
		Commands: []operator.CommandSpec{
			{Name: CommandTuningSet, Class: operator.ClassLive, Help: "Replace the global summon tuning document; it affects the next Vending read.", Fields: TuningDocumentFields(), Handler: commands.setHandler},
			{Name: CommandTuningRestore, Class: operator.ClassLive, Help: "Write a past summon tuning revision as the next revision.", Fields: []operator.Field{
				operator.NewField("revision", operator.FieldInt, true, "history revision to restore").Bounded(1, maxTuningRevision),
			}, Handler: commands.restoreHandler},
			{Name: CommandTuningReset, Class: operator.ClassLive, Help: "Write the factory summon tuning document (source policy) as the next revision.", Handler: commands.resetHandler},
		},
		Reads: []operator.Read{
			{Name: ReadTuningGet, Help: "The summon tuning document in force with the revision, command and time that wrote it."},
			{Name: ReadTuningStatus, Help: "Alias of tuning.summon.get for the GUI card."},
			{Name: ReadTuningRevisions, Help: "Append-only summon tuning history, newest first, for the GUI restore list.", Fields: []operator.Field{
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

// TuningRevisionsResult is the tuning.summon.revisions reply.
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
	return tx.Profile{Name: "summon-tuning", AcquireTimeout: 500 * time.Millisecond, LockTimeout: 500 * time.Millisecond, StatementTimeout: 1500 * time.Millisecond, TransactionTimeout: 2 * time.Second, CleanupTimeout: 500 * time.Millisecond, ReconcileTimeout: 500 * time.Millisecond, OperationTimeout: 3 * time.Second}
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
