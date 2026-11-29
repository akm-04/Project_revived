package characterhero

import (
	"context"
	"strings"
	"testing"
	"time"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type awakeningSkinStore struct {
	savedRaw  character.RawAwakeningBirth
	savedHero character.Hero
	saved     bool
}

func (s *awakeningSkinStore) FindRawAwakeningTx(context.Context, tx.Queryer, character.HeroRef) (character.RawAwakeningBirth, bool, error) {
	return character.RawAwakeningBirth{}, false, nil
}
func (s *awakeningSkinStore) SaveRawAwakeningTx(_ context.Context, _ tx.Tx, raw character.RawAwakeningBirth, _ int64) error {
	s.savedRaw = raw
	return nil
}
func (s *awakeningSkinStore) SaveHeroAwakeningTx(_ context.Context, _ tx.Tx, hero character.Hero, _ int64) error {
	s.savedHero = hero
	s.saved = true
	return nil
}

type awakeningSkinContent struct {
	AcquisitionContent
	originTableID int64
}

func (c awakeningSkinContent) HeroTemplateProgressionTx(context.Context, tx.Queryer, string, int64) (character.HeroTemplateProgression, error) {
	return character.HeroTemplateProgression{Kind: character.NormalHero, OriginTableID: c.originTableID, InitialStar: 3}, nil
}

func awakeningSkinFixture(t *testing.T) (character.Hero, objective.AwakeDefinition, objective.AwakeInstance, operation.Context, time.Time) {
	t.Helper()
	at := time.Now().UTC().Truncate(time.Microsecond)
	hero := character.Hero{
		RawSkills:               character.NewHeroRawSkillSeed(),
		PlayerID:                7,
		PartnerID:               1,
		TableID:                 10001001,
		OriginTableID:           10001001,
		Kind:                    character.NormalHero,
		Star:                    3,
		Level:                   100,
		Color:                   15,
		CreationContentRevision: strings.Repeat("ab", 32),
		StateVersion:            1,
		CreatedAt:               at,
		UpdatedAt:               at,
	}
	def := objective.AwakeDefinition{ID: 1001003, Type: 1, Stage: 2, Before: 10001001, After: 11001001}
	instance := objective.AwakeInstance{Mission: 1001003, Type: 1, OwnerID: hero.PartnerID, Generation: 1, Revision: hero.CreationContentRevision}
	var id ids.UUID
	id[15] = 9
	return hero, def, instance, operation.Context{ID: id, StartedAt: at}, at
}

func awakeningSkinService(hero character.Hero) (Service, *awakeningSkinStore) {
	store := &awakeningSkinStore{}
	return Service{Awakening: store, Acquisition: awakeningSkinContent{originTableID: hero.OriginTableID}}, store
}

func applyAwakeningSkin(t *testing.T, service Service, hero character.Hero, def objective.AwakeDefinition, instance objective.AwakeInstance, action string, op operation.Context, at time.Time) (appi5.AwakeningHero, error) {
	t.Helper()
	return service.ApplyAwakeningHeroLockedTx(context.Background(), &fakeTx{}, appi5.AwakeningHero{Hero: hero}, def, instance, action, op, at)
}

func TestAwakeningClaimEquipsAwakeningSkinOverDefault(t *testing.T) {
	hero, def, instance, op, at := awakeningSkinFixture(t)
	hero.IllusionSkinID = character.DefaultIllusionSkinID
	service, store := awakeningSkinService(hero)
	next, err := applyAwakeningSkin(t, service, hero, def, instance, "claim", op, at)
	if err != nil {
		t.Fatal(err)
	}
	if next.Hero.TableID != 11001001 || next.Hero.IllusionSkinID != character.AwakenedIllusionSkinID {
		t.Fatalf("awakened hero %+v", next.Hero)
	}
	if !store.saved || store.savedHero.IllusionSkinID != character.AwakenedIllusionSkinID {
		t.Fatalf("persisted hero %+v", store.savedHero)
	}
}

func TestAwakeningClaimEquipsAwakeningSkinOverSelectedBaseCard(t *testing.T) {
	hero, def, instance, op, at := awakeningSkinFixture(t)
	hero.IllusionSkinID = 0
	hero.CurrentSkinID = 40001001
	service, _ := awakeningSkinService(hero)
	next, err := applyAwakeningSkin(t, service, hero, def, instance, "claim", op, at)
	if err != nil {
		t.Fatal(err)
	}
	if next.Hero.IllusionSkinID != character.AwakenedIllusionSkinID {
		t.Fatalf("base card kept: %+v", next.Hero)
	}
}

func TestAwakeningClaimKeepsEquippedEventSkin(t *testing.T) {
	hero, def, instance, op, at := awakeningSkinFixture(t)
	hero.IllusionSkinID = character.DefaultIllusionSkinID
	hero.CurrentSkinID = 40001001
	service, store := awakeningSkinService(hero)
	next, err := applyAwakeningSkin(t, service, hero, def, instance, "claim", op, at)
	if err != nil {
		t.Fatal(err)
	}
	if next.Hero.IllusionSkinID != character.DefaultIllusionSkinID || store.savedHero.IllusionSkinID != character.DefaultIllusionSkinID {
		t.Fatalf("ordinary event skin replaced: %+v", next.Hero)
	}
}

func TestAwakeningClaimKeepsExplicitIllusionSkin(t *testing.T) {
	hero, def, instance, op, at := awakeningSkinFixture(t)
	hero.IllusionSkinID = 40001005
	service, _ := awakeningSkinService(hero)
	next, err := applyAwakeningSkin(t, service, hero, def, instance, "claim", op, at)
	if err != nil {
		t.Fatal(err)
	}
	if next.Hero.IllusionSkinID != 40001005 {
		t.Fatalf("illusion skin replaced: %+v", next.Hero)
	}
}

func TestAwakeningClaimKeepsAwakeningCardWhenAlreadySelected(t *testing.T) {
	hero, def, instance, op, at := awakeningSkinFixture(t)
	hero.IllusionSkinID = character.AwakenedIllusionSkinID
	service, _ := awakeningSkinService(hero)
	next, err := applyAwakeningSkin(t, service, hero, def, instance, "claim", op, at)
	if err != nil {
		t.Fatal(err)
	}
	if next.Hero.IllusionSkinID != character.AwakenedIllusionSkinID {
		t.Fatalf("awakening card changed: %+v", next.Hero)
	}
}

func TestAwakeningClaimReplayDoesNotReplaceLaterSkinChoice(t *testing.T) {
	hero, def, instance, op, at := awakeningSkinFixture(t)
	hero.IllusionSkinID = character.DefaultIllusionSkinID
	service, store := awakeningSkinService(hero)
	next, err := applyAwakeningSkin(t, service, hero, def, instance, "claim", op, at)
	if err != nil {
		t.Fatal(err)
	}
	saved := store.savedHero
	awakened := next.Hero
	awakened.IllusionSkinID = 0
	if _, err = applyAwakeningSkin(t, service, awakened, def, instance, "claim", op, at); err == nil {
		t.Fatal("second awakening claim accepted")
	}
	if store.savedHero != saved {
		t.Fatal("refused replay wrote the hero")
	}
}

func TestAwakeningOpenDoesNotTouchSkinSelectors(t *testing.T) {
	hero, _, _, op, at := awakeningSkinFixture(t)
	raw, err := character.NewRawAwakeningBirth(hero)
	if err != nil {
		t.Fatal(err)
	}
	hero.IllusionSkinID = character.DefaultIllusionSkinID
	def := objective.AwakeDefinition{ID: 2001001, Type: 2, Stage: 1, Before: hero.TableID}
	instance := objective.AwakeInstance{Mission: 2001001, Type: 2, OwnerID: hero.PartnerID, Generation: 1, Revision: hero.CreationContentRevision}
	service, _ := awakeningSkinService(hero)
	next, err := service.ApplyAwakeningHeroLockedTx(context.Background(), &fakeTx{}, appi5.AwakeningHero{Hero: hero, Raw: &raw}, def, instance, "open", op, at)
	if err != nil {
		t.Fatal(err)
	}
	if next.Hero.IllusionSkinID != character.DefaultIllusionSkinID {
		t.Fatalf("open changed the selector: %+v", next.Hero)
	}
}
