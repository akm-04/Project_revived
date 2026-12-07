package commerceprivilege

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strconv"

	"gxb.local/backend/v2/internal/application/directorysync"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	operatorVIPPolicy    = "M5_OPERATOR_SET_VIP_V1"
	operatorVIPOperation = "set-vip"
	operatorVIPClass     = "M5_OPERATOR_SET_VIP"
	operatorVIPSchema    = "gxb.operator.player-vip.v1"
)

var (
	// ErrOperatorVIPLevel refuses a VIP level outside the catalog.
	ErrOperatorVIPLevel = errors.New("vip level outside the privilege catalog")
	// ErrOperatorVIPConflict refuses an inconsistent stored privilege root.
	ErrOperatorVIPConflict = errors.New("stored privilege root conflicts with the catalog")
)

// OperatorVIPResult is the player.set_vip reply.
type OperatorVIPResult struct {
	PlayerID     int64 `json:"player_id"`
	BeforeLevel  int64 `json:"before_level"`
	BeforeCharge int64 `json:"before_charge"`
	VIPLevel     int64 `json:"vip_level"`
	Charge       int64 `json:"charge"`
}

// OperatorVIPEditor is Commerce's typed port for the M5 VIP edit. It sets the
// qualifying charge to the catalog threshold of the requested level; the
// manual import keeps refusing a lower charge.
type OperatorVIPEditor struct {
	Store       Store
	Content     ManualContent
	Effects     i5.PrivilegeTransitionPort
	Directory   directorysync.VIPProjectionPort
	Receipts    receipt.Store
	ReceiptRead receipt.Reader
}

type operatorVIPRequest struct {
	PlayerID int64
	ServerID int64
	VIPLevel int64
}

// OperatorSetVIPTx sets one player's qualifying charge and VIP level in the
// caller's transaction, then settles the skill-point cap change and the I4
// directory VIP projection. VIP award claim state is left unchanged.
func (editor OperatorVIPEditor) OperatorSetVIPTx(ctx context.Context, t tx.Tx, admin i5.AdminOperator, playerID identity.PlayerID, serverID identity.LogicalServerID, level int64, commandKey string, op operation.Context) (OperatorVIPResult, error) {
	if err := admin.Validate(); err != nil {
		return OperatorVIPResult{}, err
	}
	if t == nil || !playerID.Valid() || !serverID.Valid() || commandKey == "" || op.StartedAt.IsZero() {
		return OperatorVIPResult{}, errors.New("commerceprivilege: invalid operator vip command")
	}
	if level < 0 || level > 15 {
		return OperatorVIPResult{}, ErrOperatorVIPLevel
	}
	if editor.Store == nil || editor.Content == nil || editor.Effects == nil || editor.Directory == nil || editor.Receipts == nil || editor.ReceiptRead == nil {
		return OperatorVIPResult{}, d.ErrUnavailable
	}
	request := operatorVIPRequest{PlayerID: int64(playerID), ServerID: int64(serverID), VIPLevel: level}
	fingerprint, err := receipt.FingerprintRequest(request)
	if err != nil {
		return OperatorVIPResult{}, err
	}
	identityKey := operatorVIPIdentity(admin, playerID, commandKey)
	if prior, found, err := editor.Receipts.FindTx(ctx, t, identityKey); err != nil {
		return OperatorVIPResult{}, err
	} else if found {
		return decodeOperatorVIPReceipt(prior, fingerprint)
	}
	revision, err := editor.Content.ActiveRevision(ctx, t)
	if err != nil {
		return OperatorVIPResult{}, err
	}
	catalog, _, _, err := tunedPrivilegeCatalog(ctx, editor.Store, editor.Content, t, revision)
	if err != nil {
		return OperatorVIPResult{}, err
	}
	if err := catalog.Validate(); err != nil {
		return OperatorVIPResult{}, err
	}
	target := catalog.Rows[level]
	now := op.StartedAt.UTC()
	old, exists, err := editor.Store.ReadPrivilegeTx(ctx, t, playerID, true)
	if err != nil {
		return OperatorVIPResult{}, err
	}
	oldVersion, oldCap := int64(0), int64(10)
	next := d.State{
		PlayerID:        playerID,
		LogicalServerID: serverID,
		Charge:          target.Charge,
		VIPLevel:        target.Level,
		MonthlyState:    d.MonthlyAbsent,
		ContentRevision: revision,
		PolicyVersion:   d.ManualPolicy,
		OriginClass:     d.ManualClass,
		Issuer:          admin.ID,
		Reason:          admin.ReasonCode,
		StateVersion:    1,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	changed := true
	if exists {
		if old.Validate() != nil || old.PlayerID != playerID || old.LogicalServerID != serverID || old.StateVersion == math.MaxInt64 {
			return OperatorVIPResult{}, ErrOperatorVIPConflict
		}
		oldCatalog, _, _, err := tunedPrivilegeCatalog(ctx, editor.Store, editor.Content, t, old.ContentRevision)
		if err != nil {
			return OperatorVIPResult{}, err
		}
		if old.ValidateCatalog(oldCatalog) != nil {
			return OperatorVIPResult{}, ErrOperatorVIPConflict
		}
		oldCap, err = oldCatalog.SkillCap(old.VIPLevel)
		if err != nil {
			return OperatorVIPResult{}, err
		}
		oldVersion = old.StateVersion
		next.CreatedAt = old.CreatedAt
		next.UpdatedAt = gen.EffectiveObservation(now, old.UpdatedAt, old.CreatedAt)
		next.StateVersion = old.StateVersion + 1
		if old.Charge == target.Charge {
			changed = false
			next = old
		}
	}
	newCap, err := catalog.SkillCap(target.Level)
	if err != nil {
		return OperatorVIPResult{}, err
	}
	effect, err := editor.Effects.PreparePrivilegeTransitionTx(ctx, t, playerID, oldCap, newCap, target.Level, now)
	if err != nil {
		return OperatorVIPResult{}, err
	}
	directory, err := editor.Directory.PrepareVIPProjectionTx(ctx, t, playerID, target.Level, now)
	if err != nil {
		return OperatorVIPResult{}, err
	}
	if changed {
		if err := editor.Store.SavePrivilegeTx(ctx, t, oldVersion, next); err != nil {
			return OperatorVIPResult{}, err
		}
	}
	if err := effect.Apply(ctx, t); err != nil {
		return OperatorVIPResult{}, err
	}
	if err := directory.Apply(ctx, t); err != nil {
		return OperatorVIPResult{}, err
	}
	result := OperatorVIPResult{PlayerID: int64(playerID), BeforeLevel: old.VIPLevel, BeforeCharge: old.Charge, VIPLevel: next.VIPLevel, Charge: next.Charge}
	raw, err := json.Marshal(result)
	if err != nil {
		return OperatorVIPResult{}, err
	}
	record, err := receipt.New(op, identityKey, operatorVIPClass, operatorVIPSchema, raw, fingerprint)
	if err != nil {
		return OperatorVIPResult{}, err
	}
	record.PolicyVersion = operatorVIPPolicy
	put, err := editor.Receipts.PutTx(ctx, t, record)
	if err != nil {
		return OperatorVIPResult{}, err
	}
	if !put.Inserted {
		return decodeOperatorVIPReceipt(put.Receipt, fingerprint)
	}
	return result, nil
}

func operatorVIPIdentity(admin i5.AdminOperator, playerID identity.PlayerID, commandKey string) receipt.Identity {
	return receipt.Identity{
		OwnerKind:   "player",
		OwnerKey:    strconv.FormatInt(int64(playerID), 10),
		Domain:      "commerce-privilege",
		Operation:   operatorVIPOperation,
		SemanticKey: admin.ID + ":" + commandKey,
	}
}

func decodeOperatorVIPReceipt(record receipt.Receipt, fingerprint [32]byte) (OperatorVIPResult, error) {
	if record.RequestFingerprint != fingerprint || record.ResultSchema != operatorVIPSchema {
		return OperatorVIPResult{}, ErrOperatorVIPConflict
	}
	var out OperatorVIPResult
	if err := json.Unmarshal(record.ResultPayload, &out); err != nil {
		return OperatorVIPResult{}, err
	}
	return out, nil
}
