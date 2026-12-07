package campaign

import (
	"context"
	"time"

	d "gxb.local/backend/v2/internal/domain/campaign"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// DropHook is one decoded event drop modifier (I11A_EVENTS_V1 ruling 10).
// Campaign owns the scope and stacking law; the adapter only decodes the hook
// the events owner serves.
type DropHook struct {
	Scope      string
	ItemKinds  []int64
	Multiplier int64
}

// DropModifiers reads the event hooks that are active on a server at one
// instant, inside the campaign transaction (owner answer 6: the owner reads,
// events never writes campaign tables).
type DropModifiers interface {
	DropHooksTx(context.Context, tx.Queryer, int64, time.Time) ([]DropHook, error)
}

// StickDropHook rolls the 1138 Stick Bless drop of one settled campaign win or
// sweep and returns the item and count the campaign grant must add. A nil hook
// means the event is not composed and no roll happens.
type StickDropHook interface {
	CampaignStickDropTx(context.Context, tx.Tx, identity.ActorContext, int64, int64, operation.Context, time.Time) (int64, int64, error)
}

// dropScope maps a campaign node type to the hook scope (EA-8): backend Normal
// is the client normal campaign, backend Super is its Elite campaign.
func dropScope(nodeType int64) string {
	switch nodeType {
	case d.Normal:
		return "normal"
	case d.Super:
		return "elite"
	default:
		return ""
	}
}

// dropModifiers is the largest multiplier per item kind for one scope, plus
// the largest multiplier of a hook that names no kinds (an operator overlay row
// with empty item_kinds, which covers every kind).
type dropModifiers struct {
	byKind    map[int64]int64
	everyKind int64
}

// empty reports whether no hook changes any count.
func (modifiers dropModifiers) empty() bool {
	return len(modifiers.byKind) == 0 && modifiers.everyKind <= 1
}

// multiplier is the largest of the kind's own multiplier and the every-kind
// multiplier.
func (modifiers dropModifiers) multiplier(kind int64) int64 {
	return max(modifiers.byKind[kind], modifiers.everyKind)
}

// dropMultipliers is the multiplier per item kind for one scope. Several
// RUNNING hooks matching the same kind take the largest, never the product
// (lead decision for E2). A hook with no item kinds covers every kind, so a
// later operator row can only be overridden by a larger multiplier.
func dropMultipliers(hooks []DropHook, scope string) dropModifiers {
	modifiers := dropModifiers{byKind: map[int64]int64{}}
	for _, hook := range hooks {
		if hook.Scope != scope || hook.Multiplier <= 1 {
			continue
		}
		if len(hook.ItemKinds) == 0 {
			if hook.Multiplier > modifiers.everyKind {
				modifiers.everyKind = hook.Multiplier
			}
			continue
		}
		for _, kind := range hook.ItemKinds {
			if hook.Multiplier > modifiers.byKind[kind] {
				modifiers.byKind[kind] = hook.Multiplier
			}
		}
	}
	return modifiers
}

// dropMultipliersTx is the modifier of a fresh roll on this node, empty when
// there is none. A first clear and a node outside normal/elite never multiply
// (EA-8).
func (s Mode) dropMultipliersTx(c context.Context, q tx.Queryer, a identity.ActorContext, nodeType int64, firstClear bool, at time.Time) (dropModifiers, error) {
	scope := dropScope(nodeType)
	if firstClear || scope == "" || s.Drops == nil {
		return dropModifiers{}, nil
	}
	hooks, err := s.Drops.DropHooksTx(c, q, int64(a.LogicalServerID), at)
	if err != nil {
		return dropModifiers{}, err
	}
	return dropMultipliers(hooks, scope), nil
}

// dropItemKindsTx reads the client item_type of every row of one drop box, once
// per roll site. An id the revision lacks is absent and takes only the
// every-kind multiplier.
func (s Mode) dropItemKindsTx(c context.Context, q tx.Queryer, revision string, catalog d.Catalog, boxID int64, modifiers dropModifiers) (map[int64]int64, error) {
	if len(modifiers.byKind) == 0 {
		return nil, nil
	}
	if s.Content == nil {
		return nil, d.ErrUnavailable
	}
	box, found := catalog.Box(boxID)
	if !found {
		return nil, nil
	}
	itemIDs := make([]int64, 0, len(box.Rows))
	seen := make(map[int64]struct{}, len(box.Rows))
	for _, row := range box.Rows {
		if _, duplicate := seen[row[0]]; duplicate {
			continue
		}
		seen[row[0]] = struct{}{}
		itemIDs = append(itemIDs, row[0])
	}
	if len(itemIDs) == 0 {
		return nil, nil
	}
	return s.Content.ItemKindsTx(c, q, revision, itemIDs)
}

// applyDropMultiplier multiplies the listed kinds and every kind the every-kind
// multiplier covers, in place.
func applyDropMultiplier(items []d.Item, modifiers dropModifiers, kinds map[int64]int64) {
	if modifiers.empty() {
		return
	}
	for index := range items {
		if multiplier := modifiers.multiplier(kinds[items[index].ItemID]); multiplier > 1 {
			items[index].Num *= multiplier
		}
	}
}
