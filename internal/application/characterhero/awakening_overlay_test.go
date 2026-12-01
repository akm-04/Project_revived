package characterhero

import (
	"context"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type overlayAwakeningStore struct {
	clockClampAwakeningStore
	raws map[int64]character.RawAwakeningBirth
}

func (s *overlayAwakeningStore) FindRawAwakeningTx(_ context.Context, _ tx.Queryer, ref character.HeroRef) (character.RawAwakeningBirth, bool, error) {
	raw, found := s.raws[ref.PartnerID]
	return raw, found, nil
}

// A Top Floor defense shows five saved partners; an awakened hero outside the
// team must not fail the display (MID 272 "awakening roster Hero missing").
func TestAwakeningOverlaySkipsHeroesOutsideAPartialRoster(t *testing.T) {
	revision := strings.Repeat("ab", 32)
	born := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	hero := func(partner int64) character.Hero {
		return character.Hero{RawSkills: character.NewHeroRawSkillSeed(), PlayerID: 7, PartnerID: partner,
			TableID: 11001001, OriginTableID: 11001001, Kind: character.NormalHero, Star: 1, Level: 100,
			Color: 15, CreationContentRevision: revision, StateVersion: 1, CreatedAt: born, UpdatedAt: born}
	}
	raw := func(partner int64, stage int64) character.RawAwakeningBirth {
		return character.RawAwakeningBirth{Ref: character.HeroRef{PlayerID: 7, PartnerID: partner}, Version: 1, RawStage: stage,
			BirthPolicy: character.RawAwakeningBirthPolicy, CreationContentRevision: revision,
			BirthAt: born, CreatedAt: born, UpdatedAt: born}
	}
	service := Service{
		AcquisitionStore: &acqStore{heroes: map[int64]character.Hero{1: hero(1), 2: hero(2)}},
		Acquisition:      acqContent{progContent: progContent{template: map[int64]character.HeroTemplateProgression{11001001: {Kind: character.NormalHero}}}},
		Awakening:        &overlayAwakeningStore{raws: map[int64]character.RawAwakeningBirth{1: raw(1, 1), 2: raw(2, 2)}},
	}
	row := map[string]any{}
	body := map[string]any{"heros": map[string]any{"1": row}}
	if err := service.OverlayRosterTx(context.Background(), &fakeTx{}, identity.ActorContext{PlayerID: 7}, revision, born, body); err != nil {
		t.Fatal(err)
	}
	if row["twice_awake_stage"] != int64(1) {
		t.Fatalf("partner 1 stage = %v", row["twice_awake_stage"])
	}
	if len(body["heros"].(map[string]any)) != 1 {
		t.Fatal("the overlay added a hero outside the projected team")
	}
}
