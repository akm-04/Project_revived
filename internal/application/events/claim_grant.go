package events

import (
	"context"
	"strconv"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	domainsummon "gxb.local/backend/v2/internal/domain/summon"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ChoiceGrant settles one tier choice inside the caller's transaction: a hero
// line grants its character entity, item and currency lines go through i5. MID
// 231 claims and settlement share it (I11A-2 E4c); the caller writes the claim
// row in the same transaction.
type ChoiceGrant struct {
	HeroContent HeroContent
	Heroes      HeroOwner
	Fragments   HeroFragments
	Grants      GrantSettler
	HeroWire    HeroWire
	// Exchange is the optional i5 full-plan settler SettlePurchaseTx requires
	// when a choice carries a price. Item-only and free claims never need it.
	Exchange MaterialSettler
}

// MaterialSettler is the i5 Prepare/Apply seam that closes debit and grant
// locks in one canonical union before either side writes.
type MaterialSettler interface {
	PrepareMaterialExchangeGrantTx(context.Context, tx.Tx, identity.ActorContext, appi5.MaterialExchangeRequest, operation.Context) (*appi5.PreparedMaterialExchange, error)
	ApplyMaterialExchangeTx(context.Context, tx.Tx, *appi5.PreparedMaterialExchange) (appi5.MaterialExchangeResult, error)
}

func (g ChoiceGrant) ready() bool {
	return g.HeroContent != nil && g.Heroes != nil && g.Fragments != nil && g.Grants != nil && g.HeroWire != nil
}

// Grant resolves the chosen choice and awards it, returning the stock award
// entries in definition order. A hero the player already owns becomes its stone
// instead (the item-box rule, 1071 tiers 2-5). An earned reward over a full
// stack waits in overflow mail instead of refusing the claim
// (EVENTS_SETTLEMENT_OVERFLOW_V1 ruling 4).
func (g ChoiceGrant) Grant(ctx context.Context, transaction tx.Tx, actor identity.ActorContext, op operation.Context, occurrence *events.Occurrence, tier events.Tier, choiceIndex int, revision string) ([]map[string]any, error) {
	return g.GrantWithOptions(ctx, transaction, actor, op, occurrence, tier, choiceIndex, revision, appi5.GrantTxOptions{AllowOverflowMail: true})
}

// GrantWithOptions is Grant with the caller's grant orchestration options. An
// ENDED settlement passes AllowOverflowMail so an earned fragment over a full
// stack waits in overflow mail instead of refusing the tier
// (EVENTS_SETTLEMENT_OVERFLOW_V1 ruling 4); MID 231 free claims pass it too.
func (g ChoiceGrant) GrantWithOptions(ctx context.Context, transaction tx.Tx, actor identity.ActorContext, op operation.Context, occurrence *events.Occurrence, tier events.Tier, choiceIndex int, revision string, opts appi5.GrantTxOptions) ([]map[string]any, error) {
	choice := tier.Choices[choiceIndex-1]
	if len(choice.Lines) == 0 {
		return nil, claimRejected("the tier choice was not expanded at deploy")
	}
	if occurrence == nil {
		return nil, ErrUnavailable
	}
	return g.grantLines(ctx, transaction, actor, op, occurrence, choice.Lines, revision, claimBusinessKey(occurrence.ID, int64(actor.PlayerID), tier.ID), opts)
}

// GrantLines awards explicit reward lines under the caller's supplied business
// identity. Daily callers pass their persisted claim receipt (period included),
// so one day's fungible grant can never collide with another's. A free claim
// routes a full-stack excess to overflow mail (EVENTS_SETTLEMENT_OVERFLOW_V1
// ruling 4), like every other earned-grant path.
func (g ChoiceGrant) GrantLines(ctx context.Context, transaction tx.Tx, actor identity.ActorContext, op operation.Context, occurrence *events.Occurrence, lines []events.RewardLine, revision string, businessKey string) ([]map[string]any, error) {
	return g.grantLines(ctx, transaction, actor, op, occurrence, lines, revision, businessKey, appi5.GrantTxOptions{AllowOverflowMail: true})
}

func (g ChoiceGrant) grantLines(ctx context.Context, transaction tx.Tx, actor identity.ActorContext, op operation.Context, occurrence *events.Occurrence, lines []events.RewardLine, revision string, businessKey string, opts appi5.GrantTxOptions) ([]map[string]any, error) {
	if err := validateGrantArguments(transaction, occurrence, actor, businessKey, lines); err != nil {
		return nil, err
	}
	// A mixed or fungible line needs the i5 settler; refuse before any hero
	// roster lock or award so a missing capability cannot leave a partial effect.
	if hasFungibleLine(lines) && g.Grants == nil {
		return nil, ErrUnavailable
	}
	awards, fungible, err := g.resolveGrantLines(ctx, transaction, actor, op, lines, revision)
	if err != nil {
		return nil, err
	}
	if len(fungible) == 0 {
		return awards, nil
	}
	// A duplicate hero converts to a stone line, so even a hero-only request
	// reaches the fungible settler here; a missing port fails closed, never panics.
	if g.Grants == nil {
		return nil, ErrUnavailable
	}
	if _, err := g.Grants.SettleGrantTx(ctx, transaction, actor, eventGrantPlan(actor.PlayerID, occurrence.ID, fungible, businessKey), op, opts); err != nil {
		return nil, err
	}
	return awards, nil
}

// SettlePurchaseTx settles one priced choice inside the caller's transaction.
// The i5 union closes the debit and grant locks before Apply writes either side,
// so a debit never precedes a lower-ranked grant lock (722 -> 610). A free
// choice keeps the GrantLines path with overflow mail allowed; a priced choice
// keeps the caller's explicit flag.
func (g ChoiceGrant) SettlePurchaseTx(ctx context.Context, transaction tx.Tx, actor identity.ActorContext, op operation.Context, occurrence *events.Occurrence, lines []events.RewardLine, cost appi5.MaterialCost, revision string, businessKey string, allowOverflowMail bool) ([]map[string]any, error) {
	if len(cost.Scalars) == 0 && len(cost.Stacks) == 0 {
		return g.grantLines(ctx, transaction, actor, op, occurrence, lines, revision, businessKey, appi5.GrantTxOptions{AllowOverflowMail: true})
	}
	if g.Exchange == nil {
		return nil, ErrUnavailable
	}
	if err := validateGrantArguments(transaction, occurrence, actor, businessKey, lines); err != nil {
		return nil, err
	}
	awards, fungible, err := g.resolveGrantLines(ctx, transaction, actor, op, lines, revision)
	if err != nil {
		return nil, err
	}
	if len(fungible) == 0 {
		return nil, claimRejected("the priced choice has no fungible reward")
	}
	prepared, err := g.Exchange.PrepareMaterialExchangeGrantTx(ctx, transaction, actor, appi5.MaterialExchangeRequest{
		Cost: cost, Restoration: eventGrantPlan(actor.PlayerID, occurrence.ID, fungible, businessKey), AllowOverflowMail: allowOverflowMail,
	}, op)
	if err != nil {
		return nil, err
	}
	if _, err := g.Exchange.ApplyMaterialExchangeTx(ctx, transaction, prepared); err != nil {
		return nil, err
	}
	return awards, nil
}

func validateGrantArguments(transaction tx.Tx, occurrence *events.Occurrence, actor identity.ActorContext, businessKey string, lines []events.RewardLine) error {
	if transaction == nil || occurrence == nil || !actor.PlayerID.Valid() || businessKey == "" {
		return ErrUnavailable
	}
	if len(lines) == 0 {
		return claimRejected("the grant carries no reward lines")
	}
	return nil
}

func eventGrantPlan(playerID identity.PlayerID, occurrenceID int64, lines []grant.Line, businessKey string) grant.Plan {
	return grant.Plan{
		PlayerID: playerID,
		Source: grant.SourceIdentity{
			Domain: "events", Operation: "claim",
			BusinessKey: businessKey,
			Occurrence:  strconv.FormatInt(occurrenceID, 10), PolicyVersion: ClaimPolicyVersion,
		},
		Lines: lines,
	}
}

// ResolveLinesTx awards any hero entities in lines (or converts duplicates to
// fragments) inside transaction and returns the remaining fungible grant lines.
// Hero locks and writes stay below every i5 rank.
func (g ChoiceGrant) ResolveLinesTx(ctx context.Context, transaction tx.Tx, actor identity.ActorContext, op operation.Context, lines []events.RewardLine, revision string) ([]map[string]any, []grant.Line, error) {
	if transaction == nil || !actor.PlayerID.Valid() || len(lines) == 0 {
		return nil, nil, ErrUnavailable
	}
	return g.resolveGrantLines(ctx, transaction, actor, op, lines, revision)
}

// resolveGrantLines awards hero entities and returns the fungible lines the
// caller's settler grants. Hero locks and writes stay below every i5 rank.
func (g ChoiceGrant) resolveGrantLines(ctx context.Context, transaction tx.Tx, actor identity.ActorContext, op operation.Context, lines []events.RewardLine, revision string) ([]map[string]any, []grant.Line, error) {
	if hasHeroLine(lines) {
		if g.Heroes == nil || g.HeroContent == nil || g.Fragments == nil || g.HeroWire == nil {
			return nil, nil, ErrUnavailable
		}
		if err := g.Heroes.LockStoryRosterTx(ctx, transaction, actor.PlayerID); err != nil {
			return nil, nil, err
		}
	}
	awards := make([]map[string]any, len(lines))
	fungible := make([]grant.Line, 0, len(lines))
	type pendingHero struct {
		index  int
		itemID int64
	}
	var pending []pendingHero
	plannedOrigins := map[int64]bool{}
	for index, line := range lines {
		switch line.Kind {
		case events.RewardKindItem:
			awards[index] = itemAward(line.ItemID, line.Amount)
			fungible = append(fungible, grant.Line{Kind: grant.StackItem, ItemID: line.ItemID, Amount: line.Amount})
		case events.RewardKindCurrency:
			awards[index] = currencyAward(line.ResourceKey, line.Amount)
			fungible = append(fungible, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: line.ResourceKey, Amount: line.Amount})
		case events.RewardKindHero:
			policy, err := g.HeroContent.HeroNormalSummonTx(ctx, transaction, revision, line.ItemID)
			if err != nil {
				return nil, nil, err
			}
			owned := plannedOrigins[policy.Template.OriginTableID]
			if !owned {
				owned, err = g.Heroes.OwnsOriginTx(ctx, transaction, actor.PlayerID, policy.Template.OriginTableID)
				if err != nil {
					return nil, nil, err
				}
			}
			if !owned {
				plannedOrigins[policy.Template.OriginTableID] = true
				pending = append(pending, pendingHero{index: index, itemID: line.ItemID})
				continue
			}
			stone, err := g.Fragments.HeroFragmentsTx(ctx, transaction, revision, policy.Template.OriginTableID)
			if err != nil {
				return nil, nil, err
			}
			awards[index] = stoneAward(stone[0], stone[1])
			fungible = append(fungible, grant.Line{Kind: grant.StackItem, ItemID: stone[0], Amount: stone[1]})
		default:
			return nil, nil, claimRejected("the tier choice has an unknown reward kind")
		}
	}
	for _, hero := range pending {
		granted, admission, err := g.Heroes.AwardStoryPartnerTx(ctx, transaction, actor.PlayerID, hero.itemID, revision, op)
		if err != nil {
			return nil, nil, err
		}
		if admission == nil {
			// A hero drawn twice in one batch is already owned by the time its
			// second award runs; it converts to stones like any duplicate.
			stone, err := g.Fragments.HeroFragmentsTx(ctx, transaction, revision, granted.OriginTableID)
			if err != nil {
				return nil, nil, err
			}
			awards[hero.index] = stoneAward(stone[0], stone[1])
			fungible = append(fungible, grant.Line{Kind: grant.StackItem, ItemID: stone[0], Amount: stone[1]})
			continue
		}
		wire, err := g.HeroWire(granted)
		if err != nil {
			return nil, nil, err
		}
		wire["is_partner"] = true
		wire["to_stone"] = false
		// The client assigns one to a partner award itself; item_num keeps the
		// shared awards[] conformance path happy.
		wire["item_num"] = int64(1)
		awards[hero.index] = wire
	}
	return awards, fungible, nil
}

func hasHeroLine(lines []events.RewardLine) bool {
	for _, line := range lines {
		if line.Kind == events.RewardKindHero {
			return true
		}
	}
	return false
}

func hasFungibleLine(lines []events.RewardLine) bool {
	for _, line := range lines {
		if line.Kind == events.RewardKindItem || line.Kind == events.RewardKindCurrency {
			return true
		}
	}
	return false
}

func itemAward(itemID, amount int64) map[string]any {
	return map[string]any{"table_id": itemID, "item_num": amount, "is_partner": false, "to_stone": false}
}

func stoneAward(itemID, amount int64) map[string]any {
	return map[string]any{"table_id": itemID, "item_num": amount, "is_partner": false, "to_stone": true}
}

// currencyAward names the resource with the extra key the stock award window
// reads to pick its icon (AlertAwardWindow.lua:373-384, :193-194). The event
// gachapon summon_coin entry also carries type, the key that window checks first.
func currencyAward(resourceKey string, amount int64) map[string]any {
	award := map[string]any{"table_id": int64(-1), "item_num": amount, resourceKey: amount}
	if resourceKey == domainsummon.TradingCardResourceKey {
		award["type"] = resourceKey
	}
	return award
}
