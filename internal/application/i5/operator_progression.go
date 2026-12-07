package i5

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"time"

	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/player"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// OperatorSetProgressionPolicy is the M5 operator progression edit policy.
// The owner default this command reopens is recorded in
// docs/M5_PLAYER_STAT_EDIT_AMENDMENT_V1.md.
const (
	OperatorSetProgressionPolicy    = "M5_OPERATOR_SET_PROGRESSION_V1"
	operatorSetProgressionOperation = "set-progression"
	operatorSetProgressionClass     = "M5_OPERATOR_SET_PROGRESSION"
	operatorSetProgressionSchema    = "gxb.operator.player-progression.v1"
)

var (
	// ErrOperatorProgressionLevel refuses a level outside the content policy.
	ErrOperatorProgressionLevel = errors.New("progression level outside the policy")
	// ErrOperatorProgressionExp refuses an exp outside the level's band.
	ErrOperatorProgressionExp = errors.New("progression exp outside the level band")
)

// OperatorProgressionResult is the player.set_level reply.
type OperatorProgressionResult struct {
	PlayerID     int64   `json:"player_id"`
	BeforeLevel  int64   `json:"before_level"`
	BeforeExp    int64   `json:"before_exp"`
	Level        int64   `json:"level"`
	Exp          int64   `json:"exp"`
	Direction    string  `json:"direction"`
	EnergyAward  int64   `json:"energy_award"`
	NewFunctions []int64 `json:"new_function_ids,omitempty"`
}

type operatorProgressionRequest struct {
	PlayerID int64
	Level    int64
	Exp      *int64
}

// OperatorSetProgressionTx sets one player's level and cumulative exp in the
// caller's transaction. Upward changes settle through the canonical PlayerExp
// grant path (energy awards, function unlocks, directory level projection).
// A downward change writes only the progression row and the I4 directory
// projection; awards already granted stay.
func (s Service) OperatorSetProgressionTx(ctx context.Context, t tx.Tx, admin AdminOperator, playerID identity.PlayerID, level int64, exp *int64, commandKey string, op operation.Context) (OperatorProgressionResult, error) {
	if err := admin.Validate(); err != nil {
		return OperatorProgressionResult{}, err
	}
	if t == nil || !playerID.Valid() || commandKey == "" || op.StartedAt.IsZero() {
		return OperatorProgressionResult{}, errors.New("i5: invalid operator progression command")
	}
	if level < 1 {
		return OperatorProgressionResult{}, ErrOperatorProgressionLevel
	}
	if s.Store == nil || s.Content == nil || s.Receipts == nil || s.ReceiptRead == nil {
		return OperatorProgressionResult{}, errors.New("i5: operator progression unavailable")
	}
	request := operatorProgressionRequest{PlayerID: int64(playerID), Level: level, Exp: exp}
	fingerprint, err := receipt.FingerprintRequest(request)
	if err != nil {
		return OperatorProgressionResult{}, err
	}
	identityKey := operatorProgressionIdentity(admin, playerID, commandKey)
	if prior, found, err := s.Receipts.FindTx(ctx, t, identityKey); err != nil {
		return OperatorProgressionResult{}, err
	} else if found {
		return decodeOperatorProgressionReceipt(prior, fingerprint)
	}
	bound, err := s.bindActiveContentTx(ctx, t, op)
	if err != nil {
		return OperatorProgressionResult{}, err
	}
	revision, err := requireContentRevision(bound)
	if err != nil {
		return OperatorProgressionResult{}, err
	}
	progressionPolicy, err := s.Content.ResolveProgressionPolicyTx(ctx, t, revision)
	if err != nil {
		return OperatorProgressionResult{}, err
	}
	targetExp, err := operatorProgressionTarget(progressionPolicy, level, exp)
	if err != nil {
		return OperatorProgressionResult{}, err
	}
	// Canonical owner order: economy owner 700 before progression 710.
	if err := s.Store.LockEconomyOwnerTx(ctx, t, playerID); err != nil {
		return OperatorProgressionResult{}, err
	}
	before, err := s.Store.LockProgressionTx(ctx, t, playerID)
	if err != nil {
		return OperatorProgressionResult{}, err
	}
	if err := progressionPolicy.ValidateState(before); err != nil {
		return OperatorProgressionResult{}, err
	}
	result := OperatorProgressionResult{
		PlayerID:    int64(playerID),
		BeforeLevel: before.Level,
		BeforeExp:   before.Exp,
		Level:       level,
		Exp:         targetExp,
	}
	switch {
	case targetExp > before.Exp:
		result.Direction = "UP"
		granted, err := s.AdminGrantTx(ctx, t, admin, playerID, commandKey, OperatorSetProgressionPolicy, []grant.Line{{Kind: grant.PlayerExp, Amount: targetExp - before.Exp}}, bound)
		if err != nil {
			return OperatorProgressionResult{}, err
		}
		transition, found := lastProgressionEffect(granted.Effects)
		if !found || transition.AfterLevel != level || transition.AfterExp != targetExp {
			return OperatorProgressionResult{}, errors.New("operator progression settlement drift")
		}
		result.EnergyAward = transition.EnergyAward
		result.NewFunctions = append([]int64(nil), granted.Effects.NewFunctionIDs...)
	case targetExp == before.Exp && level == before.Level:
		result.Direction = "SAME"
	default:
		result.Direction = "DOWN"
		if err := saveOperatorDowngradeTx(ctx, t, s.Store, s.Directory, playerID, before, level, targetExp, bound); err != nil {
			return OperatorProgressionResult{}, err
		}
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return OperatorProgressionResult{}, err
	}
	record, err := receipt.New(bound, identityKey, operatorSetProgressionClass, operatorSetProgressionSchema, raw, fingerprint)
	if err != nil {
		return OperatorProgressionResult{}, err
	}
	record.PolicyVersion = OperatorSetProgressionPolicy
	put, err := s.Receipts.PutTx(ctx, t, record)
	if err != nil {
		return OperatorProgressionResult{}, err
	}
	if !put.Inserted {
		return decodeOperatorProgressionReceipt(put.Receipt, fingerprint)
	}
	return result, nil
}

func operatorProgressionIdentity(admin AdminOperator, playerID identity.PlayerID, commandKey string) receipt.Identity {
	return receipt.Identity{
		OwnerKind:   "player",
		OwnerKey:    strconv.FormatInt(int64(playerID), 10),
		Domain:      "operator",
		Operation:   operatorSetProgressionOperation,
		SemanticKey: admin.ID + ":" + commandKey,
	}
}

func decodeOperatorProgressionReceipt(record receipt.Receipt, fingerprint [32]byte) (OperatorProgressionResult, error) {
	if record.RequestFingerprint != fingerprint || record.ResultSchema != operatorSetProgressionSchema {
		return OperatorProgressionResult{}, errors.New("operator progression receipt conflict")
	}
	var out OperatorProgressionResult
	if err := json.Unmarshal(record.ResultPayload, &out); err != nil {
		return OperatorProgressionResult{}, err
	}
	return out, nil
}

func lastProgressionEffect(effects *GrantEffects) (GrantProgressionEffect, bool) {
	if effects == nil || len(effects.Progression) == 0 {
		return GrantProgressionEffect{}, false
	}
	return effects.Progression[len(effects.Progression)-1], true
}

func saveOperatorDowngradeTx(ctx context.Context, t tx.Tx, store Store, directory DirectoryLevelProjectionPort, playerID identity.PlayerID, before player.Progression, level, exp int64, op operation.Context) error {
	if before.StateVersion == math.MaxInt64 {
		return errors.New("progression version overflow")
	}
	after := before
	after.Level = level
	after.Exp = exp
	after.StateVersion = before.StateVersion + 1
	after.UpdatedAt = op.StartedAt.UTC()
	if err := after.Validate(); err != nil {
		return err
	}
	if err := store.SaveProgressionTx(ctx, t, after, before.StateVersion); err != nil {
		return err
	}
	if level == before.Level {
		return nil
	}
	if directory == nil {
		return errors.New("i5: directory level projection unavailable")
	}
	projection, err := directory.LockTx(ctx, t, playerID)
	if err != nil {
		return err
	}
	if projection.Level != before.Level {
		return errors.New("directory level projection drift")
	}
	return directory.SetLevelTx(ctx, t, playerID, projection.StateVersion, level, op)
}

// operatorProgressionTarget resolves the stored cumulative exp for a level:
// the level's threshold when exp is omitted, otherwise the requested value.
func operatorProgressionTarget(policy player.ProgressionPolicy, level int64, exp *int64) (int64, error) {
	if err := policy.Validate(); err != nil {
		return 0, err
	}
	if level < 1 || level > policy.MaxLevel() {
		return 0, ErrOperatorProgressionLevel
	}
	target := int64(0)
	if level > 1 {
		target = policy.Rows[level-2].TotalExp
	}
	if exp != nil {
		target = *exp
	}
	candidate := player.Progression{PlayerID: identity.PlayerID(1), Level: level, Exp: target, StateVersion: 1, UpdatedAt: time.Unix(1, 0).UTC()}
	if err := policy.ValidateState(candidate); err != nil {
		return 0, ErrOperatorProgressionExp
	}
	return target, nil
}
