//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/events/sevenlogin"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/eventsevenlogin"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func sevenLoginModules(t *testing.T, p *postgres.Pool) appevents.Modules {
	t.Helper()
	owner := eventstore.Store{}
	child := sevenlogin.Child{Store: owner, Events: owner, Claims: owner,
		Content:      contentstore.Store{Queryer: p},
		Entitlements: extensionEntitlements(p)}
	modules, err := appevents.NewModules(append(appevents.CoreModules(), sevenlogin.Module(child))...)
	if err != nil {
		t.Fatal(err)
	}
	return modules
}

func sevenLoginActivity(t *testing.T, p *postgres.Pool, a identity.ActorContext, modules appevents.Modules) stockruntime.ActivityDispatcher {
	t.Helper()
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{eventsevenlogin.ActivityID})
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}}
}

func sevenLoginDetails(t *testing.T, dispatcher stockruntime.ActivityDispatcher, a identity.ActorContext) map[string]any {
	t.Helper()
	response := dispatcher.Dispatch(ctx, playtestRequest(a, 229, map[string]any{}))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("229: %d %#v", response.HTTPStatus, response.Body)
	}
	rows, ok := response.Body["list"].([]any)
	if !ok || len(rows) != 1 {
		t.Fatalf("229 list = %#v", response.Body)
	}
	row, ok := rows[0].(map[string]any)
	if !ok || row["table_id"] != eventsevenlogin.ActivityID {
		t.Fatalf("229 row = %#v", rows[0])
	}
	details, ok := row["details"].(map[string]any)
	if !ok {
		t.Fatalf("229 details = %#v", row)
	}
	return details
}

func loginSevenLogin(t *testing.T, p *postgres.Pool, a identity.ActorContext, at time.Time) {
	t.Helper()
	reconciler := sevenlogin.LoginReconciler{Store: eventstore.Store{}, Events: eventstore.Store{}, Players: i4store.PlayerRootLocker{}}
	transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	if err := reconciler.ReconcileCharacterLogin(ctx, transaction, a, extensionOperation(t), at); err != nil {
		_ = transaction.Rollback(ctx)
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func claimSevenLoginDaily(t *testing.T, service appevents.ClaimService, a identity.ActorContext) appevents.ClaimResult {
	t.Helper()
	result, err := service.ClaimDaily(ctx, a, extensionOperation(t), eventsevenlogin.ActivityID)
	if err != nil {
		t.Fatalf("daily claim: %v", err)
	}
	return result
}

func sevenLoginStateRows(t *testing.T, p *postgres.Pool, a identity.ActorContext) int64 {
	t.Helper()
	var count int64
	if err := p.QueryRow(ctx, `SELECT COUNT(*) FROM event_sevenlogin_state WHERE player_id=$1`, int64(a.PlayerID)).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// TestEventSevenLoginNative proves the production 1003 path: the login
// reconciler advances one game day per distinct 05:00 GMT+8 day only while the
// occurrence runs, MID 229 details never advance it, the no-award MID 231 claim
// grants the next catalogue day with an exact replay, and purge follows
// settlement.
func TestEventSevenLoginNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	exec(t, p, `DELETE FROM event_sevenlogin_state WHERE occurrence_id IN (SELECT id FROM event_occurrences WHERE activity_id=$1)`, eventsevenlogin.ActivityID)
	extensionReset(t, p, eventsevenlogin.ActivityID)
	a := bornActor(t, p)
	modules := sevenLoginModules(t, p)

	// D1: no active occurrence writes no progress row. Anchor the login at the
	// middle of a game day that is strictly after the occurrence start
	// (time.Now()-1h) regardless of UTC hour so a slow run cannot cross the
	// 05:00 GMT+8 boundary and the login never precedes the occurrence.
	realNow := time.Now().UTC()
	now := modes.DayBegins(modes.Day(realNow)).Add(12 * time.Hour)
	if now.Before(realNow) {
		now = now.Add(24 * time.Hour)
	}
	loginSevenLogin(t, p, a, now)
	if rows := sevenLoginStateRows(t, p, a); rows != 0 {
		t.Fatalf("login without an occurrence wrote %d rows", rows)
	}

	extensionDeployAndSchedule(t, p, eventsevenlogin.ActivityID, modules)
	activity := sevenLoginActivity(t, p, a, modules)
	service := extensionClaims(t, p, modules)
	if !service.DailyClaimAvailable(eventsevenlogin.ActivityID) {
		t.Fatal("1003 must accept the stock no-award MID 231 shape")
	}

	// A 229 read before any login neither lists a day nor creates state.
	details := sevenLoginDetails(t, activity, a)
	if details["day_count"] != int64(0) || details["is_awards"] != "0|0|0|0|0|0|0" {
		t.Fatalf("fresh details = %#v", details)
	}
	if rows := sevenLoginStateRows(t, p, a); rows != 0 {
		t.Fatalf("229 read wrote %d rows", rows)
	}

	loginSevenLogin(t, p, a, now)
	loginSevenLogin(t, p, a, now)
	details = sevenLoginDetails(t, activity, a)
	if details["day_count"] != int64(1) || details["can_award"] != int64(1) || details["is_awarded"] != int64(0) {
		t.Fatalf("day one details = %#v", details)
	}

	itemBefore := stackQuantity(t, p, a.PlayerID, 50001002)
	dispatcher := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: service}
	response := dispatcher.Dispatch(ctx, playtestRequest(a, 231, map[string]any{"activity_id": eventsevenlogin.ActivityID}))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("MID 231 day one: %d %#v", response.HTTPStatus, response.Body)
	}
	if response.Body["sign_times"] != int64(1) {
		t.Fatalf("day one sign_times = %#v", response.Body)
	}
	if got := stackQuantity(t, p, a.PlayerID, 50001002) - itemBefore; got != 10 {
		t.Fatalf("day one granted %d of 50001002, want 10", got)
	}
	details = sevenLoginDetails(t, activity, a)
	if details["is_awarded"] != int64(1) || details["is_awards"] != "1|0|0|0|0|0|0" {
		t.Fatalf("claimed day one details = %#v", details)
	}

	// A fresh request on the same game day has no counted day left.
	if _, err := service.ClaimDaily(ctx, a, extensionOperation(t), eventsevenlogin.ActivityID); err == nil {
		t.Fatal("second claim on the same day succeeded")
	}
	if details = sevenLoginDetails(t, activity, a); details["day_count"] != int64(1) {
		t.Fatalf("229 read advanced the day: %#v", details)
	}

	loginSevenLogin(t, p, a, now.Add(24*time.Hour))
	details = sevenLoginDetails(t, activity, a)
	if details["day_count"] != int64(2) || details["can_award"] != int64(1) {
		t.Fatalf("day two details = %#v", details)
	}
	crystalBefore := scalarAmount(t, p, a, eventsevenlogin.ResourceCrystal)
	replayOperation := extensionOperation(t)
	first, err := service.ClaimDaily(ctx, a, replayOperation, eventsevenlogin.ActivityID)
	if err != nil {
		t.Fatalf("day two claim: %v", err)
	}
	if first.SignTimes == nil || *first.SignTimes != 2 {
		t.Fatalf("day two sign_times = %+v", first)
	}
	if got := scalarAmount(t, p, a, eventsevenlogin.ResourceCrystal) - crystalBefore; got != 88 {
		t.Fatalf("day two granted %d crystal, want 88", got)
	}
	// The same operation replays the stored reply without granting again.
	firstRaw, _ := json.Marshal(first)
	crystalAfterFirst := scalarAmount(t, p, a, eventsevenlogin.ResourceCrystal)
	replay, err := service.ClaimDaily(ctx, a, replayOperation, eventsevenlogin.ActivityID)
	if err != nil {
		t.Fatalf("exact replay: %v", err)
	}
	replayRaw, _ := json.Marshal(replay)
	if !bytes.Equal(firstRaw, replayRaw) || scalarAmount(t, p, a, eventsevenlogin.ResourceCrystal) != crystalAfterFirst {
		t.Fatal("exact replay answered another body or granted again")
	}
	if _, err := service.ClaimDaily(ctx, a, extensionOperation(t), eventsevenlogin.ActivityID); err == nil {
		t.Fatal("a second fresh claim on day two succeeded")
	}

	loginSevenLogin(t, p, a, now.Add(48*time.Hour))
	third := claimSevenLoginDaily(t, service, a)
	if third.SignTimes == nil || *third.SignTimes != 3 || len(third.Awards) == 0 {
		t.Fatalf("day three = %+v", third)
	}
	if details = sevenLoginDetails(t, activity, a); details["is_awards"] != "1|1|1|0|0|0|0" {
		t.Fatalf("day three flags = %#v", details)
	}

	var occurrenceID int64
	if err := p.QueryRow(ctx, `SELECT id FROM event_occurrences WHERE activity_id=$1 AND logical_server_id=$2`,
		eventsevenlogin.ActivityID, int64(a.LogicalServerID)).Scan(&occurrenceID); err != nil {
		t.Fatal(err)
	}
	settled := now.Add(-16 * 24 * time.Hour)
	exec(t, p, `UPDATE event_occurrences SET settled_at=$1 WHERE id=$2`, settled, occurrenceID)
	owner := eventstore.Store{}
	child := sevenlogin.Child{Store: owner, Events: owner, Claims: owner,
		Content:      contentstore.Store{Queryer: p},
		Entitlements: extensionEntitlements(p)}
	transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	purged, err := child.PurgeMinigameTx(ctx, transaction, settled.Add(24*time.Hour), 100)
	if err != nil {
		_ = transaction.Rollback(ctx)
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if purged == 0 {
		t.Fatal("no settled progress row was purged")
	}
}
