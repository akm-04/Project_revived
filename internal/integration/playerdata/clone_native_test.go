//go:build postgres

package playerdata_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/conquerstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/identitystore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/playerdatastore"
	"gxb.local/backend/v2/internal/application/identitylifecycle"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/playerdata"
	"gxb.local/backend/v2/internal/domain/player"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type cloneSeed struct {
	sourcePlayer int64
	friendPlayer int64
	account      string
	login        string
	password     string
}

func seedCloneSource(t *testing.T, pool *pg.Pool, serverID int32) cloneSeed {
	t.Helper()
	ctx := context.Background()
	sourceAccount, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	friendAccount, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	transaction, err := pool.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	var revision string
	if err := transaction.QueryRow(ctx, `SELECT revision_id FROM gxb_content_revisions ORDER BY revision_id LIMIT 1`).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	sourcePlayer := allocateCloneServerPlayer(t, ctx, transaction, serverID)
	friendPlayer := allocateCloneServerPlayer(t, ctx, transaction, serverID)
	for _, account := range []string{sourceAccount.String(), friendAccount.String()} {
		if _, err := transaction.Exec(ctx, `INSERT INTO accounts(account_id,account_uid,status,created_at) VALUES($1::uuid,$1::text,'ACTIVE',clock_timestamp())`, account); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version) VALUES($1,$2,$3,clock_timestamp(),'clone-native')`, sourcePlayer, sourceAccount.String(), serverID); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version) VALUES($1,$2,$3,clock_timestamp(),'clone-native')`, friendPlayer, friendAccount.String(), serverID); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO player_profiles(player_id,display_name,avatar_id,created_at,updated_at) VALUES($1,'Source Name',110001001,clock_timestamp(),clock_timestamp())`, sourcePlayer); err != nil {
		t.Fatal(err)
	}
	for _, playerID := range []int64{sourcePlayer, friendPlayer} {
		if _, err := transaction.Exec(ctx, `INSERT INTO player_social_roots(player_id,created_at,updated_at) VALUES($1,clock_timestamp(),clock_timestamp())`, playerID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO player_progression(player_id,level,exp,updated_at) VALUES($1,42,1234,clock_timestamp())`, sourcePlayer); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO player_hero_roots(player_id,state_version,created_at,updated_at) VALUES($1,1,clock_timestamp(),clock_timestamp())`, sourcePlayer); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO player_heroes(player_id,partner_id,table_id,origin_table_id,star,level,exp,color,creation_content_revision,state_version,created_at,updated_at,raw_skill_1,raw_skill_2,raw_skill_3,raw_skill_4,raw_skill_5,raw_skill_6,raw_skill_id_1,raw_skill_id_2,raw_skill_id_3,raw_skill_id_4,raw_skill_id_5,raw_skill_id_6,skill_seed_policy_id)
VALUES($1,7,10017,10017,5,42,0,1,$2,1,clock_timestamp(),clock_timestamp(),0,0,0,0,0,0,0,0,0,0,0,0,'clone-native')`, sourcePlayer, revision); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO player_item_stacks(player_id,item_id,quantity,acquired_at,updated_at) VALUES($1,40001053,5,clock_timestamp(),clock_timestamp())`, sourcePlayer); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO player_currency_balances(player_id,resource_key,amount,updated_at) VALUES($1,'GOLD',9001,clock_timestamp())`, sourcePlayer); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO commerce_privilege_roots(player_id,logical_server_id,qualifying_charge,vip_level,monthly_state,content_revision,policy_version,origin_class,issuer,reason,state_version,created_at,updated_at)
VALUES($1,$2,1000,7,'QUALIFIED_ABSENT',$3,'I10_CHARGE_TAP_V1','PLAYER_TAP_PRESERVATION','clone-native','clone native test',1,clock_timestamp(),clock_timestamp())`, sourcePlayer, serverID, revision); err != nil {
		t.Fatal(err)
	}
	guildSuffix := time.Now().UTC().UnixNano() % 999_999
	if guildSuffix < 1 {
		guildSuffix = 1
	}
	guildID := int64(serverID)*1_000_000 + guildSuffix
	if _, err := transaction.Exec(ctx, `INSERT INTO guilds(guild_id,logical_server_id,name,icon,apply_type,min_allow_level,vitality,policy_revision,created_at,updated_at) VALUES($1,$2,$3,1,0,1,0,'clone-native',clock_timestamp(),clock_timestamp())`, guildID, serverID, fmt.Sprintf("Guild %d", guildID)); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO guild_memberships(player_id,guild_id,role,joined_at,updated_at) VALUES($1,$2,0,clock_timestamp(),clock_timestamp())`, sourcePlayer, guildID); err != nil {
		t.Fatal(err)
	}
	low, high := sourcePlayer, friendPlayer
	if low > high {
		low, high = high, low
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO social_friendships(player_low_id,player_high_id,generation,active,activated_at,updated_at) VALUES($1,$2,1,true,clock_timestamp(),clock_timestamp())`, low, high); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO mail_records(mail_uuid,recipient_player_id,namespace,wire_id,source_kind,source_key,created_at,compatibility_policy_version) VALUES($1,$2,'NORMAL',1,'TEST','clone-native',clock_timestamp(),'ANY')`, mustCloneUUID(t).String(), sourcePlayer); err != nil {
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return cloneSeed{sourcePlayer: sourcePlayer, friendPlayer: friendPlayer, account: sourceAccount.String(), login: fmt.Sprintf("clone-%d@example.test", time.Now().UTC().UnixNano()), password: "secret-1"}
}

func allocateCloneServerPlayer(t *testing.T, ctx context.Context, transaction tx.Tx, serverID int32) int64 {
	t.Helper()
	var playerID int64
	if err := transaction.QueryRow(ctx, `UPDATE logical_servers SET next_player_id=next_player_id+1 WHERE logical_server_id=$1 RETURNING next_player_id-1`, serverID).Scan(&playerID); err != nil {
		t.Fatal(err)
	}
	return playerID
}

func mustCloneUUID(t *testing.T) ids.UUID {
	t.Helper()
	created, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func cloneService(t *testing.T, pool *pg.Pool, catalog playerdata.CloneCatalog) playerdata.CloneService {
	t.Helper()
	return playerdata.CloneService{
		Store:     playerdatastore.Store{},
		Accounts:  identitystore.Store{},
		Players:   i4store.ClonePlayerAllocator{},
		Directory: i4store.RestoredDirectoryRebuilder{Canonical: i5store.Store{}, Conquer: conquerstore.Store{}},
		Content:   contentReader{pool: pool},
		Catalog:   catalog,
	}
}

// contentReader is the production contentstore read path without a second store.
type contentReader struct{ pool *pg.Pool }

func (reader contentReader) ActiveRevision(ctx context.Context, query tx.Queryer) (string, error) {
	var revision string
	err := query.QueryRow(ctx, `SELECT revision_id FROM gxb_content_revisions ORDER BY revision_id LIMIT 1`).Scan(&revision)
	return revision, err
}

func (reader contentReader) ReadPlayerDisplayCatalogTx(ctx context.Context, query tx.Queryer, revision string) (player.DisplayCatalog, error) {
	var raw string
	if err := query.QueryRow(ctx, `SELECT payload::text FROM content_player_display_catalogs WHERE revision_id=$1`, revision).Scan(&raw); err != nil {
		return player.DisplayCatalog{}, err
	}
	var catalog player.DisplayCatalog
	if err := json.Unmarshal([]byte(raw), &catalog); err != nil {
		return player.DisplayCatalog{}, err
	}
	return catalog, nil
}

func TestAccountCloneCopiesOwnStateAndLeavesSharedRows(t *testing.T) {
	pool := exportPool(t)
	catalog, err := playerdata.LoadCloneCatalog(exportRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	seed := seedCloneSource(t, pool, 1)
	service := cloneService(t, pool, catalog)
	bound, err := operator.AccountsModule().BindCommands(map[string]operator.Handler{"accounts.clone": operator.CloneAccountHandler(service)})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := operator.NewRegistry(bound)
	if err != nil {
		t.Fatal(err)
	}
	bus := operator.Bus{Runner: tx.Runner{DB: pool}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: registry.Handlers()}
	key, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	envelope := operator.Envelope{Principal: "clone-native", Role: operator.RoleRoot, Scope: "global", Reason: "G52 clone native test", SemanticKey: key.String()}
	payload, err := json.Marshal(playerdata.CloneRequest{SourcePlayerID: seed.sourcePlayer, TargetServerID: 2, Login: seed.login, Password: seed.password, Name: "Cloned Name"})
	if err != nil {
		t.Fatal(err)
	}
	command, err := operator.NewCommand("accounts.clone", envelope, payload)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := bus.Execute(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.State != operator.StateApplied {
		t.Fatalf("state = %s result = %s", outcome.State, outcome.Result)
	}
	var result playerdata.CloneResult
	if err := json.Unmarshal(outcome.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result.PlayerID <= 200000 || result.PlayerID >= 300000 || result.LogicalServerID != 2 || result.Name != "Cloned Name" {
		t.Fatalf("result = %+v", result)
	}
	if result.AccountUID == "" || result.Tables == 0 || result.Rows == 0 {
		t.Fatalf("result = %+v", result)
	}

	var accountID string
	var logicalServer int32
	if err := pool.QueryRow(context.Background(), `SELECT account_id::text,logical_server_id FROM players WHERE player_id=$1`, result.PlayerID).Scan(&accountID, &logicalServer); err != nil {
		t.Fatal(err)
	}
	if accountID != result.AccountUID || logicalServer != 2 {
		t.Fatalf("cloned player account=%s server=%d", accountID, logicalServer)
	}
	var name string
	var level int64
	if err := pool.QueryRow(context.Background(), `SELECT p.display_name,pr.level FROM player_profiles p JOIN player_progression pr USING(player_id) WHERE p.player_id=$1`, result.PlayerID).Scan(&name, &level); err != nil {
		t.Fatal(err)
	}
	if name != "Cloned Name" || level != 42 {
		t.Fatalf("profile name=%q level=%d", name, level)
	}
	var directoryName string
	var directoryLevel int64
	if err := pool.QueryRow(context.Background(), `SELECT name,lev FROM player_directory_profiles WHERE player_id=$1`, result.PlayerID).Scan(&directoryName, &directoryLevel); err != nil {
		t.Fatal(err)
	}
	if directoryName != "Cloned Name" || directoryLevel != 42 {
		t.Fatalf("directory name=%q level=%d", directoryName, directoryLevel)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM player_heroes WHERE player_id=$1 AND partner_id=7`, result.PlayerID); got != 1 {
		t.Fatalf("cloned heroes = %d", got)
	}
	if got := countRows(t, pool, `SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=40001053`, result.PlayerID); got != 5 {
		t.Fatalf("cloned item quantity = %d", got)
	}
	if got := countRows(t, pool, `SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='GOLD'`, result.PlayerID); got != 9001 {
		t.Fatalf("cloned gold = %d", got)
	}
	if got := countRows(t, pool, `SELECT vip_level FROM commerce_privilege_roots WHERE player_id=$1`, result.PlayerID); got != 7 {
		t.Fatalf("cloned vip = %d", got)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM guild_memberships WHERE player_id=$1`, result.PlayerID); got != 0 {
		t.Fatalf("cloned guild memberships = %d", got)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM social_friendships WHERE player_low_id=$1 OR player_high_id=$1`, result.PlayerID); got != 0 {
		t.Fatalf("cloned friendships = %d", got)
	}
	if got := countRows(t, pool, `SELECT count(*) FROM mail_records WHERE recipient_player_id=$1`, result.PlayerID); got != 0 {
		t.Fatalf("cloned mail = %d", got)
	}

	var algorithm, salt, hash string
	var iterations int
	if err := pool.QueryRow(context.Background(), `SELECT password_algorithm,password_iterations,password_salt,password_hash FROM sdk_logins WHERE login_normalized=$1`, identitylifecycle.NormalizeSDKLogin(seed.login)).Scan(&algorithm, &iterations, &salt, &hash); err != nil {
		t.Fatal(err)
	}
	if !identitylifecycle.VerifySDKPassword(algorithm, iterations, salt, hash, seed.password) {
		t.Fatal("the cloned login password does not verify")
	}

	if got := countRows(t, pool, `SELECT count(*) FROM player_profiles WHERE player_id=$1 AND display_name='Source Name'`, seed.sourcePlayer); got != 1 {
		t.Fatal("the source player changed")
	}
	if got := countRows(t, pool, `SELECT count(*) FROM mail_records WHERE recipient_player_id=$1`, seed.sourcePlayer); got != 1 {
		t.Fatal("the source mail changed")
	}
	if got := countRows(t, pool, `SELECT count(*) FROM guild_memberships WHERE player_id=$1`, seed.sourcePlayer); got != 1 {
		t.Fatal("the source guild membership changed")
	}

	var storedResult string
	if err := pool.QueryRow(context.Background(), `SELECT result_json::text FROM operator_commands WHERE semantic_key=$1`, envelope.SemanticKey).Scan(&storedResult); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(storedResult, seed.password) {
		t.Fatal("the audit result leaked the password")
	}
}
