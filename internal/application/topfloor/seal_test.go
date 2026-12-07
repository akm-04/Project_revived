package topfloor

import (
	"errors"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/character"
	d "gxb.local/backend/v2/internal/domain/topfloor"
)

func sealHero(partner, table, origin int64) character.Hero {
	return character.Hero{PartnerID: partner, TableID: table, OriginTableID: origin}
}

func TestSealHeroMatchesClientFirstTableID(t *testing.T) {
	owned := []character.Hero{sealHero(11, 11001001, 10001001), sealHero(12, 10001002, 10001002)}
	if !defenseHoldsSeal([]int64{11}, owned, 10001001) {
		t.Fatal("an awakened defense hero is its pre-awaken table id")
	}
	if defenseHoldsSeal([]int64{11}, owned, 11001001) {
		t.Fatal("the awakened table id is not the client's seal value")
	}
	if !formationHoldsSeal([]int64{12}, owned, 10001002) {
		t.Fatal("a normal hero is its own first table id")
	}
	if formationHoldsSeal([]int64{99}, owned, 10001001) {
		t.Fatal("an unowned partner matched the seal")
	}
}

func TestPlayerRejectsNegativeSeal(t *testing.T) {
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	player := d.Catalog{}.NewPlayer(100001, 1, strings.Repeat("a", 64), 10326, at)
	if err := player.Validate(); err != nil {
		t.Fatalf("fixture player: %v", err)
	}
	player.SealTableID = -1
	if err := player.Validate(); !errors.Is(err, d.ErrConflict) {
		t.Fatalf("negative seal = %v", err)
	}
	player.SealTableID = 10001001
	if err := player.Validate(); err != nil {
		t.Fatalf("positive seal: %v", err)
	}
}
