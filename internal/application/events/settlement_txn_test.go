package events

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/character"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// The settlement unit fixtures below prove the per-tuple transaction boundary
// without PostgreSQL: every Begin is one Runner transaction, effects carry the
// transaction handle that produced them, and a rollback drops the buffered
// writes (EVENTS_SETTLEMENT_OVERFLOW_V1 ruling 2).

type settlementClock struct{ at time.Time }

func (clock settlementClock) Now() time.Time { return clock.at.UTC() }

type settlementNoRow struct{}

func (settlementNoRow) Scan(...any) error {
	return errors.New("unexpected query in a settlement unit test")
}

type settlementTx struct {
	options tx.Options
	effects []settlementEffect
	claims  []string
	pending []func()
}

func (transaction *settlementTx) QueryRow(context.Context, string, ...any) tx.Row {
	return settlementNoRow{}
}

func (transaction *settlementTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) {
	return nil, nil
}

func (transaction *settlementTx) Commit(context.Context) error {
	for _, apply := range transaction.pending {
		apply()
	}
	transaction.pending = nil
	return nil
}

func (transaction *settlementTx) Rollback(context.Context) error {
	transaction.pending = nil
	transaction.claims = nil
	return nil
}

type settlementBeginner struct{ transactions []*settlementTx }

func (beginner *settlementBeginner) Begin(_ context.Context, options tx.Options) (tx.Tx, error) {
	transaction := &settlementTx{options: options}
	beginner.transactions = append(beginner.transactions, transaction)
	return transaction, nil
}

type settlementEffect struct {
	kind   string
	player int64
	source string
}

type settlementMailer struct {
	deliveries []settlementMailDelivery
	failAt     int
	calls      int
	order      *[]string
}

type settlementMailDelivery struct {
	player int64
	source string
}

func (mailer *settlementMailer) LockRecipientsTx(context.Context, tx.Tx, []identity.PlayerID) error {
	if mailer.order != nil {
		*mailer.order = append(*mailer.order, "mail-lock")
	}
	return nil
}

func (mailer *settlementMailer) DeliverTx(_ context.Context, transaction tx.Tx, request appi5.SettlementMailRequest) (mail.Record, bool, error) {
	mailer.calls++
	if mailer.failAt > 0 && mailer.calls == mailer.failAt {
		return mail.Record{}, false, errors.New("injected transient settlement failure")
	}
	if mailer.order != nil {
		*mailer.order = append(*mailer.order, "mail")
	}
	delivery := settlementMailDelivery{player: int64(request.Recipient), source: request.SourceKey}
	if current, ok := transaction.(*settlementTx); ok {
		current.effects = append(current.effects, settlementEffect{kind: "mail", player: delivery.player, source: delivery.source})
		current.pending = append(current.pending, func() { mailer.deliveries = append(mailer.deliveries, delivery) })
	}
	return mail.Record{}, false, nil
}

type settlementGrantRecorder struct {
	options []appi5.GrantTxOptions
	order   *[]string
}

func (recorder *settlementGrantRecorder) SettleGrantTx(_ context.Context, transaction tx.Tx, _ identity.ActorContext, plan grant.Plan, _ operation.Context, options appi5.GrantTxOptions) (appi5.GrantResult, error) {
	current, _ := transaction.(*settlementTx)
	if current != nil {
		current.effects = append(current.effects, settlementEffect{kind: "grant", player: int64(plan.PlayerID)})
	}
	if recorder.order != nil {
		*recorder.order = append(*recorder.order, "i5-grant")
	}
	recorder.options = append(recorder.options, options)
	return appi5.GrantResult{}, nil
}

// settlementHeroOwner records the HeroRoot lock and the hero write so the test
// can prove both precede the i5 grant and the claim (EVENTS_SETTLEMENT_OVERFLOW_V1
// ruling 3).
type settlementHeroOwner struct {
	order *[]string
	owned bool
}

func (owner settlementHeroOwner) LockStoryRosterTx(context.Context, tx.Tx, identity.PlayerID) error {
	*owner.order = append(*owner.order, "hero-root")
	return nil
}

func (owner settlementHeroOwner) OwnsOriginTx(context.Context, tx.Tx, identity.PlayerID, int64) (bool, error) {
	return owner.owned, nil
}

func (owner settlementHeroOwner) AwardStoryPartnerTx(context.Context, tx.Tx, identity.PlayerID, int64, string, operation.Context) (character.Hero, *character.CollectionAdmissionProof, error) {
	if owner.owned {
		return character.Hero{}, nil, errors.New("an owned hero must convert to its stone")
	}
	*owner.order = append(*owner.order, "hero-write")
	return character.Hero{}, &character.CollectionAdmissionProof{}, nil
}

type settlementPlayers struct{ players []PlayerRef }

func (source settlementPlayers) PlayersOfServerAfterTx(_ context.Context, _ tx.Queryer, _ identity.LogicalServerID, after identity.PlayerID, limit int) ([]PlayerRef, error) {
	page := make([]PlayerRef, 0, len(source.players))
	for _, player := range source.players {
		if player.PlayerID > after {
			page = append(page, player)
		}
	}
	if len(page) > limit {
		page = page[:limit]
	}
	return page, nil
}

type settlementContent struct{ revision string }

func (content settlementContent) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	return content.revision, nil
}

type settlementStore struct {
	Store
	definition *DefinitionRecord
	claims     map[string]string
	archived   bool
	order      *[]string
	// racer reports the claim as inserted by a concurrent tuple.
	racer bool
}

func claimRowKey(playerID, occurrenceID, tier int64) string {
	return fmt.Sprintf("%d:%d:%d", playerID, occurrenceID, tier)
}

func (store *settlementStore) DefinitionTx(context.Context, tx.Queryer, int64, int64) (*DefinitionRecord, error) {
	return store.definition, nil
}

func (store *settlementStore) HasClaimTx(_ context.Context, query tx.Queryer, playerID, occurrenceID, tier int64) (bool, error) {
	key := claimRowKey(playerID, occurrenceID, tier)
	if current, ok := query.(*settlementTx); ok {
		for _, pending := range current.claims {
			if pending == key {
				return true, nil
			}
		}
	}
	_, exists := store.claims[key]
	return exists, nil
}

func (store *settlementStore) InsertClaimTx(_ context.Context, transaction tx.Tx, claim Claim) (Claim, bool, error) {
	current, ok := transaction.(*settlementTx)
	if !ok {
		return Claim{}, false, ErrUnavailable
	}
	key := claimRowKey(claim.PlayerID, claim.OccurrenceID, claim.Tier)
	if _, exists := store.claims[key]; exists {
		return Claim{}, false, nil
	}
	for _, pending := range current.claims {
		if pending == key {
			return Claim{}, false, nil
		}
	}
	if store.racer {
		return Claim{}, false, nil
	}
	current.claims = append(current.claims, key)
	if store.order != nil {
		*store.order = append(*store.order, "claim")
	}
	current.pending = append(current.pending, func() { store.claims[key] = claim.GrantReceipt })
	return claim, true, nil
}

func (store *settlementStore) MarkSettledTx(_ context.Context, transaction tx.Tx, _ int64, _ time.Time) (bool, error) {
	current, ok := transaction.(*settlementTx)
	if !ok {
		return false, ErrUnavailable
	}
	current.pending = append(current.pending, func() { store.archived = true })
	return true, nil
}

func settlementAt() time.Time { return time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC) }

func settlementOccurrence() domainevents.Occurrence {
	at := settlementAt()
	until := at.Add(-time.Hour)
	return domainevents.Occurrence{ID: 9, LogicalServerID: 4, ActivityID: 2101, DefinitionRevision: 1, StartsAt: at.Add(-72 * time.Hour), EndsAt: &until, ClaimUntil: &until}
}

func settlementJobs(at time.Time, store *settlementStore, players []PlayerRef, mailer *settlementMailer, granting ChoiceGrant) (Jobs, *settlementBeginner) {
	beginner := &settlementBeginner{}
	jobs := Jobs{
		Runner:     tx.Runner{DB: beginner},
		Operations: operation.Factory{Clock: settlementClock{at: at}},
		Store:      store,
		Clock:      settlementClock{at: at},
		Players:    settlementPlayers{players: players},
		Mail:       mailer,
		ClaimGrant: granting,
		PlayerPage: 10,
	}
	return jobs, beginner
}

func settlementDefinition(tiers ...domainevents.Tier) *DefinitionRecord {
	return &DefinitionRecord{ActivityID: 2101, Revision: 1, Body: domainevents.Definition{ActivityID: 2101, Revision: 1, Archetype: domainevents.ArchetypeTieredClaim, Tiers: tiers}}
}

func settlementItemTier(id int64) domainevents.Tier {
	return domainevents.Tier{ID: id, Requirement: domainevents.Requirement{Kind: domainevents.RequirementPlayerLevel}, Choices: []domainevents.Choice{{Lines: []domainevents.RewardLine{{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 1}}}}}
}

func TestSettlementRunsEachTupleInItsOwnTransaction(t *testing.T) {
	at := settlementAt()
	order := []string{}
	store := &settlementStore{definition: settlementDefinition(settlementItemTier(1), settlementItemTier(2)), claims: map[string]string{}, order: &order}
	mailer := &settlementMailer{order: &order}
	jobs, beginner := settlementJobs(at, store, []PlayerRef{{PlayerID: 400001, Level: 10}, {PlayerID: 400002, Level: 10}}, mailer, ChoiceGrant{})
	op, err := jobs.newOperation()
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.SettleOccurrence(context.Background(), op, settlementOccurrence(), at); err != nil {
		t.Fatal(err)
	}

	settled := map[string]int{}
	tupleTransactions := 0
	for _, transaction := range beginner.transactions {
		if transaction.options.ReadOnly {
			if len(transaction.effects) != 0 {
				t.Fatalf("a read transaction carried an effect: %+v", transaction.effects)
			}
			continue
		}
		if transaction.options.Isolation != tx.Serializable {
			t.Fatalf("a settlement write ran at %s, want serializable", transaction.options.Isolation)
		}
		for _, effect := range transaction.effects {
			settled[effect.source]++
		}
		if len(transaction.effects) == 1 {
			tupleTransactions++
		}
	}
	if tupleTransactions != 4 {
		t.Fatalf("tuple transactions = %d, want 4 (one per occurrence/player/tier)", tupleTransactions)
	}
	occurrence := settlementOccurrence()
	for _, player := range []int64{400001, 400002} {
		for _, tier := range []int64{1, 2} {
			key := settlementSourceKeyForTest(occurrence.ID, player, tier)
			if settled[key] != 1 {
				t.Fatalf("tuple %s settled %d times, want 1", key, settled[key])
			}
		}
	}
	if len(mailer.deliveries) != 4 {
		t.Fatalf("committed mails = %d, want 4", len(mailer.deliveries))
	}
	if !store.archived {
		t.Fatal("the occurrence must archive after every tuple committed")
	}
	// Each ordinary tuple takes the rank-610 mail namespace before it writes the
	// claim or the mail (EVENTS_SETTLEMENT_OVERFLOW_V1 ruling 3).
	if want := strings.TrimSuffix(strings.Repeat("mail-lock,claim,mail,", 4), ","); strings.Join(order, ",") != want {
		t.Fatalf("ordinary tuple order = %v, want %s", order, want)
	}
}

func settlementSourceKeyForTest(occurrenceID, playerID, tier int64) string {
	return fmt.Sprintf("%d:%d:%d", occurrenceID, playerID, tier)
}

func TestSettlementHeroTierGrantsWithAllowOverflowMail(t *testing.T) {
	at := settlementAt()
	heroTier := domainevents.Tier{ID: 1, Requirement: domainevents.Requirement{Kind: domainevents.RequirementPlayerLevel}, Choices: []domainevents.Choice{{Lines: []domainevents.RewardLine{
		{Kind: domainevents.RewardKindHero, ItemID: 10001034, Amount: 1},
		{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 2},
	}}}}
	order := []string{}
	store := &settlementStore{definition: settlementDefinition(heroTier), claims: map[string]string{}, order: &order}
	mailer := &settlementMailer{}
	recorder := &settlementGrantRecorder{order: &order}
	granting := grantLinesFixture(nil)
	granting.Grants = recorder
	granting.HeroContent = foundationHeroContent{policy: character.HeroNormalSummonPolicy{Template: character.HeroAcquisitionTemplate{OriginTableID: 10001034}}}
	granting.Heroes = settlementHeroOwner{order: &order, owned: true}
	granting.Fragments = foundationFragments{stone: [2]int64{9001, 5}}
	jobs, _ := settlementJobs(at, store, []PlayerRef{{PlayerID: 400001, Level: 10}}, mailer, granting)
	jobs.Content = settlementContent{revision: strings.Repeat("a", 64)}
	op, err := jobs.newOperation()
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.SettleOccurrence(context.Background(), op, settlementOccurrence(), at); err != nil {
		t.Fatal(err)
	}
	if len(recorder.options) != 1 {
		t.Fatalf("hero grant calls = %d, want 1", len(recorder.options))
	}
	if !recorder.options[0].AllowOverflowMail {
		t.Fatal("settlement must pass AllowOverflowMail to the i5 grant")
	}
	if receipt := store.claims[claimRowKey(400001, 9, 1)]; receipt == settlementRefusedReceipt {
		t.Fatalf("a delivered hero tier must not record a refusal: %q", receipt)
	}
	if want := "hero-root,i5-grant,claim"; strings.Join(order, ",") != want {
		t.Fatalf("hero tuple order = %v, want %s", order, want)
	}

	// MID 231 free claims route a full-stack excess to overflow mail too
	// (owner-requested remake of the zero-options choice; the purchase path
	// keeps its explicit flag).
	if _, err := granting.GrantLines(context.Background(), stubTx{}, identity.ActorContext{PlayerID: 7}, operation.Context{}, &domainevents.Occurrence{ID: 9}, []domainevents.RewardLine{
		{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 1},
	}, "rev-1", "key"); err != nil {
		t.Fatal(err)
	}
	if !recorder.options[len(recorder.options)-1].AllowOverflowMail {
		t.Fatal("the interactive free claim must allow overflow mail")
	}
}

// An unowned hero is written under its own rank-400 lock before i5 takes the
// 610/700+ grant locks, and the claim row is written last
// (EVENTS_SETTLEMENT_OVERFLOW_V1 ruling 3).
func TestSettlementUnownedHeroTierLocksBeforeEveryWrite(t *testing.T) {
	at := settlementAt()
	heroTier := domainevents.Tier{ID: 1, Requirement: domainevents.Requirement{Kind: domainevents.RequirementPlayerLevel}, Choices: []domainevents.Choice{{Lines: []domainevents.RewardLine{
		{Kind: domainevents.RewardKindHero, ItemID: 10001034, Amount: 1},
		{Kind: domainevents.RewardKindItem, ItemID: 50001003, Amount: 2},
	}}}}
	order := []string{}
	store := &settlementStore{definition: settlementDefinition(heroTier), claims: map[string]string{}, order: &order}
	granting := grantLinesFixture(nil)
	granting.Grants = &settlementGrantRecorder{order: &order}
	granting.HeroContent = foundationHeroContent{policy: character.HeroNormalSummonPolicy{Template: character.HeroAcquisitionTemplate{OriginTableID: 10001034}}}
	granting.Heroes = settlementHeroOwner{order: &order}
	granting.Fragments = foundationFragments{stone: [2]int64{9001, 5}}
	jobs, _ := settlementJobs(at, store, []PlayerRef{{PlayerID: 400001, Level: 10}}, &settlementMailer{}, granting)
	jobs.Content = settlementContent{revision: strings.Repeat("a", 64)}
	op, err := jobs.newOperation()
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.SettleOccurrence(context.Background(), op, settlementOccurrence(), at); err != nil {
		t.Fatal(err)
	}
	if want := "hero-root,hero-write,i5-grant,claim"; strings.Join(order, ",") != want {
		t.Fatalf("unowned hero tuple order = %v, want %s", order, want)
	}
}

// A claim another tuple committed after the guard came back as a raced insert:
// the tuple rolls back instead of committing a second grant and the retry budget
// surfaces a definite abort the page can retry.
func TestSettlementHeroTierClaimRaceRollsBackTheTuple(t *testing.T) {
	at := settlementAt()
	heroTier := domainevents.Tier{ID: 1, Requirement: domainevents.Requirement{Kind: domainevents.RequirementPlayerLevel}, Choices: []domainevents.Choice{{Lines: []domainevents.RewardLine{
		{Kind: domainevents.RewardKindHero, ItemID: 10001034, Amount: 1},
	}}}}
	store := &settlementStore{definition: settlementDefinition(heroTier), claims: map[string]string{}, racer: true}
	granting := grantLinesFixture(nil)
	granting.HeroContent = foundationHeroContent{policy: character.HeroNormalSummonPolicy{Template: character.HeroAcquisitionTemplate{OriginTableID: 10001034}}}
	granting.Heroes = settlementHeroOwner{order: &[]string{}}
	jobs, _ := settlementJobs(at, store, []PlayerRef{{PlayerID: 400001, Level: 10}}, &settlementMailer{}, granting)
	jobs.Content = settlementContent{revision: strings.Repeat("a", 64)}
	op, err := jobs.newOperation()
	if err != nil {
		t.Fatal(err)
	}
	err = jobs.SettleOccurrence(context.Background(), op, settlementOccurrence(), at)
	if !tx.IsDefiniteAbortError(err) || !strings.Contains(err.Error(), errSettlementClaimRaced.Error()) {
		t.Fatalf("raced claim error = %v, want the retryable settlement race", err)
	}
	if _, committed := store.claims[claimRowKey(400001, 9, 1)]; committed {
		t.Fatal("a raced claim must not commit the tuple")
	}
	if store.archived {
		t.Fatal("a raced claim must not archive the occurrence")
	}
}

func TestSettlementTransientTupleFailureKeepsCommittedTuples(t *testing.T) {
	at := settlementAt()
	store := &settlementStore{definition: settlementDefinition(settlementItemTier(1)), claims: map[string]string{}}
	mailer := &settlementMailer{failAt: 2}
	jobs, _ := settlementJobs(at, store, []PlayerRef{{PlayerID: 400001, Level: 10}, {PlayerID: 400002, Level: 10}}, mailer, ChoiceGrant{})
	op, err := jobs.newOperation()
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.SettleOccurrence(context.Background(), op, settlementOccurrence(), at); err == nil {
		t.Fatal("the injected transient failure must surface")
	}
	if store.archived {
		t.Fatal("a transient tuple failure must prevent archival")
	}
	if _, committed := store.claims[claimRowKey(400001, 9, 1)]; !committed {
		t.Fatal("the first tuple must stay committed when the second tuple fails")
	}
	if _, committed := store.claims[claimRowKey(400002, 9, 1)]; committed {
		t.Fatal("the failed tuple must roll its claim back")
	}
	if len(mailer.deliveries) != 1 {
		t.Fatalf("committed mails after the failure = %d, want 1", len(mailer.deliveries))
	}

	mailer.failAt = 0
	retry, err := jobs.newOperation()
	if err != nil {
		t.Fatal(err)
	}
	if err := jobs.SettleOccurrence(context.Background(), retry, settlementOccurrence(), at); err != nil {
		t.Fatal(err)
	}
	if !store.archived {
		t.Fatal("the retry must archive the occurrence")
	}
	counts := map[int64]int{}
	for _, delivery := range mailer.deliveries {
		counts[delivery.player]++
	}
	if counts[400001] != 1 || counts[400002] != 1 {
		t.Fatalf("retry deliveries = %v, want each tuple once", counts)
	}
}
