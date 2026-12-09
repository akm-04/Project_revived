//go:build postgres

package events_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	appactivity "gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
	activityproj "gxb.local/backend/v2/internal/projection/activity"
)

const (
	displayListActivityID  int64 = 1032
	displayGrantActivityID int64 = 1033
)

// TestDisplayActivityListsInDirectory proves LQ-20: a DISPLAY definition for an
// id no owner serves reaches the MID 229 projection while the occurrence is
// active, and disappears once the claim window closes.
func TestDisplayActivityListsInDirectory(t *testing.T) {
	p := e4Pool(t)
	bus := e4Bus(t, p)
	e4ResetServer(t, p, e4Server)
	e4SeedServer(t, p, e4Server)
	e4DeployDisplay(t, bus, displayListActivityID)
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	occurrence := e4Schedule(t, bus, e4Server, displayListActivityID, start, "1d")
	actor := displayActor(t, e4Server, 400900)

	modules, err := appevents.NewModules(appevents.CoreModules()...)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := appactivity.NewRegistry(appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, []int64{displayListActivityID}), nil)
	if err != nil {
		t.Fatal(err)
	}
	directory := appactivity.Directory{Registry: registry}
	listAt := func(at time.Time) []any {
		t.Helper()
		rows, err := directory.ListAt(context.Background(), actor, at, nil)
		if err != nil {
			t.Fatal(err)
		}
		list, ok := activityproj.List(rows)["list"].([]any)
		if !ok {
			t.Fatalf("229 list = %#v", activityproj.List(rows))
		}
		return list
	}

	list := listAt(time.Now().UTC())
	if len(list) != 1 {
		t.Fatalf("229 list = %#v", list)
	}
	row := list[0].(map[string]any)
	if row["table_id"] != displayListActivityID || row["is_open"] != int64(1) || row["days"] != int64(3) {
		t.Fatalf("display row = %#v", row)
	}
	if row["start_time"] != occurrence.StartsAt.Unix() || occurrence.EndsAt == nil || row["end_time"] != occurrence.EndsAt.Unix() {
		t.Fatalf("display window = %#v, occurrence %+v", row, occurrence)
	}
	details, ok := row["details"].(map[string]any)
	if !ok || len(details) != 0 {
		t.Fatalf("a DISPLAY row carries empty details, got %#v", row["details"])
	}
	if _, present, err := directory.LookupAt(context.Background(), actor, time.Now().UTC(), displayListActivityID, nil); err != nil || !present {
		t.Fatalf("MID 234 lookup: present=%v err=%v", present, err)
	}
	if occurrence.EndsAt == nil || occurrence.ClaimUntil == nil || !occurrence.ClaimUntil.Equal(*occurrence.EndsAt) {
		t.Fatalf("a DISPLAY occurrence must carry no claim window: %+v", occurrence)
	}

	// A DISPLAY has no claim window, so its row leaves the list at its end.
	if rows := listAt(occurrence.EndsAt.Add(time.Second)); len(rows) != 0 {
		t.Fatalf("229 must drop a DISPLAY row at its end: %#v", rows)
	}

	// end_now must not reopen a claim window the activity can never honour.
	e4Applied(t, bus, e4Command(t, "events.end_now", &occurrence.Revision, "global", map[string]any{"occurrence_id": occurrence.ID}))
	if rows := listAt(time.Now().UTC().Add(time.Second)); len(rows) != 0 {
		t.Fatalf("end_now must not keep a DISPLAY row: %#v", rows)
	}
	if rows := listAt(time.Now().UTC().Add(time.Hour)); len(rows) != 0 {
		t.Fatalf("end_now must not reopen a DISPLAY claim window: %#v", rows)
	}
}

// TestDisplayOccurrenceGrantsNothing proves a DISPLAY occurrence is never
// claimable (claim.go:155) and settles without a mail (jobs.go:469).
func TestDisplayOccurrenceGrantsNothing(t *testing.T) {
	p := e4Pool(t)
	bus := e4Bus(t, p)
	e4ResetServer(t, p, e4Server)
	e4SeedServer(t, p, e4Server)
	e4DeployDisplay(t, bus, displayGrantActivityID)
	now := time.Now().UTC()
	occurrence := e4Schedule(t, bus, e4Server, displayGrantActivityID, now.Add(-72*time.Hour), "1d")
	actor := displayActor(t, e4Server, 400901)

	claims := appevents.ClaimService{
		Runner:      tx.Runner{DB: p},
		Store:       eventstore.Store{},
		Fence:       displayFence{},
		Players:     displayPlayerRoots{root: playerroot.Root{PlayerID: actor.PlayerID, LogicalServerID: actor.LogicalServerID}},
		Levels:      displayLevels{},
		Content:     displayContent{},
		ChoiceGrant: displayChoiceGrant(),
	}
	op, err := operation.Factory{Clock: clock.System{}}.New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := claims.Claim(context.Background(), actor, op, appevents.RewardRequest{ActivityID: displayGrantActivityID, AwardID: 1, Choice: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("a DISPLAY claim must be refused, got %v", err)
	}
	if count := e4ClaimCount(t, p, occurrence.ID); count != 0 {
		t.Fatalf("a DISPLAY claim wrote %d claim rows", count)
	}

	if err := e4SettlementJobs(t, p, now, 10).SettleDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if settled := e4SettledAt(t, p, occurrence.ID); settled == nil {
		t.Fatal("the DISPLAY occurrence must settle")
	}
	if mails := e4MailCountForOccurrence(t, p, occurrence.ID); mails != 0 {
		t.Fatalf("a DISPLAY occurrence mailed %d rows", mails)
	}
}

func displayActor(t *testing.T, server identity.LogicalServerID, player identity.PlayerID) identity.ActorContext {
	t.Helper()
	makeUUID := func(b byte) ids.UUID {
		var uuid ids.UUID
		uuid[15] = b
		return uuid
	}
	accountID, err := identity.AccountIDFrom(makeUUID(1))
	if err != nil {
		t.Fatal(err)
	}
	sessionID, err := identity.SessionIDFrom(makeUUID(2))
	if err != nil {
		t.Fatal(err)
	}
	contextID, err := identity.ContextIDFrom(makeUUID(3))
	if err != nil {
		t.Fatal(err)
	}
	return identity.ActorContext{
		AccountID: accountID, AccountUID: "display-uid", SessionID: sessionID, ContextID: contextID,
		LogicalServerID: server, PlayerID: player, ContextGeneration: 1, SessionLivenessVersion: 1, ContextLivenessVersion: 1,
	}
}

// The claim refusal happens before any of these ports is used; the stubs keep
// the production service constructor shape without a second harness.
type displayFence struct{}

func (displayFence) FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error {
	return nil
}

type displayPlayerRoots struct{ root playerroot.Root }

func (r displayPlayerRoots) LockPlayerRootsTx(context.Context, tx.Tx, identity.LogicalServerID, []identity.PlayerID) ([]playerroot.Root, error) {
	return []playerroot.Root{r.root}, nil
}

type displayLevels struct{}

func (displayLevels) PlayerLevelTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return 0, false, nil
}

type displayContent struct{}

func (displayContent) ActiveRevision(context.Context, tx.Queryer) (string, error) { return "", nil }

func displayChoiceGrant() appevents.ChoiceGrant {
	return appevents.ChoiceGrant{
		HeroContent: displayHeroContent{}, Heroes: displayHeroOwner{}, Fragments: displayHeroFragments{},
		Grants: displayGrantSettler{}, HeroWire: func(character.Hero) (map[string]any, error) { return nil, nil },
	}
}

type displayHeroContent struct{}

func (displayHeroContent) HeroNormalSummonTx(context.Context, tx.Queryer, string, int64) (character.HeroNormalSummonPolicy, error) {
	return character.HeroNormalSummonPolicy{}, nil
}

type displayHeroOwner struct{}

func (displayHeroOwner) LockStoryRosterTx(context.Context, tx.Tx, identity.PlayerID) error {
	return nil
}

func (displayHeroOwner) OwnsOriginTx(context.Context, tx.Tx, identity.PlayerID, int64) (bool, error) {
	return false, nil
}

func (displayHeroOwner) AwardStoryPartnerTx(context.Context, tx.Tx, identity.PlayerID, int64, string, operation.Context) (character.Hero, *character.CollectionAdmissionProof, error) {
	return character.Hero{}, nil, nil
}

type displayHeroFragments struct{}

func (displayHeroFragments) HeroFragmentsTx(context.Context, tx.Queryer, string, int64) ([2]int64, error) {
	return [2]int64{}, nil
}

type displayGrantSettler struct{}

func (displayGrantSettler) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error) {
	return appi5.GrantResult{}, nil
}
