package operatorgrant

import (
	"context"
	"errors"

	"gxb.local/backend/v2/internal/application/characterhero"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// CommandHeroSet is the M5 typed Hero stat edit.
const CommandHeroSet = "player.hero.set"

const (
	CodeHeroTarget  = "OPERATOR_HERO_TARGET"
	CodeHeroRange   = "OPERATOR_HERO_RANGE"
	CodeHeroUnknown = "OPERATOR_HERO_UNKNOWN"

	// maxStoredHeroColor is the persistent Hero column cap; the owner refuses
	// above the player's current max-color policy (7 today) with the same code.
	maxStoredHeroColor int64 = 16
)

type heroSetPayload struct {
	Target targetPayload `json:"target"`
	Hero   int64         `json:"hero"`
	Level  *int64        `json:"level,omitempty"`
	Star   *int64        `json:"star,omitempty"`
	Color  *int64        `json:"color,omitempty"`
}

// HeroStatsEditor is the characterhero owner's operator stat port. It runs in
// the operator bus transaction and writes the owner's receipt.
type HeroStatsEditor interface {
	SetOperatorHeroStatsTx(context.Context, tx.Tx, appi5.AdminOperator, identity.PlayerID, int64, characterhero.OperatorHeroStats, string, operation.Context) (characterhero.OperatorHeroStatsResult, error)
}

// HeroCommands applies player.hero.set on the operator bus and serves the
// player.heroes picker read.
type HeroCommands struct {
	Directory playerdirectory.OperatorReader
	Editor    HeroStatsEditor
}

func (commands HeroCommands) Handlers() map[string]operator.Handler {
	return map[string]operator.Handler{CommandHeroSet: commands.heroSetHandler}
}

// Module is the Heroes part of the player module: one typed edit and the
// picker read. Awakening stays out: it follows objective state.
func (commands HeroCommands) Module() operator.Module {
	return operator.Module{
		ID:         "player",
		Title:      "Players",
		Role:       operator.RoleRoot,
		LogChannel: "player",
		Commands: []operator.CommandSpec{
			{Name: CommandHeroSet, Class: operator.ClassLive, Help: "Set one hero's level, star or color for one player. The game's player-level-qualified Hero cap and the current max-color policy apply. Awakening is not editable. The player sees the change after relog.", Fields: []operator.Field{
				operator.NewField("target", operator.FieldObject, true, "exactly one player in player_ids"),
				operator.NewField("hero", operator.FieldInt, true, "partner_id of a hero the player owns").Bounded(1, 9_999_999_999),
				operator.NewField("level", operator.FieldInt, false, "1 to the player-level-qualified Hero cap").Bounded(1, character.MaxHeroLevel),
				operator.NewField("star", operator.FieldInt, false, "star to set").Bounded(1, character.MaxHeroStar),
				operator.NewField("color", operator.FieldInt, false, "color to set, up to the current max-color policy").Bounded(1, maxStoredHeroColor),
			}, Handler: commands.heroSetHandler},
		},
		Reads: []operator.Read{
			{Name: "player.heroes", Help: "Heroes of one player with their partner identity, level, star and color for the editor picker.", Fields: []operator.Field{
				operator.NewField("player_id", operator.FieldInt, true, "player id"),
			}},
		},
	}
}

func (commands HeroCommands) heroSetHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	if commands.Editor == nil || commands.Directory == nil || scope.Tx == nil {
		return nil, operator.ErrUnavailable
	}
	var payload heroSetPayload
	if err := decodePayload(command.Payload, &payload); err != nil {
		return nil, operator.Refuse(operator.CodePayloadInvalid, err.Error(), nil)
	}
	playerID, targetErr := heroTargetPlayer(payload.Target)
	if targetErr != nil {
		return nil, targetErr
	}
	if payload.Hero <= 0 {
		return nil, operator.Refuse(operator.CodePayloadInvalid, "hero must be a positive partner id", nil)
	}
	edit, editErr := heroStatEdit(payload)
	if editErr != nil {
		return nil, editErr
	}
	if _, exists, readErr := commands.Directory.OperatorPlayerTx(ctx, scope.Tx, playerID); readErr != nil {
		return nil, readErr
	} else if !exists {
		return nil, operator.Refuse(operator.CodePlayerUnknown, "the player does not exist", map[string]int64{"player_id": int64(playerID)})
	}
	admin := appi5.AdminOperator{ID: command.Envelope.Principal, ReasonCode: command.Envelope.Reason}
	result, err := commands.Editor.SetOperatorHeroStatsTx(ctx, scope.Tx, admin, playerID, payload.Hero, edit, recipientKey(command.Envelope.SemanticKey, int64(playerID)), scope.Operation)
	if err != nil {
		return nil, heroStatRefusal(err)
	}
	return result, nil
}

// heroTargetPlayer accepts the shared target shape but only the single-player
// form: one command, one player, no bulk.
func heroTargetPlayer(target targetPayload) (identity.PlayerID, error) {
	selector, err := target.selector()
	if err != nil || selector != "players" || len(target.PlayerIDs) != 1 {
		return 0, operator.Refuse(CodeHeroTarget, "target must name exactly one player through player_ids", nil)
	}
	playerID := identity.PlayerID(target.PlayerIDs[0])
	if !playerID.Valid() {
		return 0, operator.Refuse(CodeHeroTarget, "the player id is not valid", nil)
	}
	return playerID, nil
}

func heroStatEdit(payload heroSetPayload) (characterhero.OperatorHeroStats, error) {
	if payload.Level == nil && payload.Star == nil && payload.Color == nil {
		return characterhero.OperatorHeroStats{}, operator.Refuse(operator.CodePayloadInvalid, "set at least one of level, star and color", nil)
	}
	if payload.Level != nil && (*payload.Level < 1 || *payload.Level > character.MaxHeroLevel) {
		return characterhero.OperatorHeroStats{}, heroRangeRefusal("level", *payload.Level, 1, character.MaxHeroLevel)
	}
	if payload.Star != nil && (*payload.Star < 1 || *payload.Star > character.MaxHeroStar) {
		return characterhero.OperatorHeroStats{}, heroRangeRefusal("star", *payload.Star, 1, character.MaxHeroStar)
	}
	if payload.Color != nil && (*payload.Color < 1 || *payload.Color > maxStoredHeroColor) {
		return characterhero.OperatorHeroStats{}, heroRangeRefusal("color", *payload.Color, 1, maxStoredHeroColor)
	}
	return characterhero.OperatorHeroStats{Level: payload.Level, Star: payload.Star, Color: payload.Color}, nil
}

func heroRangeRefusal(field string, requested, min, max int64) error {
	return operator.Refuse(CodeHeroRange, field+" is outside the allowed range", map[string]any{"field": field, "requested": requested, "min": min, "max": max})
}

func heroStatRefusal(err error) error {
	var rangeErr *characterhero.OperatorHeroRangeError
	var conflict *receipt.ConflictError
	switch {
	case errors.As(err, &rangeErr):
		return operator.Refuse(CodeHeroRange, rangeErr.Error(), map[string]any{"field": rangeErr.Field, "requested": rangeErr.Requested, "min": rangeErr.Min, "max": rangeErr.Max})
	case errors.Is(err, characterhero.ErrHeroNotFound):
		return operator.Refuse(CodeHeroUnknown, "the player does not own this hero", nil)
	case errors.As(err, &conflict):
		return operator.Refuse(operator.CodeKeyReused, "this command key was used for another edit", nil)
	case errors.Is(err, characterhero.ErrHeroProgressionContentInactive):
		return operator.Refuse(operator.CodePayloadInvalid, "the active content does not enable Hero progression", nil)
	default:
		return err
	}
}
