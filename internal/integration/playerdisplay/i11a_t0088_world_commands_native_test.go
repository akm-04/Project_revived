//go:build postgres

package playerdisplay_test

import (
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/adventurestore"
	"gxb.local/backend/v2/internal/adapters/postgres/guildstore"
	"gxb.local/backend/v2/internal/adapters/postgres/worldbossstore"
	"gxb.local/backend/v2/internal/application/guildcore"
	appworldboss "gxb.local/backend/v2/internal/application/worldboss"
	d "gxb.local/backend/v2/internal/domain/adventure"
	dw "gxb.local/backend/v2/internal/domain/worldboss"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// TestOperatorWorldCommandsStores drives the owner writes behind guild.list,
// guild.set_points, adventure.trigger and worldboss.set_cycle (CPO-27/28/29).
func TestOperatorWorldCommandsStores(t *testing.T) {
	p := pool(t)
	at := time.Now().UTC()
	leader, _ := playerRoot(t, p, 1)
	member, _ := playerRoot(t, p, 1)
	var guildID int64
	var guildName string
	if err := p.Raw().QueryRow(ctx, `INSERT INTO guilds(guild_id,logical_server_id,name,icon,icon_frame,des,apply_type,min_allow_level,vitality,policy_revision,state_version,created_at,updated_at)
		SELECT 1*1000000+COALESCE(MAX(guild_id%1000000),0)+1,1,'A'||(COALESCE(MAX(guild_id%1000000),0)+1),1,0,'',0,32,100,'i11a-t0088',1,$1,$1 FROM guilds WHERE logical_server_id=1 RETURNING guild_id,name`, at).Scan(&guildID, &guildName); err != nil {
		t.Fatal(err)
	}
	exec(t, p, `INSERT INTO guild_memberships(player_id,guild_id,role,joined_at,membership_version,state_version,updated_at)
		VALUES($1,$3,1,$4,1,1,$4),($2,$3,0,$4,1,1,$4)`, int64(leader.PlayerID), int64(member.PlayerID), guildID, at)
	day := at.Unix() / 86400
	exec(t, p, `INSERT INTO player_guild_activity_days(player_id,game_day,amount,folded_amount)VALUES($1,$2,300,0)`, int64(member.PlayerID), day)

	rows, total, err := guildstore.Store{Queryer: p}.OperatorGuildPageTx(ctx, p, 1, guildName, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(rows) != 1 || rows[0].Members != 2 || rows[0].Leader != int64(leader.PlayerID) || rows[0].ActivityPoints != 400 || rows[0].Level != 32 {
		t.Fatalf("guild page rows=%+v total=%d", rows, total)
	}

	service := guildcore.Service{Store: guildstore.Store{Queryer: p}, Policy: guildcore.PolicyBinding{Revision: "i11a-t0088"}}
	transaction, err := p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	result, err := service.SetActivityPointsTx(ctx, transaction, guildID, 700, nil, at, uuid())
	if err != nil {
		t.Fatal(err)
	}
	if result.Points != 700 || result.PreviousPoints != 400 {
		t.Fatalf("points result %+v", result)
	}
	if err = transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var vitality, version int64
	if err = p.Raw().QueryRow(ctx, `SELECT vitality,state_version FROM guilds WHERE guild_id=$1`, guildID).Scan(&vitality, &version); err != nil {
		t.Fatal(err)
	}
	if vitality != 400 || version != 2 {
		t.Fatalf("stored vitality=%d version=%d", vitality, version)
	}
	var audits int64
	if err = p.Raw().QueryRow(ctx, `SELECT count(*) FROM guild_audit_log WHERE guild_id=$1 AND event_kind='OPERATOR_SET_POINTS'`, guildID).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("guild audit %d %v", audits, err)
	}

	worldBoss := appworldboss.Mode{Store: worldbossstore.Store{}}
	transaction, err = p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	changes, err := worldBoss.SetCycleTx(ctx, transaction, []int64{1}, dw.FixedCycleMode, []int64{10013, 10014}, at)
	if err != nil || len(changes) != 1 || changes[0].CurrentBoss != 10013 {
		t.Fatalf("set cycle %+v %v", changes, err)
	}
	if err = transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	occurrence, found, err := worldbossstore.Store{}.ReadOccurrenceTx(ctx, p, 1)
	if err != nil || !found || occurrence.CycleMode != dw.FixedCycleMode || occurrence.CurrentBoss != 10013 || len(occurrence.CycleBossIDs) != 2 || occurrence.CycleBossIDs[1] != 10014 {
		t.Fatalf("occurrence %+v found=%v err=%v", occurrence, found, err)
	}
	transaction, err = p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	if _, err = worldBoss.SetCycleTx(ctx, transaction, []int64{1}, dw.CycleDefault, nil, at); err != nil {
		t.Fatal(err)
	}
	if err = transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	occurrence, _, err = worldbossstore.Store{}.ReadOccurrenceTx(ctx, p, 1)
	if err != nil || occurrence.CycleMode != "" || occurrence.CurrentBoss != dw.FirstBossID {
		t.Fatalf("default reset %+v %v", occurrence, err)
	}
	transaction, err = p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	if _, err = worldBoss.SetCycleTx(ctx, transaction, []int64{1}, dw.CycleCurrentBoss, []int64{10012}, at); err != nil {
		t.Fatal(err)
	}
	if err = transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	occurrence, _, err = worldbossstore.Store{}.ReadOccurrenceTx(ctx, p, 1)
	if err != nil || occurrence.CycleMode != "" || len(occurrence.CycleBossIDs) != 0 || occurrence.CurrentBoss != 10012 {
		t.Fatalf("current boss %+v %v", occurrence, err)
	}

	event, ok := d.Profile(d.EventShop)
	if !ok {
		t.Fatal("missing shop event")
	}
	occurrenceRow, err := d.NewOccurrence("i11a-t0088", leader.PlayerID, event, at, 0)
	if err != nil {
		t.Fatal(err)
	}
	transaction, err = p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	inserted, err := adventurestore.Store{}.InsertOccurrenceTx(ctx, transaction, occurrenceRow)
	if err != nil || !inserted {
		t.Fatalf("adventure insert %v %v", inserted, err)
	}
	if err = transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	active, err := adventurestore.Store{}.ActiveTypesTx(ctx, p, leader.PlayerID, at.Add(time.Minute))
	if err != nil || len(active) != 1 {
		t.Fatalf("active types %v %v", active, err)
	}
	if _, busy := active[d.EventShop]; !busy {
		t.Fatalf("shop not active: %v", active)
	}
}
