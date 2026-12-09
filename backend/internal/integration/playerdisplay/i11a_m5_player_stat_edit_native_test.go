//go:build postgres

package playerdisplay_test

import (
	"strconv"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/commerceprivilegestore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/application/commerceprivilege"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func m5Admin() i5.AdminOperator {
	return i5.AdminOperator{ID: "m5-native", ReasonCode: "M5 native player stat edit"}
}

func TestI11AM5PlayerProgressionEditNative(t *testing.T) {
	database := pool(t)
	installed(t, database)
	player := bornActor(t, database)
	exec(t, database, `UPDATE player_progression SET level=1,exp=0,state_version=state_version+1,updated_at=clock_timestamp() WHERE player_id=$1`, int64(player.PlayerID))
	service := m12aI5Service(database)
	admin := m5Admin()
	var energyBefore int64
	if err := database.Raw().QueryRow(ctx, `SELECT stored_amount FROM player_temporal_resources WHERE player_id=$1 AND resource_key='energy'`, int64(player.PlayerID)).Scan(&energyBefore); err != nil {
		t.Fatalf("energy before: %v", err)
	}

	upgrade, err := database.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.OperatorSetProgressionTx(ctx, upgrade, admin, player.PlayerID, 2, nil, "set-level-up", op())
	if err != nil {
		t.Fatalf("upward set: %v", err)
	}
	if err = upgrade.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if result.Direction != "UP" || result.Level != 2 || result.Exp != 6 || result.EnergyAward != 6 || result.BeforeLevel != 1 || result.BeforeExp != 0 {
		t.Fatalf("upward result = %+v", result)
	}
	stored, err := (i5store.Store{}).ReadProgressionTx(ctx, database, player.PlayerID)
	if err != nil || stored.Level != 2 || stored.Exp != 6 {
		t.Fatalf("stored progression = %+v, %v", stored, err)
	}
	wallet, err := (i5.OperatorWalletService{Store: i5store.Store{}, Privileges: i5.BaselinePrivilegeProvider{}}).OperatorWalletTx(ctx, database, player.PlayerID, time.Now().UTC())
	if err != nil || wallet.Exp != 6 {
		t.Fatalf("operator summary exp = %d, %v; want 6", wallet.Exp, err)
	}
	var directoryLevel int64
	if err = database.Raw().QueryRow(ctx, `SELECT lev FROM player_directory_profiles WHERE player_id=$1`, int64(player.PlayerID)).Scan(&directoryLevel); err != nil || directoryLevel != 2 {
		t.Fatalf("directory level = %d, %v", directoryLevel, err)
	}
	var energyAfter int64
	if err = database.Raw().QueryRow(ctx, `SELECT stored_amount FROM player_temporal_resources WHERE player_id=$1 AND resource_key='energy'`, int64(player.PlayerID)).Scan(&energyAfter); err != nil || energyAfter < energyBefore+6 {
		t.Fatalf("energy = %d -> %d, %v; want at least +6", energyBefore, energyAfter, err)
	}
	replayTx, err := database.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	replay, err := service.OperatorSetProgressionTx(ctx, replayTx, admin, player.PlayerID, 2, nil, "set-level-up", op())
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if err = replayTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	afterReplay, err := (i5store.Store{}).ReadProgressionTx(ctx, database, player.PlayerID)
	if err != nil || replay.Level != result.Level || afterReplay.StateVersion != stored.StateVersion {
		t.Fatalf("replay changed the progression: %+v -> %+v, %v", replay, afterReplay, err)
	}

	downgrade, err := database.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	down, err := service.OperatorSetProgressionTx(ctx, downgrade, admin, player.PlayerID, 1, nil, "set-level-down", op())
	if err != nil {
		t.Fatalf("downward set: %v", err)
	}
	if err = downgrade.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if down.Direction != "DOWN" || down.Level != 1 || down.Exp != 0 {
		t.Fatalf("downward result = %+v", down)
	}
	var receipts int64
	if err = database.Raw().QueryRow(ctx, `SELECT count(*) FROM gxb_operation_receipts WHERE owner_kind='player' AND owner_key=$1 AND operation_class='M5_OPERATOR_SET_PROGRESSION'`, strconv.FormatInt(int64(player.PlayerID), 10)).Scan(&receipts); err != nil || receipts != 2 {
		t.Fatalf("progression receipts = %d, %v; want 2", receipts, err)
	}
	stored, err = (i5store.Store{}).ReadProgressionTx(ctx, database, player.PlayerID)
	if err != nil || stored.Level != 1 || stored.Exp != 0 {
		t.Fatalf("stored downgrade = %+v, %v", stored, err)
	}
	if err = database.Raw().QueryRow(ctx, `SELECT lev FROM player_directory_profiles WHERE player_id=$1`, int64(player.PlayerID)).Scan(&directoryLevel); err != nil || directoryLevel != 1 {
		t.Fatalf("directory level after downgrade = %d, %v", directoryLevel, err)
	}
	wallet, err = (i5.OperatorWalletService{Store: i5store.Store{}, Privileges: i5.BaselinePrivilegeProvider{}}).OperatorWalletTx(ctx, database, player.PlayerID, time.Now().UTC())
	if err != nil || wallet.Exp != 0 {
		t.Fatalf("operator summary exp after downgrade = %d, %v; want 0", wallet.Exp, err)
	}
}

func TestI11AM5PlayerVIPEditNative(t *testing.T) {
	database := pool(t)
	installed(t, database)
	player := bornActor(t, database)
	admin := m5Admin()
	editor := commerceprivilege.OperatorVIPEditor{
		Store:       commerceprivilegestore.Store{},
		Content:     contentstore.Store{Queryer: database},
		Effects:     i5.PrivilegeTransitionOwner{Store: i5store.Store{}, Content: contentstore.Store{Queryer: database}},
		Directory:   i4store.DirectoryLevelProjection{},
		Receipts:    kernelstore.Store{},
		ReceiptRead: kernelstore.Reader{Queryer: database},
	}

	var skillAmount, skillVersion int64
	var skillAnchor *time.Time
	if err := database.Raw().QueryRow(ctx, `SELECT stored_amount,state_version,regen_anchor_at FROM player_temporal_resources WHERE player_id=$1 AND resource_key='skill_point'`, int64(player.PlayerID)).Scan(&skillAmount, &skillVersion, &skillAnchor); err != nil || skillAmount != 10 || skillAnchor != nil {
		t.Fatalf("skill point start = %d, version %d, anchor %v, %v; want 10 at cap with no regen", skillAmount, skillVersion, skillAnchor, err)
	}

	upgrade, err := database.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	result, err := editor.OperatorSetVIPTx(ctx, upgrade, admin, player.PlayerID, player.LogicalServerID, 5, "set-vip-up", op())
	if err != nil {
		t.Fatalf("vip set: %v", err)
	}
	if err = upgrade.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if result.VIPLevel != 5 || result.Charge != 3000 || result.BeforeLevel != 0 || result.BeforeCharge != 0 {
		t.Fatalf("vip result = %+v", result)
	}
	var charge, level, directoryVIP, version int64
	if err = database.Raw().QueryRow(ctx, `SELECT qualifying_charge,vip_level,state_version FROM commerce_privilege_roots WHERE player_id=$1`, int64(player.PlayerID)).Scan(&charge, &level, &version); err != nil || charge != 3000 || level != 5 {
		t.Fatalf("stored privilege = %d/%d, %v", charge, level, err)
	}
	if err = database.Raw().QueryRow(ctx, `SELECT vip FROM player_directory_profiles WHERE player_id=$1`, int64(player.PlayerID)).Scan(&directoryVIP); err != nil || directoryVIP != 5 {
		t.Fatalf("directory vip = %d, %v", directoryVIP, err)
	}
	if err = database.Raw().QueryRow(ctx, `SELECT stored_amount,state_version,regen_anchor_at FROM player_temporal_resources WHERE player_id=$1 AND resource_key='skill_point'`, int64(player.PlayerID)).Scan(&skillAmount, &skillVersion, &skillAnchor); err != nil || skillAmount != 10 || skillVersion != 2 || skillAnchor == nil {
		t.Fatalf("skill point cap raise = %d, version %d, anchor %v, %v; want 10, version 2, anchored", skillAmount, skillVersion, skillAnchor, err)
	}
	var receipts int64
	if err = database.Raw().QueryRow(ctx, `SELECT count(*) FROM gxb_operation_receipts WHERE owner_kind='player' AND owner_key=$1 AND operation_class='M5_OPERATOR_SET_VIP'`, strconv.FormatInt(int64(player.PlayerID), 10)).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatalf("vip receipts = %d, %v; want 1", receipts, err)
	}

	replayTx, err := database.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	replay, err := editor.OperatorSetVIPTx(ctx, replayTx, admin, player.PlayerID, player.LogicalServerID, 5, "set-vip-up", op())
	if err != nil {
		t.Fatalf("vip replay: %v", err)
	}
	if err = replayTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var replayVersion int64
	if err = database.Raw().QueryRow(ctx, `SELECT state_version FROM commerce_privilege_roots WHERE player_id=$1`, int64(player.PlayerID)).Scan(&replayVersion); err != nil || replay.VIPLevel != result.VIPLevel || replayVersion != version {
		t.Fatalf("vip replay changed the row: %+v, version %d -> %d, %v", replay, version, replayVersion, err)
	}

	downgrade, err := database.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	down, err := editor.OperatorSetVIPTx(ctx, downgrade, admin, player.PlayerID, player.LogicalServerID, 2, "set-vip-down", op())
	if err != nil {
		t.Fatalf("vip downgrade: %v", err)
	}
	if err = downgrade.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if down.VIPLevel != 2 || down.Charge != 300 {
		t.Fatalf("vip downgrade = %+v", down)
	}
	if err = database.Raw().QueryRow(ctx, `SELECT qualifying_charge,vip_level FROM commerce_privilege_roots WHERE player_id=$1`, int64(player.PlayerID)).Scan(&charge, &level); err != nil || charge != 300 || level != 2 {
		t.Fatalf("stored downgrade = %d/%d, %v", charge, level, err)
	}
	if err = database.Raw().QueryRow(ctx, `SELECT stored_amount,state_version,regen_anchor_at FROM player_temporal_resources WHERE player_id=$1 AND resource_key='skill_point'`, int64(player.PlayerID)).Scan(&skillAmount, &skillVersion, &skillAnchor); err != nil || skillAmount != 10 || skillVersion != 3 || skillAnchor != nil {
		t.Fatalf("skill point cap drop = %d, version %d, anchor %v, %v; want 10, version 3, paused", skillAmount, skillVersion, skillAnchor, err)
	}
	if _, err = privilegeService(database, database).ImportManual(ctx, authority(), importQ(player, "manual-lower-than-operator", 100), op()); err == nil {
		t.Fatal("the manual import accepted a lower charge than the operator-set state")
	}
}
