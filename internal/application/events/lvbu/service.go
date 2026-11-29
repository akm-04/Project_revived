// Package lvbu applies the event 1083 child rules (I11A_EVENT_LVBU_V1) in one
// receipt-bound transaction per mutating MID: actor fence, player root, the
// occurrence snapshot, the progress row, the pure transition, I5 debits and
// grants, the row upsert and the reply.
package lvbu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerroot"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/changes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	PurgeAfter = appevents.MinigamePurgeAfter
	PurgeBatch = appevents.MinigamePurgeBatch
)

// Store is the event 1083 progress port.
type Store interface {
	ReadLvbuStateTx(context.Context, tx.Queryer, identity.PlayerID, int64) (d.State, int64, bool, error)
	LockLvbuStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, time.Time) (d.State, int64, error)
	SaveLvbuStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, int64, time.Time) error
	PurgeLvbuSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Occurrences is the events owner reads and locks the child needs.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
	LockOccurrenceSharedTx(context.Context, tx.Tx, int64) (*events.Occurrence, error)
	DefinitionTx(context.Context, tx.Queryer, int64, int64) (*appevents.DefinitionRecord, error)
}

// Content reads the catalog of the pinned immutable content revision.
type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	EventLvbuCatalogTx(context.Context, tx.Queryer, string) (d.Catalog, error)
}

// Fence is the I5 actor fence.
type Fence interface {
	FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error
}

// Grants is the I5 caller-transaction settlement seam.
type Grants interface {
	SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, i5.GrantTxOptions) (i5.GrantResult, error)
}

// Service owns every mutating MID of event 1083.
type Service struct {
	Timed       gen.TimedRunner
	Fresh       tx.Queryer
	Store       Store
	Events      Occurrences
	Content     Content
	Fence       Fence
	Players     playerroot.TxLocker
	Costs       i5.TxMaterialCostDebiter
	Grants      Grants
	Receipts    receipt.Store
	ReceiptRead receipt.Reader
}

// GoForwardRequest is MID 1426.
type GoForwardRequest struct {
	CampaignID int64
	EventID    int64
	IsSucc     int64
}

// SetTeamRequest is MID 1425/1434.
type SetTeamRequest struct {
	Team []int64
}

func (s Service) ready() bool {
	return s.Timed.Runner.DB != nil && s.Timed.Binder.Time != nil && s.Fresh != nil && s.Store != nil && s.Events != nil && s.Content != nil &&
		s.Fence != nil && s.Players != nil && s.Costs != nil && s.Grants != nil && s.Receipts != nil && s.ReceiptRead != nil
}

func modeProfile() tx.Profile {
	return tx.Profile{Name: "events-lvbu", AcquireTimeout: 2 * time.Second, LockTimeout: 5 * time.Second, StatementTimeout: 10 * time.Second, TransactionTimeout: 30 * time.Second, CleanupTimeout: 2 * time.Second, ReconcileTimeout: 10 * time.Second, OperationTimeout: 60 * time.Second}
}

func retry() tx.RetryPolicy {
	return tx.RetryPolicy{MaxAttempts: 6, RetryDefiniteAbort: true, DefiniteAbortBackoffBase: 20 * time.Millisecond, DefiniteAbortBackoffMax: 160 * time.Millisecond}
}

func (s Service) pin(c context.Context, op operation.Context) (operation.Context, error) {
	if !s.ready() {
		return op, d.ErrUnavailable
	}
	if _, bound := op.Policies.Get("content"); bound {
		return op, nil
	}
	revision, err := s.Content.ActiveRevision(c, s.Fresh)
	if err != nil {
		return op, err
	}
	op.Policies, err = policy.NewSet(append(op.Policies.Refs(), policy.Ref{Name: "content", Version: revision})...)
	return op, err
}

// RandomTeam answers 1424.
func (s Service) RandomTeam(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1424", struct{}{}, func(state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		return d.RandomTeam(state, catalog, stream)
	})
}

// SetTeam answers 1425.
func (s Service) SetTeam(c context.Context, a identity.ActorContext, team []int64, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1425", SetTeamRequest{Team: team}, func(state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		return d.SetTeam(state, team)
	})
}

// GoForward answers 1426.
func (s Service) GoForward(c context.Context, a identity.ActorContext, q GoForwardRequest, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1426", q, func(state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		return d.GoForward(state, catalog, q.CampaignID, q.EventID, q.IsSucc, stream)
	})
}

// BuyWalk answers 1427.
func (s Service) BuyWalk(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1427", struct{}{}, func(state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		return d.BuyWalk(state, catalog)
	})
}

// SetCurrentHero answers 1434.
func (s Service) SetCurrentHero(c context.Context, a identity.ActorContext, team []int64, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1434", SetTeamRequest{Team: team}, func(state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		return d.SetCurrentHero(state, team)
	})
}

// GiveUpTeam answers 1435.
func (s Service) GiveUpTeam(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1435", struct{}{}, func(state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		return d.GiveUpTeam(state)
	})
}

// ShowRule answers 1536.
func (s Service) ShowRule(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.mutate(c, a, op, "1536", struct{}{}, func(state d.State, catalog d.Catalog, stream *cd.Stream) (d.Result, error) {
		return d.ShowRule(state)
	})
}

// mutate is the shared §3 transaction of every mutating MID.
func (s Service) mutate(c context.Context, a identity.ActorContext, op operation.Context, mid string, request any, apply func(d.State, d.Catalog, *cd.Stream) (d.Result, error)) (map[string]any, error) {
	if !s.ready() || !a.PlayerID.Valid() || op.ID.IsZero() || op.StartedAt.IsZero() {
		return nil, d.ErrUnavailable
	}
	op, err := s.pin(c, op)
	if err != nil {
		return nil, err
	}
	id := receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(a.PlayerID), 10), Domain: "events", Operation: "lvbu-" + mid, SemanticKey: op.ID.String()}
	fingerprint, err := receipt.FingerprintRequest(request)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, result, err := s.Timed.Run(c, op, modeProfile(), tx.Options{Isolation: tx.Serializable}, retry(), timedReceipt{receipt.Resolver{Reader: s.ReceiptRead, Identity: id, Fingerprint: fingerprint}}, func(c context.Context, sc gen.TimedScope) error {
		at := sc.Operation.DecisionAt()
		if err := s.Fence.FenceActorTx(c, sc.Tx, a, at); err != nil {
			return err
		}
		roots, err := s.Players.LockPlayerRootsTx(c, sc.Tx, a.LogicalServerID, []identity.PlayerID{a.PlayerID})
		if err != nil {
			return err
		}
		if len(roots) != 1 {
			return fmt.Errorf("%w: player root", d.ErrUnavailable)
		}
		occurrence, err := s.Events.ActiveOccurrenceTx(c, sc.Tx, int64(a.LogicalServerID), d.ActivityID, at)
		if err != nil {
			return err
		}
		if occurrence == nil {
			return fmt.Errorf("%w: the activity is not running", d.ErrRefused)
		}
		locked, err := s.Events.LockOccurrenceSharedTx(c, sc.Tx, occurrence.ID)
		if err != nil {
			return err
		}
		if locked == nil || locked.State(at) != events.PhaseRunning {
			return fmt.Errorf("%w: the activity is not running", d.ErrRefused)
		}
		occurrence = locked
		definition, err := s.Events.DefinitionTx(c, sc.Tx, occurrence.ActivityID, occurrence.DefinitionRevision)
		if err != nil {
			return err
		}
		if definition == nil {
			return d.ErrUnavailable
		}
		if definition.Body.Archetype != events.ArchetypeMinigame {
			return fmt.Errorf("%w: not a minigame", d.ErrRefused)
		}
		revision, _ := sc.Operation.Operation().Policies.Get("content")
		catalog, err := s.Content.EventLvbuCatalogTx(c, sc.Tx, revision)
		if err != nil {
			return err
		}
		day := modes.Day(at)
		initial, err := d.Initial(catalog, day)
		if err != nil {
			return err
		}
		state, score, err := s.Store.LockLvbuStateTx(c, sc.Tx, a.PlayerID, occurrence.ID, initial, at)
		if err != nil {
			return err
		}
		state = d.ResetDaily(state, day)
		if err := state.Validate(); err != nil {
			return err
		}
		stored, found, err := s.Receipts.FindTx(c, sc.Tx, id)
		if err != nil {
			return err
		}
		if found {
			if stored.RequestFingerprint != fingerprint {
				return &receipt.ConflictError{Identity: id}
			}
			return json.Unmarshal(stored.ResultPayload, &out)
		}
		stream := cd.NewStream(sc.Operation.Operation().Derive("events.lvbu/"+mid+"/v1", 0))
		transition, err := apply(state, catalog, stream)
		if err != nil {
			return err
		}
		balances := map[string]int64{}
		if err := s.debit(c, sc, a.PlayerID, transition.Cost, balances); err != nil {
			return err
		}
		if err := s.settle(c, sc, a, occurrence, mid, transition.Grants); err != nil {
			return err
		}
		if err := s.Store.SaveLvbuStateTx(c, sc.Tx, a.PlayerID, occurrence.ID, transition.State, score, at); err != nil {
			return err
		}
		recorded, _ := changes.Recorded(c)
		for key, amount := range recorded {
			balances[key] = amount
		}
		changes.WriteEconomy(transition.Reply, balances)
		out = transition.Reply
		raw, err := json.Marshal(out)
		if err != nil {
			return err
		}
		r, err := receipt.New(sc.Operation.Operation(), id, d.PolicyID, "gxb.events.lvbu.v1", raw, fingerprint)
		if err != nil {
			return err
		}
		r.PolicyVersion, r.ActorAccountUID, r.ContextID = d.PolicyID, string(a.AccountUID), a.ContextID.UUID()
		_, err = s.Receipts.PutTx(c, sc.Tx, r)
		return err
	})
	if err == nil && result.Reconciled {
		stored, ok := result.Evidence.(receipt.Receipt)
		if !ok {
			return nil, d.ErrUnavailable
		}
		err = json.Unmarshal(stored.ResultPayload, &out)
	}
	return out, err
}

func (s Service) debit(c context.Context, sc gen.TimedScope, player identity.PlayerID, cost d.Cost, balances map[string]int64) error {
	material := i5.MaterialCost{}
	if cost.Crystal > 0 {
		material.Scalars = append(material.Scalars, i5.ScalarMaterialCost{ResourceKey: "crystal", Amount: cost.Crystal})
	}
	if cost.LvbuCoin > 0 {
		material.Scalars = append(material.Scalars, i5.ScalarMaterialCost{ResourceKey: "lvbu_coin", Amount: cost.LvbuCoin})
	}
	if len(material.Scalars) == 0 {
		return nil
	}
	debited, err := s.Costs.DebitMaterialCostTx(c, sc.Tx, player, material, sc.Operation.Operation())
	if errors.Is(err, economy.ErrUnknownResource) {
		return fmt.Errorf("%w: cost unavailable", d.ErrUnavailable)
	}
	if err != nil {
		return err
	}
	for _, scalar := range debited.Scalars {
		balances[scalar.ResourceKey] = scalar.Amount
	}
	return nil
}

func (s Service) settle(c context.Context, sc gen.TimedScope, a identity.ActorContext, occurrence *events.Occurrence, mid string, grants []d.Grant) error {
	if len(grants) == 0 {
		return nil
	}
	current := sc.Operation.Operation()
	lines := make([]grant.Line, 0, len(grants))
	for _, line := range grants {
		lines = append(lines, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: line.ResourceKey, Amount: line.Amount})
	}
	businessKey := "event:" + strconv.FormatInt(occurrence.ID, 10) + ":" + strconv.FormatInt(int64(a.PlayerID), 10) + ":lvbu:" + mid + ":" + current.ID.String()
	plan := grant.Plan{PlayerID: a.PlayerID, Source: grant.SourceIdentity{Domain: "events", Operation: "lvbu-" + mid, BusinessKey: businessKey, Occurrence: strconv.FormatInt(occurrence.ID, 10), PolicyVersion: d.PolicyID}, Lines: lines}
	_, err := s.Grants.SettleGrantTx(c, sc.Tx, a, plan, current, i5.GrantTxOptions{AllowOverflowMail: true})
	return err
}

type timedReceipt struct{ receipt.Resolver }

func (r timedReceipt) ResolveTimed(c context.Context, q gen.TimedResolutionRequest) (tx.Resolution, error) {
	return r.Resolve(c, tx.ResolutionRequest{Operation: q.Operation.Operation(), CommitError: q.CommitError, Attempt: q.Attempt})
}

// Details builds the MID 229 details object for one occurrence; it is a pure
// read and never inserts.
type Details struct {
	Store   Store
	Content Content
}

func (b Details) DetailsTx(c context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if b.Store == nil || b.Content == nil || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() {
		return nil, d.ErrUnavailable
	}
	revision, err := b.Content.ActiveRevision(c, q)
	if err != nil {
		return nil, err
	}
	catalog, err := b.Content.EventLvbuCatalogTx(c, q, revision)
	if err != nil {
		return nil, err
	}
	day := modes.Day(at)
	initial, err := d.Initial(catalog, day)
	if err != nil {
		return nil, err
	}
	state, _, found, err := b.Store.ReadLvbuStateTx(c, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = initial
	}
	state = d.ResetDaily(state, day)
	return ProjectDetails(state), nil
}

// ProjectDetails renders every T0016 field: pipe strings for booleans, hero
// lists and the selection, a 1-based fourteen-element exchange array.
func ProjectDetails(state d.State) map[string]any {
	awards := make([]string, len(state.IsAwards))
	for index, award := range state.IsAwards {
		awards[index] = strconv.FormatInt(award, 10)
	}
	exchange := make([]any, len(state.ExchangeTimes))
	for index, used := range state.ExchangeTimes {
		exchange[index] = used
	}
	return map[string]any{
		"free_summon_times": state.FreeSummonTimes,
		"lucky_star":        state.LuckyStar,
		"is_awards":         strings.Join(awards, "|"),
		"daily_enter":       state.DailyEnter,
		"exchange_times":    exchange,
		"partner_ids":       d.FormatPipeIDs(state.PartnerIDs),
		"random_ids":        d.FormatPipeIDs(state.RandomIDs),
		"cur_select":        d.FormatPipeIDs(state.CurSelect),
		"campaign_id":       state.CampaignID,
		"event_id":          state.EventID,
		"status":            state.Status,
		"walk":              state.Walk,
		"fengxian_times":    state.FengxianTimes,
		"lvbusp_times":      state.LvbuSPTimes,
		"normal":            state.Normal,
		"super":             state.Super,
		"summon_times":      state.SummonTimes,
		"free_change_times": state.FreeChangeTimes,
	}
}
