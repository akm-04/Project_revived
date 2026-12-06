package socialrecall

import (
	"context"
	"errors"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/application/characterasset"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/logicalserver"
	domain "gxb.local/backend/v2/internal/domain/socialrecall"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var (
	// ErrReturningFacts is a returning-player binding the owner cannot express.
	ErrReturningFacts = errors.New("social recall: invalid returning binding facts")
	// ErrReturningRefused is the permanent refusal of a second summoner in one
	// event occurrence window.
	ErrReturningRefused = errors.New("social recall: returning player already bound a summoner")
	// ErrReturningIneligible is the permanent refusal of a summoner confirmation
	// by a player with no returning-player evidence.
	ErrReturningIneligible = errors.New("social recall: caller is not a returning player")
)

// ReturningRecall is one completed recall whose target is the returning player.
type ReturningRecall struct {
	PlayerID    identity.PlayerID
	CompletedAt time.Time
}

// ReturningProjection is event 1178's read of the owner's completed recall
// tasks: the latest recall that summoned this player and the friends this player
// summoned inside the occurrence window.
type ReturningProjection struct {
	LastRecall *ReturningRecall
	Summoned   []identity.PlayerID
}

// ReturningReader is the bounded read port of the returning-player event.
type ReturningReader interface {
	ReadReturningProjectionTx(context.Context, tx.Queryer, identity.PlayerID, identity.LogicalServerID, time.Time, time.Time, int) (ReturningProjection, error)
}

// ReturningBindingState is the durable state one binding attempt must see:
// any summoner already bound to the actor inside the window, the exact pair's
// earlier completion, and whether a recall task targets the actor at all (the
// owner's own evidence that the actor was a recall target).
type ReturningBindingState struct {
	Summoner      identity.PlayerID
	WindowBound   bool
	PairCompleted bool
	Summoned      bool
}

// ReturningBinding is the completed task row a confirmed summoner bridge keeps.
type ReturningBinding struct {
	OperationID     ids.UUID
	Summoner        identity.PlayerID
	Actor           identity.PlayerID
	LogicalServerID identity.LogicalServerID
	ContentRevision string
	PolicyVersion   string
	StartedAt       time.Time
	ExpiresAt       time.Time
	CompletedAt     time.Time
}

func (binding ReturningBinding) Validate() error {
	if binding.OperationID.IsZero() || !binding.Summoner.Valid() || !binding.Actor.Valid() || binding.Summoner == binding.Actor || !binding.LogicalServerID.Valid() {
		return ErrReturningFacts
	}
	if logicalserver.PlayerRegion(binding.Summoner) != binding.LogicalServerID || logicalserver.PlayerRegion(binding.Actor) != binding.LogicalServerID {
		return ErrReturningFacts
	}
	if characterasset.ValidateExactRevisionID(binding.ContentRevision) != nil || strings.TrimSpace(binding.PolicyVersion) == "" {
		return ErrReturningFacts
	}
	if binding.StartedAt.IsZero() || binding.CompletedAt.IsZero() || !binding.CompletedAt.Before(binding.ExpiresAt) || binding.CompletedAt.Before(binding.StartedAt) {
		return ErrReturningFacts
	}
	return nil
}

// ReturningBindOwner is the socialrecall store port of the bridge.
type ReturningBindOwner interface {
	ReadReturningBindingTx(context.Context, tx.Queryer, identity.PlayerID, identity.PlayerID, identity.LogicalServerID, time.Time, time.Time) (ReturningBindingState, error)
	InsertReturningBindingTx(context.Context, tx.Tx, ReturningBinding) error
}

// ReturningRules supplies the owner's start rules at the pinned content
// revision, so the offline gap that qualifies a returning player is the same
// one the recall start gate uses.
type ReturningRules interface {
	SocialRecallRulesTx(context.Context, tx.Queryer, string) (domain.StartRules, error)
}

// ReturningPresence reads the SocialPresence owner's last offline transition.
// No row means the player never completed a session, so the gap is unknown.
type ReturningPresence interface {
	LastSeenAtTx(context.Context, tx.Queryer, []identity.PlayerID) (map[identity.PlayerID]time.Time, error)
}

// SummonerDirectory resolves the summoner's canonical logical server.
type SummonerDirectory interface {
	ServerTx(context.Context, tx.Queryer, identity.PlayerID) (identity.LogicalServerID, bool, error)
}

// ReturningBinder records the returning player's confirmed summoner as one
// completed socialrecall task. It locks both player roots canonically, refuses a
// caller that is not a returning player under the owner's own recall rule, and
// never calls Starter.StartTx, whose contract requires the target to be offline.
type ReturningBinder struct {
	Players   playerroot.TxLocker
	Directory SummonerDirectory
	Owner     ReturningBindOwner
	Rules     ReturningRules
	Presence  ReturningPresence
}

func (binder ReturningBinder) BindTx(ctx context.Context, transaction tx.Tx, actor, summoner identity.PlayerID, server identity.LogicalServerID, windowStart, at time.Time, contentRevision, policyVersion string, operationID ids.UUID) error {
	if binder.Players == nil || binder.Directory == nil || binder.Owner == nil || binder.Rules == nil || binder.Presence == nil || transaction == nil || !actor.Valid() || !summoner.Valid() || actor == summoner || !server.Valid() || logicalserver.PlayerRegion(actor) != server || logicalserver.PlayerRegion(summoner) != server || windowStart.IsZero() || at.IsZero() || windowStart.After(at) || operationID.IsZero() {
		return ErrReturningFacts
	}
	at = at.UTC()
	windowStart = windowStart.UTC()
	players, err := playerroot.CanonicalPlayerIDs([]identity.PlayerID{actor, summoner})
	if err != nil {
		return err
	}
	roots, err := binder.Players.LockPlayerRootsTx(ctx, transaction, server, players)
	if err != nil {
		return err
	}
	if len(roots) != len(players) {
		return ErrReturningFacts
	}
	for index, root := range roots {
		if root.Validate() != nil || root.PlayerID != players[index] || root.LogicalServerID != server {
			return ErrReturningFacts
		}
	}
	summonerServer, found, err := binder.Directory.ServerTx(ctx, transaction, summoner)
	if err != nil {
		return err
	}
	if !found || summonerServer != server {
		return ErrReturningFacts
	}
	state, err := binder.Owner.ReadReturningBindingTx(ctx, transaction, actor, summoner, server, windowStart, at)
	if err != nil {
		return err
	}
	if state.PairCompleted {
		return nil
	}
	rules, err := binder.Rules.SocialRecallRulesTx(ctx, transaction, contentRevision)
	if err != nil {
		return err
	}
	lastSeen, err := binder.Presence.LastSeenAtTx(ctx, transaction, []identity.PlayerID{actor})
	if err != nil {
		return err
	}
	if !domain.ReturningEligible(state.Summoned, lastSeen[actor], rules.Limits, at) {
		return ErrReturningIneligible
	}
	if state.WindowBound && state.Summoner != summoner {
		return ErrReturningRefused
	}
	binding := ReturningBinding{
		OperationID: operationID, Summoner: summoner, Actor: actor, LogicalServerID: server,
		ContentRevision: contentRevision, PolicyVersion: policyVersion,
		StartedAt: at.Add(-time.Second), ExpiresAt: at.Add(time.Second), CompletedAt: at,
	}
	if err := binding.Validate(); err != nil {
		return err
	}
	return binder.Owner.InsertReturningBindingTx(ctx, transaction, binding)
}
