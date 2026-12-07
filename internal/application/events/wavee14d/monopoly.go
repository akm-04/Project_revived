package wavee14d

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee14d"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
)

// MonopolyMove serves MID 3045 FIFTH_ANNI_MONOPOLY_MOVE: one die, then any
// chained type-five bonus steps, split into the animations the window replays.
func (c *Child) MonopolyMove(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, monopolyMoveAction, "monopoly_move", mustJSON(map[string]any{}),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.monopolyMoveBody(ctx, scope)
		})
}

func (c *Child) monopolyMoveBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	day := dayOf(scope.TimedOperation.DecisionAt())
	state, stored, err := c.loadMonopoly(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	state = state.DailyGrant(day).Normalize()
	if state.MoveTimes <= 0 {
		return nil, refused("no dice is left")
	}
	state.MoveTimes--
	ordinal := uint64(0)
	next := func(label string) uint64 {
		value := drawValue(scope.GrantOperation, label, ordinal)
		ordinal++
		return value
	}
	dice := int64(1 + next("events.wavee14d.monopoly.dice/v1")%6)
	entries := make([]any, 0, 2)
	steps := dice
	for chain := 0; chain < d.MonopolyMoveLimit && steps > 0; chain++ {
		advanced, segments, laps := d.MonopolyAdvance(state, steps)
		state = advanced
		chained := int64(0)
		for index, segment := range segments {
			last := index == len(segments)-1
			tileType := d.MonopolyTileTypes[segment.Tile-1]
			pick, err := d.MonopolyPick(tileType, next("events.wavee14d.monopoly.award/v1"))
			if err != nil {
				return nil, ruleError(err)
			}
			lines, extra, ok := d.MonopolyLines(tileType, pick)
			if !ok {
				return nil, appevents.ErrUnavailable
			}
			awards, err := c.grantLines(ctx, scope, "monopoly", int64(ordinal), lines)
			if err != nil {
				return nil, err
			}
			// award_id indexes the award table's message column (1-based).
			awardID := int64(pick + 1)
			// round starts at 1, so the fifth completed lap enters round six.
			if last && laps > 0 && (state.Round-1)%d.MonopolyExtraLaps == 0 {
				extraLines, ok := d.GiftLines(d.MonopolyExtraGiftID)
				if !ok {
					return nil, appevents.ErrUnavailable
				}
				lapAwards, err := c.grantLines(ctx, scope, "monopoly_lap", int64(ordinal), extraLines)
				if err != nil {
					return nil, err
				}
				awards = append(awards, lapAwards...)
			}
			entries = append(entries, map[string]any{"move": segment.Move, "award_id": awardID, "awards": monopolyAwards(awards)})
			if last && tileType == 5 {
				chained = extra
			}
		}
		steps = chained
	}
	if err := c.saveBody(ctx, scope, scope.Actor.PlayerID, 1, d.StatePeriod, "mono_state", stored, state.Normalize()); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"move_info": entries})
}

func (c *Child) grantLines(ctx context.Context, scope appevents.MutationScope, label string, ordinal int64, lines []events.RewardLine) ([]map[string]any, error) {
	if len(lines) == 0 {
		return []map[string]any{}, nil
	}
	key := fmt.Sprintf("event:1232:%d:%d:%s:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), label, ordinal, scope.TimedOperation.Operation().ID.String())
	return c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, scope.ContentRevision, key)
}

func monopolyAwards(awards []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(awards))
	for _, a := range awards {
		row := make(map[string]any, len(a)+2)
		for k, v := range a {
			row[k] = v
		}
		if _, ok := row["is_partner"]; !ok {
			row["is_partner"] = int64(0)
		}
		if _, ok := row["to_stone"]; !ok {
			row["to_stone"] = int64(0)
		}
		out = append(out, row)
	}
	return out
}

func drawValue(operationContext operation.Context, label string, ordinal uint64) uint64 {
	derived := operationContext.Derive(label, ordinal)
	return binary.BigEndian.Uint64(derived[:8])
}
