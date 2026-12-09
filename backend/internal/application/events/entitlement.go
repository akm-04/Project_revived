package events

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/combat"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	itemsenergy "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	entitlementReceiptPrefix = "events:v2:"
	entitlementChoiceMax     = 10
	entitlementPeriodRunes   = 32
)

// Entitlement is one exact claim-ledger identity a family selected from its
// source rules: the board row, the period-bearing uniqueness key and the choice.
type Entitlement struct {
	RowID  int64
	Period string
	Choice int
}

// queryOnly narrows a transaction to the query port so a reward callback
// cannot type-assert the original handle and write.
type queryOnly struct{ q tx.Queryer }

func (reader queryOnly) QueryRow(ctx context.Context, statement string, args ...any) tx.Row {
	return reader.q.QueryRow(ctx, statement, args...)
}

// RewardReadScope is the read-only family view used to compute an entitlement's
// selected reward lines and a fresh operation's complete projection. It exposes
// no transaction, commit, exec or grant operation authority.
type RewardReadScope struct {
	Query           tx.Queryer
	Actor           identity.ActorContext
	Occurrence      domainevents.Occurrence
	Definition      DefinitionRecord
	ContentRevision string
	DecisionAt      time.Time
	// Stream is the deterministic gift-roll entropy of this entitlement, derived
	// from the grant operation and the reserved row. Deterministic gifts ignore
	// it; a gift with a drop group rolls from it, so an exact operation replay
	// keeps the same lines.
	Stream itemsenergy.UniformSource
}

// PrepareReward reads eligibility and selected lines. It must not mutate owner
// state; only the winning reservation calls it.
type PrepareReward func(context.Context, RewardReadScope) ([]domainevents.RewardLine, error)

// EntitlementResult reports the stored or granted awards and whether an
// existing entitlement answered instead of a new grant.
type EntitlementResult struct {
	Awards    []map[string]any
	Duplicate bool
}

// EntitlementStore is the narrow claim-ledger port the entitlement service uses.
type EntitlementStore interface {
	ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*Claim, error)
	InsertClaimTx(context.Context, tx.Tx, Claim) (Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, Claim, json.RawMessage) error
}

// Entitlements gives opt-in families reserve-then-grant semantics over the
// existing player_event_claims ledger and ChoiceGrant.
type Entitlements struct {
	Claims EntitlementStore
	Grant  ChoiceGrant
}

// PermanentPeriod is the one non-daily entitlement period.
func PermanentPeriod() string { return ClaimPeriodPermanent }

// GameDayPeriod is the period identity of the game day containing at. It uses
// the existing 05:00 GMT+8 calendar and never the process clock.
func GameDayPeriod(at time.Time) string {
	return "day:" + strconv.FormatInt(modes.Day(at), 10)
}

// ValidPeriod reports whether a family period can be stored by the existing
// player_event_claims period column: valid UTF-8, one to thirty-two runes, not
// blank and without control characters.
func ValidPeriod(period string) bool {
	if !utf8.ValidString(period) || utf8.RuneCountInString(period) < 1 || utf8.RuneCountInString(period) > entitlementPeriodRunes {
		return false
	}
	if strings.TrimSpace(period) == "" {
		return false
	}
	for _, character := range period {
		if unicode.IsControl(character) {
			return false
		}
	}
	return true
}

func entitlementGrantReceipt(occurrenceID, playerID int64, entitlement Entitlement) string {
	return entitlementReceiptPrefix + strconv.FormatInt(occurrenceID, 10) + ":" + strconv.FormatInt(playerID, 10) + ":" +
		strconv.FormatInt(entitlement.RowID, 10) + ":" + strconv.Itoa(len(entitlement.Period)) + ":" + entitlement.Period
}

func (service Entitlements) ready() bool {
	return service.Claims != nil
}

// ClaimTx reserves the exact claim-ledger row first, prepares the selected
// lines only after winning that reservation, grants them and stores the strict
// awards-only body in the caller's transaction. An existing or losing row
// answers its stored awards and never runs the callback.
func (service Entitlements) ClaimTx(ctx context.Context, scope MutationScope, entitlement Entitlement, prepare PrepareReward) (EntitlementResult, error) {
	return service.claim(ctx, scope, entitlement, nil, prepare)
}

// ClaimPurchaseTx keeps reservation, debit, grant and the stored awards-only
// reply in one transaction. The winning reservation settles through i5's union
// prepare before either the debit or the grant writes; a duplicate reservation
// answers its stored awards and never debits.
func (service Entitlements) ClaimPurchaseTx(ctx context.Context, scope MutationScope, entitlement Entitlement, cost appi5.MaterialCost, prepare PrepareReward) (EntitlementResult, error) {
	return service.claim(ctx, scope, entitlement, &cost, prepare)
}

func (service Entitlements) claim(ctx context.Context, scope MutationScope, entitlement Entitlement, cost *appi5.MaterialCost, prepare PrepareReward) (EntitlementResult, error) {
	if !service.ready() || scope.Tx == nil || prepare == nil || !scope.Actor.PlayerID.Valid() || scope.Occurrence.ID <= 0 ||
		scope.ContentRevision == "" {
		return EntitlementResult{}, ErrUnavailable
	}
	if entitlement.RowID <= 0 || entitlement.Choice < 1 || entitlement.Choice > entitlementChoiceMax || !ValidPeriod(entitlement.Period) {
		return EntitlementResult{}, ErrClaimMalformed
	}
	playerID := int64(scope.Actor.PlayerID)
	occurrenceID := scope.Occurrence.ID
	grantReceipt := entitlementGrantReceipt(occurrenceID, playerID, entitlement)

	stored, err := service.Claims.ClaimTx(ctx, scope.Tx, playerID, occurrenceID, entitlement.RowID, entitlement.Period)
	if err != nil {
		return EntitlementResult{}, err
	}
	if stored != nil {
		return storedEntitlement(*stored, entitlement)
	}
	claim := Claim{PlayerID: playerID, OccurrenceID: occurrenceID, Tier: entitlement.RowID, Period: entitlement.Period,
		Choice: entitlement.Choice, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(), GrantReceipt: grantReceipt}
	inserted, won, err := service.Claims.InsertClaimTx(ctx, scope.Tx, claim)
	if err != nil {
		return EntitlementResult{}, err
	}
	if !won {
		return storedEntitlement(inserted, entitlement)
	}
	lines, err := prepare(ctx, RewardReadScope{Query: queryOnly{q: scope.Tx}, Actor: scope.Actor, Occurrence: scope.Occurrence,
		Definition: scope.Definition, ContentRevision: scope.ContentRevision, DecisionAt: scope.TimedOperation.DecisionAt(),
		Stream: combat.NewStream(scope.GrantOperation.Derive("events.claim.gift/v1", uint64(entitlement.RowID)))})
	if err != nil {
		return EntitlementResult{}, err
	}
	var awards []map[string]any
	if cost == nil {
		awards, err = service.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, scope.ContentRevision, grantReceipt)
	} else {
		awards, err = service.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, *cost, scope.ContentRevision, grantReceipt, false)
	}
	if err != nil {
		return EntitlementResult{}, err
	}
	body, version, err := payload.Encode(claimStoredReply{Awards: awards})
	if err != nil {
		return EntitlementResult{}, err
	}
	claim.PayloadVersion = version
	if err := service.Claims.UpdateClaimReplyTx(ctx, scope.Tx, claim, body); err != nil {
		return EntitlementResult{}, err
	}
	return EntitlementResult{Awards: awards}, nil
}

func storedEntitlement(stored Claim, entitlement Entitlement) (EntitlementResult, error) {
	if stored.Choice != entitlement.Choice {
		return EntitlementResult{}, claimRejected("the reward row is already claimed with another choice")
	}
	if len(stored.AwardBody) == 0 {
		return EntitlementResult{}, errors.New("events: the stored entitlement has no award body")
	}
	var reply claimStoredReply
	if err := payload.Decode("player_event_claims", stored.PayloadVersion, stored.AwardBody, &reply); err != nil {
		return EntitlementResult{}, err
	}
	return EntitlementResult{Awards: reply.Awards, Duplicate: true}, nil
}
