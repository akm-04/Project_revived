package commerceprivilege

import (
	"context"
	"sort"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Reads of the recharge tuning overlay the CLI and GUI share.
const (
	ReadRechargeGet       = "tuning.recharge.get"
	ReadRechargeStatus    = "tuning.recharge.status"
	ReadRechargeRevisions = "tuning.recharge.revisions"

	DefaultRechargeRevisionLimit = 20
	MaxRechargeRevisionLimit     = 100
)

// maxRechargeRevision bounds the restore field; history revisions are small
// sequence numbers, so the bound only keeps the GUI numeric field finite.
const maxRechargeRevision int64 = 1 << 62

// maxRechargeTuningValue bounds the GUI numeric field; no product or skill cap
// is anywhere near it.
const maxRechargeTuningValue int64 = 1 << 40

// FactoryRechargeTuning is the stored factory document (migration 00230
// revision 1): GRANT with no override. Reset writes it as a new revision.
func FactoryRechargeTuning() d.ChargeTuning {
	return d.ChargeTuning{Version: 1, Mode: d.TuningGrant, Products: map[string]d.ChargeOverride{}}
}

// RechargeTuningFields is the set payload and the GUI form: every accepted
// field with its factory default and inclusive bounds.
func RechargeTuningFields() []operator.Field {
	defaults := FactoryRechargeTuning()
	return []operator.Field{
		operator.NewField("version", operator.FieldInt, false, "document version; only 1 is accepted").Bounded(1, 1).WithDefault(defaults.Version),
		operator.NewField("mode", operator.FieldString, false, "GRANT applies the products, DISABLED refuses every tap").WithEnum(d.TuningGrant, d.TuningDisabled).WithDefault(defaults.Mode),
		operator.NewField("products", operator.FieldObject, false, "per product id overrides {crystal, vip_xp, card_days, off}").WithDefault(defaults.Products),
		operator.NewField("privilege_skill_max", operator.FieldInt, false, "replace the monthly-privilege skill-point cap").Bounded(0, maxRechargeTuningValue),
		operator.NewField("vip_skill_cap", operator.FieldObject, false, "per VIP level skill cap override"),
	}
}

// Module is the recharge part of the tuning module (I11A_OPERATOR_COMMANDS_V1
// ruling 10). It is merged onto combat's tuning module at composition, so the
// shared tuning card carries both overlays.
func (commands RechargeCommands) Module() operator.Module {
	return operator.Module{
		ID:         "tuning",
		Title:      "Tuning overlays",
		Role:       operator.RoleRoot,
		LogChannel: "tuning",
		Commands: []operator.CommandSpec{
			{Name: CommandRechargeSet, Class: operator.ClassLive, Help: "Replace the global recharge tuning document; it affects the next tap.", Fields: RechargeTuningFields(), Handler: commands.setHandler},
			{Name: CommandRechargeRestore, Class: operator.ClassLive, Help: "Write a past recharge tuning revision as the next revision.", Fields: []operator.Field{
				operator.NewField("revision", operator.FieldInt, true, "history revision to restore").Bounded(1, maxRechargeRevision),
			}, Handler: commands.restoreHandler},
			{Name: CommandRechargeReset, Class: operator.ClassLive, Help: "Write the factory recharge tuning document (GRANT, no override) as the next revision.", Handler: commands.resetHandler},
		},
		Reads: []operator.Read{
			{Name: ReadRechargeGet, Help: "The recharge tuning document in force with the revision, command and time that wrote it."},
			{Name: ReadRechargeStatus, Help: "Alias of tuning.recharge.get for the GUI card."},
			{Name: ReadRechargeRevisions, Help: "Append-only recharge tuning history, newest first, for the GUI restore list.", Fields: []operator.Field{
				operator.NewField("limit", operator.FieldInt, false, "history revisions to read").Bounded(1, MaxRechargeRevisionLimit).WithDefault(DefaultRechargeRevisionLimit),
			}},
		},
	}
}

// RechargeTuningRevisionSummary is one history row without the document body.
type RechargeTuningRevisionSummary struct {
	Revision     int64     `json:"revision"`
	Command      string    `json:"command"`
	CommandKey   string    `json:"command_key"`
	RestoredFrom int64     `json:"restored_from,omitempty"`
	AppliedAt    time.Time `json:"applied_at"`
	Digest       string    `json:"digest"`
}

// RechargeTuningRevisionsResult is the tuning.recharge.revisions reply.
type RechargeTuningRevisionsResult struct {
	Revisions []RechargeTuningRevisionSummary `json:"revisions"`
}

// RechargeTuningReadService answers the three reads in bounded read-only
// transactions.
type RechargeTuningReadService struct {
	Runner     tx.Runner
	Operations operation.Factory
	Store      RechargeTuningStore
}

// Current reads the document in force.
func (service RechargeTuningReadService) Current(ctx context.Context) (RechargeTuningResult, error) {
	if service.Store == nil || service.Runner.DB == nil {
		return RechargeTuningResult{}, operator.ErrUnavailable
	}
	current, err := service.Operations.New(policy.Set{})
	if err != nil {
		return RechargeTuningResult{}, err
	}
	var stored RechargeTuningRevision
	_, err = service.Runner.Run(ctx, current, rechargeTuningProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		row, found, readErr := service.Store.RechargeTuningCurrentTx(ctx, scope.Tx, false)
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
		return RechargeTuningResult{}, err
	}
	return RechargeTuningResult{
		Revision:     stored.Revision,
		Document:     stored.Tuning,
		Source:       stored.Command,
		RestoredFrom: stored.RestoredFrom,
		CommandKey:   stored.CommandKey,
		AppliedAt:    stored.AppliedAt,
	}, nil
}

// Revisions returns the newest revisions first. The read adapter refuses an
// out-of-bounds limit; a direct caller outside the bounds gets the default.
func (service RechargeTuningReadService) Revisions(ctx context.Context, limit int) (RechargeTuningRevisionsResult, error) {
	if service.Store == nil || service.Runner.DB == nil {
		return RechargeTuningRevisionsResult{}, operator.ErrUnavailable
	}
	if limit < 1 || limit > MaxRechargeRevisionLimit {
		limit = DefaultRechargeRevisionLimit
	}
	current, err := service.Operations.New(policy.Set{})
	if err != nil {
		return RechargeTuningRevisionsResult{}, err
	}
	var revisions []RechargeTuningRevision
	_, err = service.Runner.Run(ctx, current, rechargeTuningProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		rows, readErr := service.Store.RechargeTuningHistoryTx(ctx, scope.Tx, limit)
		if readErr != nil {
			return readErr
		}
		revisions = rows
		return nil
	})
	if err != nil {
		return RechargeTuningRevisionsResult{}, err
	}
	return rechargeTuningRevisionsResult(revisions, limit), nil
}

func rechargeTuningProfile() tx.Profile {
	return tx.Profile{Name: "commerce-recharge-tuning", AcquireTimeout: 500 * time.Millisecond, LockTimeout: 500 * time.Millisecond, StatementTimeout: 1500 * time.Millisecond, TransactionTimeout: 2 * time.Second, CleanupTimeout: 500 * time.Millisecond, ReconcileTimeout: 500 * time.Millisecond, OperationTimeout: 3 * time.Second}
}

// rechargeTuningRevisionsResult orders newest first and bounds the answer,
// independent of a store that returns rows in another order.
func rechargeTuningRevisionsResult(revisions []RechargeTuningRevision, limit int) RechargeTuningRevisionsResult {
	ordered := append([]RechargeTuningRevision(nil), revisions...)
	sort.Slice(ordered, func(left, right int) bool { return ordered[left].Revision > ordered[right].Revision })
	if limit > 0 && len(ordered) > limit {
		ordered = ordered[:limit]
	}
	result := RechargeTuningRevisionsResult{Revisions: make([]RechargeTuningRevisionSummary, 0, len(ordered))}
	for _, revision := range ordered {
		result.Revisions = append(result.Revisions, RechargeTuningRevisionSummary{
			Revision: revision.Revision, Command: revision.Command, CommandKey: revision.CommandKey,
			RestoredFrom: revision.RestoredFrom, AppliedAt: revision.AppliedAt, Digest: revision.Digest,
		})
	}
	return result
}
