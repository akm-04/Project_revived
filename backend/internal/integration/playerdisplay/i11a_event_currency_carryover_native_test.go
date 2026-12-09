//go:build postgres

package playerdisplay_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
)

func currencyCarryoverCatalog(t *testing.T) appevents.RecycleCatalog {
	t.Helper()
	raw, err := eventscontent.RecycleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := appevents.ParseRecycleCatalog(raw)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func currencyCarryoverCleanup(t *testing.T, p *postgres.Pool, activityIDs ...int64) {
	t.Helper()
	for _, activityID := range activityIDs {
		for _, statement := range []string{
			`DELETE FROM player_event_claims WHERE occurrence_id IN (SELECT id FROM event_occurrences WHERE activity_id=$1)`,
			`DELETE FROM event_occurrences WHERE activity_id=$1`,
			`DELETE FROM event_definition_sync_conflicts WHERE activity_id=$1`,
			`DELETE FROM event_definitions WHERE activity_id=$1`,
		} {
			exec(t, p, statement, activityID)
		}
	}
}

func deployCurrencyCarryoverDefinition(t *testing.T, p *postgres.Pool, definition string) {
	t.Helper()
	key, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{
		Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "cpo-24 carryover native", SemanticKey: key.String(),
	}, json.RawMessage(definition))
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := eventOperatorBus(t, p).Execute(ctx, command)
	if err != nil {
		t.Fatalf("deploy %s: %v", definition, err)
	}
	if outcome.State != operator.StateApplied {
		t.Fatalf("deploy %s: %s %s", definition, outcome.State, outcome.Result)
	}
}

func currencyCarryoverJobs(t *testing.T, p *postgres.Pool, at time.Time) appevents.Jobs {
	t.Helper()
	jobs := settlementJobs(p, at, appevents.ChoiceGrant{})
	jobs.Recycles = currencyCarryoverCatalog(t)
	jobs.Stacks = i5store.Store{}
	jobs.Debits = appi5.MaterialCostDebiter{Store: i5store.Store{}, Content: contentstore.Store{}}
	jobs.Receipts = kernelstore.Store{}
	return jobs
}

func seedPlayerStack(t *testing.T, p *postgres.Pool, player identity.PlayerID, itemID, quantity int64) {
	t.Helper()
	exec(t, p, `INSERT INTO player_economy_owners(player_id,state_version,created_at)
		VALUES($1,1,now()) ON CONFLICT (player_id) DO NOTHING`, int64(player))
	exec(t, p, `INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at)
		VALUES($1,$2,$3,1,now(),now())
		ON CONFLICT (player_id,item_id) DO UPDATE SET quantity=EXCLUDED.quantity,updated_at=EXCLUDED.updated_at`,
		int64(player), itemID, quantity)
}

func scalarBalance(t *testing.T, p *postgres.Pool, player identity.PlayerID, resource string) int64 {
	t.Helper()
	var amount int64
	if err := p.QueryRow(ctx, `SELECT COALESCE((SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key=$2),0)`,
		int64(player), resource).Scan(&amount); err != nil {
		t.Fatal(err)
	}
	return amount
}

func eventReceiptCount(t *testing.T, p *postgres.Pool, player identity.PlayerID, operation string, occurrenceID int64) int {
	t.Helper()
	var count int
	if err := p.QueryRow(ctx, `SELECT COUNT(*) FROM gxb_operation_receipts
		WHERE owner_kind='player' AND owner_key=$1 AND domain='events' AND operation=$2 AND semantic_key=$3`,
		fmt.Sprintf("%d", int64(player)), operation, fmt.Sprintf("%d", occurrenceID)).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func eventMailCount(t *testing.T, p *postgres.Pool, player identity.PlayerID) int {
	t.Helper()
	var count int
	if err := p.QueryRow(ctx, `SELECT COUNT(*) FROM mail_records WHERE recipient_player_id=$1`, int64(player)).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func spendEventCount(t *testing.T, p *postgres.Pool, player identity.PlayerID, resource string) int {
	t.Helper()
	var count int
	if err := p.QueryRow(ctx, `SELECT COUNT(*) FROM player_spend_events WHERE player_id=$1 AND resource=$2`,
		int64(player), resource).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func playerClaimCount(t *testing.T, p *postgres.Pool, player identity.PlayerID, occurrenceID int64) int {
	t.Helper()
	var count int
	if err := p.QueryRow(ctx, `SELECT COUNT(*) FROM player_event_claims WHERE player_id=$1 AND occurrence_id=$2`,
		int64(player), occurrenceID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// TestEventCurrencyCarryoverPolicyNative covers CPO-24 on real PostgreSQL: an
// omitted policy keeps the event currency across occurrence end (progress is
// per occurrence), explicit CLEAR wipes only its configured currency through
// the i5 debit with no gold/gem conversion, and a replay does not wipe twice.
func TestEventCurrencyCarryoverPolicyNative(t *testing.T) {
	p := pool(t)
	installed(t, p)

	t.Run("omitted keeps currency across occurrence end", func(t *testing.T) {
		const activityID = int64(2301)
		currencyCarryoverCleanup(t, p, activityID)
		t.Cleanup(func() { currencyCarryoverCleanup(t, p, activityID) })
		a := bornActorOn(t, p, 1)
		exec(t, p, `UPDATE player_directory_profiles SET lev=50 WHERE player_id=$1`, int64(a.PlayerID))
		deploySingleTier(t, p, activityID)
		now := time.Now().UTC()
		occurrence := scheduleOccurrence(t, p, int64(a.LogicalServerID), activityID, now.Add(-72*time.Hour), "1d")
		seedPlayerStack(t, p, a.PlayerID, 50001692, 2)

		jobs := currencyCarryoverJobs(t, p, now)
		if err := jobs.SettleDue(ctx); err != nil {
			t.Fatal(err)
		}
		if quantity := stackQuantity(t, p, a.PlayerID, 50001692); quantity != 2 {
			t.Fatalf("default KEEP wiped the currency: quantity = %d, want 2", quantity)
		}
		if receipts := eventReceiptCount(t, p, a.PlayerID, appevents.CurrencyClearOperationName, occurrence.ID); receipts != 0 {
			t.Fatalf("default KEEP wrote %d clear receipts, want 0", receipts)
		}
		if claims := playerClaimCount(t, p, a.PlayerID, occurrence.ID); claims != 1 {
			t.Fatalf("settled tier claims = %d, want 1", claims)
		}
		second := scheduleOccurrence(t, p, int64(a.LogicalServerID), activityID, now.Add(-20*time.Hour), "1h")
		if claims := playerClaimCount(t, p, a.PlayerID, second.ID); claims != 0 {
			t.Fatalf("the next occurrence inherited %d claims, want progress reset", claims)
		}
	})

	t.Run("explicit KEEP on a catalog activity leaves currency and mails nothing", func(t *testing.T) {
		const activityID = int64(1177)
		if _, found := currencyCarryoverCatalog(t).Rule(activityID); !found {
			t.Fatalf("activity %d must carry a T0058 recycle rule for this case", activityID)
		}
		currencyCarryoverCleanup(t, p, activityID)
		t.Cleanup(func() { currencyCarryoverCleanup(t, p, activityID) })
		a := bornActorOn(t, p, 1)
		deployCurrencyCarryoverDefinition(t, p, fmt.Sprintf(`{"activity_id":%d,"revision":1,"archetype":"DISPLAY","client_requirements":{},"default_days":3,"currency_carryover":"KEEP"}`, activityID))
		now := time.Now().UTC()
		occurrence := scheduleOccurrence(t, p, int64(a.LogicalServerID), activityID, now.Add(-25*time.Hour), "1d")
		seedPlayerStack(t, p, a.PlayerID, 50001692, 3)

		jobs := currencyCarryoverJobs(t, p, now)
		if err := jobs.SettleDue(ctx); err != nil {
			t.Fatal(err)
		}
		var settledAt time.Time
		if err := p.QueryRow(ctx, `SELECT settled_at FROM event_occurrences WHERE id=$1`, occurrence.ID).Scan(&settledAt); err != nil {
			t.Fatalf("the occurrence must settle: %v", err)
		}
		if quantity := stackQuantity(t, p, a.PlayerID, 50001692); quantity != 3 {
			t.Fatalf("explicit KEEP wiped the currency: quantity = %d, want 3", quantity)
		}
		if mails := eventMailCount(t, p, a.PlayerID); mails != 0 {
			t.Fatalf("explicit KEEP delivered %d recycle mails, want 0", mails)
		}
		if receipts := eventReceiptCount(t, p, a.PlayerID, appevents.CurrencyClearOperationName, occurrence.ID); receipts != 0 {
			t.Fatalf("explicit KEEP wrote %d clear receipts, want 0", receipts)
		}
	})

	t.Run("clear wipes only configured currency without conversion", func(t *testing.T) {
		const activityID = int64(2302)
		currencyCarryoverCleanup(t, p, activityID)
		t.Cleanup(func() { currencyCarryoverCleanup(t, p, activityID) })
		a := bornActorOn(t, p, 1)
		exec(t, p, `UPDATE player_directory_profiles SET lev=50 WHERE player_id=$1`, int64(a.PlayerID))
		deployCurrencyCarryoverDefinition(t, p, fmt.Sprintf(`{"activity_id":%d,"revision":1,"archetype":"DISPLAY","client_requirements":{},"default_days":3,"currency_carryover":"CLEAR","currency_item_ids":[50001692]}`, activityID))
		now := time.Now().UTC()
		occurrence := scheduleOccurrence(t, p, int64(a.LogicalServerID), activityID, now.Add(-25*time.Hour), "1d")
		seedPlayerStack(t, p, a.PlayerID, 50001692, 4)
		seedPlayerStack(t, p, a.PlayerID, 50001003, 5)
		manaBefore := scalarBalance(t, p, a.PlayerID, "mana")
		crystalBefore := scalarBalance(t, p, a.PlayerID, "crystal")

		jobs := currencyCarryoverJobs(t, p, now)
		if err := jobs.SettleDue(ctx); err != nil {
			t.Fatal(err)
		}
		if quantity := stackQuantity(t, p, a.PlayerID, 50001692); quantity != 0 {
			t.Fatalf("CLEAR currency = %d, want 0", quantity)
		}
		if quantity := stackQuantity(t, p, a.PlayerID, 50001003); quantity != 5 {
			t.Fatalf("CLEAR touched an unconfigured stack: %d, want 5", quantity)
		}
		if manaAfter := scalarBalance(t, p, a.PlayerID, "mana"); manaAfter != manaBefore {
			t.Fatalf("CLEAR converted to mana: %d -> %d", manaBefore, manaAfter)
		}
		if crystalAfter := scalarBalance(t, p, a.PlayerID, "crystal"); crystalAfter != crystalBefore {
			t.Fatalf("CLEAR converted to crystal: %d -> %d", crystalBefore, crystalAfter)
		}
		if mails := eventMailCount(t, p, a.PlayerID); mails != 0 {
			t.Fatalf("CLEAR delivered %d conversion mails, want 0", mails)
		}
		if spends := spendEventCount(t, p, a.PlayerID, "item:50001692"); spends != 1 {
			t.Fatalf("CLEAR spend rows = %d, want the one atomic debit", spends)
		}
		if receipts := eventReceiptCount(t, p, a.PlayerID, appevents.CurrencyClearOperationName, occurrence.ID); receipts != 1 {
			t.Fatalf("CLEAR receipts = %d, want 1", receipts)
		}

		exec(t, p, `UPDATE event_occurrences SET settled_at=NULL WHERE id=$1`, occurrence.ID)
		if err := jobs.SettleDue(ctx); err != nil {
			t.Fatalf("replayed settlement: %v", err)
		}
		if quantity := stackQuantity(t, p, a.PlayerID, 50001692); quantity != 0 {
			t.Fatalf("replay left currency = %d, want 0", quantity)
		}
		if receipts := eventReceiptCount(t, p, a.PlayerID, appevents.CurrencyClearOperationName, occurrence.ID); receipts != 1 {
			t.Fatalf("replay clear receipts = %d, want 1", receipts)
		}
		if spends := spendEventCount(t, p, a.PlayerID, "item:50001692"); spends != 1 {
			t.Fatalf("replay spend rows = %d, want 1", spends)
		}
	})

	t.Run("convert is rejected at definition validation", func(t *testing.T) {
		key, err := ids.NewUUID()
		if err != nil {
			t.Fatal(err)
		}
		definition := fmt.Sprintf(`{"activity_id":%d,"revision":1,"archetype":"DISPLAY","client_requirements":{},"currency_carryover":"CONVERT"}`, int64(2303))
		command, err := operator.NewCommand("events.definition.deploy", operator.Envelope{
			Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "cpo-24 convert refusal", SemanticKey: key.String(),
		}, json.RawMessage(definition))
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := eventOperatorBus(t, p).Execute(ctx, command)
		if err != nil {
			t.Fatal(err)
		}
		if outcome.State != operator.StateRefused {
			t.Fatalf("CONVERT deploy state = %s, want refused: %s", outcome.State, outcome.Result)
		}
		var refusal operator.Refusal
		if err := json.Unmarshal(outcome.Result, &refusal); err != nil {
			t.Fatal(err)
		}
		if refusal.Code != appevents.CodeDefinitionInvalid {
			t.Fatalf("CONVERT refusal code = %q, want %q", refusal.Code, appevents.CodeDefinitionInvalid)
		}
	})
}
