package operatorgrant

import (
	"context"
	"errors"

	"gxb.local/backend/v2/internal/application/commerceprivilege"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	CommandSetLevel = "player.set_level"
	CommandSetVIP   = "player.set_vip"

	CodeSetLevelRange  = "OPERATOR_SET_LEVEL_RANGE"
	CodeSetLevelExp    = "OPERATOR_SET_LEVEL_EXP"
	CodeSetVIPRange    = "OPERATOR_SET_VIP_RANGE"
	CodeSetVIPConflict = "OPERATOR_SET_VIP_CONFLICT"

	MinPlayerLevel  = 1
	MaxPlayerLevel  = 100
	MinVIPLevel     = 0
	MaxVIPLevel     = 15
	MaxCanonicalExp = 613614
)

// ProgressionSetOwner is I5's typed player.set_level port.
type ProgressionSetOwner interface {
	OperatorSetProgressionTx(context.Context, tx.Tx, appi5.AdminOperator, identity.PlayerID, int64, *int64, string, operation.Context) (appi5.OperatorProgressionResult, error)
}

// VIPSetOwner is Commerce's typed player.set_vip port.
type VIPSetOwner interface {
	OperatorSetVIPTx(context.Context, tx.Tx, appi5.AdminOperator, identity.PlayerID, identity.LogicalServerID, int64, string, operation.Context) (commerceprivilege.OperatorVIPResult, error)
}

// PlayerStatsCommands applies player.set_level and player.set_vip on the
// operator bus: one target player, the owner's transaction and receipt.
type PlayerStatsCommands struct {
	Directory   playerdirectory.OperatorReader
	Progression ProgressionSetOwner
	VIP         VIPSetOwner
}

type setLevelPayload struct {
	Target targetPayload `json:"target"`
	Level  int64         `json:"level"`
	Exp    *int64        `json:"exp,omitempty"`
}

type setVIPPayload struct {
	Target   targetPayload `json:"target"`
	VIPLevel int64         `json:"vip_level"`
}

func (commands PlayerStatsCommands) Handlers() map[string]operator.Handler {
	return map[string]operator.Handler{
		CommandSetLevel: commands.setLevelHandler,
		CommandSetVIP:   commands.setVIPHandler,
	}
}

// Module adds the M5 progression commands to the merged player module.
func (commands PlayerStatsCommands) Module() operator.Module {
	return operator.Module{
		ID:         "player",
		Title:      "Players",
		Role:       operator.RoleRoot,
		LogChannel: "player",
		Commands: []operator.CommandSpec{
			{Name: CommandSetLevel, Class: operator.ClassLive, Help: "Set one player's level and cumulative exp. Upward changes run the normal level-up effects (energy awards, function unlocks, directory level); a downward change moves level and exp only and keeps awards already granted. The player sees the change after relog.", Fields: []operator.Field{
				operator.NewField("target", operator.FieldObject, true, "one player: {player_ids:[id]}; this command has no bulk form"),
				operator.NewField("level", operator.FieldInt, true, "player level from the progression policy").Bounded(MinPlayerLevel, MaxPlayerLevel),
				operator.NewField("exp", operator.FieldInt, false, "cumulative exp inside that level's band; omitted uses the level's threshold").Bounded(0, MaxCanonicalExp),
			}, Handler: commands.setLevelHandler},
			{Name: CommandSetVIP, Class: operator.ClassLive, Help: "Set one player's VIP level by setting the qualifying charge to that level's catalog threshold. Downward is allowed only through this command; VIP award claims stay unchanged. The player sees the change after relog.", Fields: []operator.Field{
				operator.NewField("target", operator.FieldObject, true, "one player: {player_ids:[id]}; this command has no bulk form"),
				operator.NewField("vip_level", operator.FieldInt, true, "VIP level 0 to 15").Bounded(MinVIPLevel, MaxVIPLevel),
			}, Handler: commands.setVIPHandler},
		},
	}
}

func (commands PlayerStatsCommands) setLevelHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	var payload setLevelPayload
	if err := decodePayload(command.Payload, &payload); err != nil {
		return nil, operator.Refuse(operator.CodePayloadInvalid, err.Error(), nil)
	}
	playerID, refusal := singlePlayerTarget(payload.Target)
	if refusal != nil {
		return nil, refusal
	}
	if payload.Level < MinPlayerLevel || payload.Level > MaxPlayerLevel {
		return nil, operator.Refuse(CodeSetLevelRange, "level is outside the progression policy", map[string]any{"min": MinPlayerLevel, "max": MaxPlayerLevel})
	}
	if payload.Exp != nil && (*payload.Exp < 0 || *payload.Exp > MaxCanonicalExp) {
		return nil, operator.Refuse(CodeSetLevelExp, "exp is outside the progression policy", map[string]any{"min": 0, "max": MaxCanonicalExp})
	}
	player, err := commands.player(ctx, scope.Tx, playerID)
	if err != nil {
		return nil, err
	}
	if commands.Progression == nil {
		return nil, operator.ErrUnavailable
	}
	admin := appi5.AdminOperator{ID: command.Envelope.Principal, ReasonCode: command.Envelope.Reason}
	result, err := commands.Progression.OperatorSetProgressionTx(ctx, scope.Tx, admin, player.PlayerID, payload.Level, payload.Exp, command.Envelope.SemanticKey, scope.Operation)
	if err != nil {
		return nil, progressionRefusal(err)
	}
	return result, nil
}

func (commands PlayerStatsCommands) setVIPHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	var payload setVIPPayload
	if err := decodePayload(command.Payload, &payload); err != nil {
		return nil, operator.Refuse(operator.CodePayloadInvalid, err.Error(), nil)
	}
	playerID, refusal := singlePlayerTarget(payload.Target)
	if refusal != nil {
		return nil, refusal
	}
	if payload.VIPLevel < MinVIPLevel || payload.VIPLevel > MaxVIPLevel {
		return nil, operator.Refuse(CodeSetVIPRange, "vip_level must be between 0 and 15", map[string]any{"min": MinVIPLevel, "max": MaxVIPLevel})
	}
	player, err := commands.player(ctx, scope.Tx, playerID)
	if err != nil {
		return nil, err
	}
	if commands.VIP == nil {
		return nil, operator.ErrUnavailable
	}
	admin := appi5.AdminOperator{ID: command.Envelope.Principal, ReasonCode: command.Envelope.Reason}
	result, err := commands.VIP.OperatorSetVIPTx(ctx, scope.Tx, admin, player.PlayerID, player.LogicalServerID, payload.VIPLevel, command.Envelope.SemanticKey, scope.Operation)
	if err != nil {
		return nil, vipRefusal(err)
	}
	return result, nil
}

func singlePlayerTarget(target targetPayload) (int64, *operator.Refusal) {
	selector, err := target.selector()
	if err != nil {
		return 0, operator.Refuse(operator.CodePayloadInvalid, err.Error(), nil)
	}
	if selector != "players" || len(target.PlayerIDs) != 1 {
		return 0, operator.Refuse(operator.CodePayloadInvalid, "target must hold exactly one player_id; this command has no bulk form", nil)
	}
	playerID := target.PlayerIDs[0]
	if playerID <= 0 {
		return 0, operator.Refuse(operator.CodePayloadInvalid, "player_id must be a positive id", nil)
	}
	return playerID, nil
}

func (commands PlayerStatsCommands) player(ctx context.Context, q tx.Queryer, rawID int64) (playerdirectory.OperatorPlayer, error) {
	if commands.Directory == nil {
		return playerdirectory.OperatorPlayer{}, operator.ErrUnavailable
	}
	player, exists, err := commands.Directory.OperatorPlayerTx(ctx, q, identity.PlayerID(rawID))
	if err != nil {
		return playerdirectory.OperatorPlayer{}, err
	}
	if !exists {
		return playerdirectory.OperatorPlayer{}, operator.Refuse(operator.CodePlayerUnknown, "the player does not exist", map[string]int64{"player_id": rawID})
	}
	return player, nil
}

func progressionRefusal(err error) error {
	switch {
	case errors.Is(err, appi5.ErrOperatorProgressionLevel):
		return operator.Refuse(CodeSetLevelRange, "level is outside the progression policy", nil)
	case errors.Is(err, appi5.ErrOperatorProgressionExp):
		return operator.Refuse(CodeSetLevelExp, "exp is outside that level's band", nil)
	default:
		return err
	}
}

func vipRefusal(err error) error {
	switch {
	case errors.Is(err, commerceprivilege.ErrOperatorVIPLevel):
		return operator.Refuse(CodeSetVIPRange, "vip_level is outside the privilege catalog", nil)
	case errors.Is(err, commerceprivilege.ErrOperatorVIPConflict), errors.Is(err, privilege.ErrConflict):
		return operator.Refuse(CodeSetVIPConflict, "the stored privilege state conflicts with the catalog", nil)
	case errors.Is(err, privilege.ErrUnavailable):
		return operator.ErrUnavailable
	default:
		return err
	}
}
