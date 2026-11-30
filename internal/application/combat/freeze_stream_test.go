package combat

import (
	"context"
	"strings"
	"testing"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	d "gxb.local/backend/v2/internal/domain/combat"
)

type streamFixtureRules struct{}

func (streamFixtureRules) ID() string                  { return strings.Repeat("b", 64) }
func (streamFixtureRules) SourceArchiveSHA256() string { return strings.Repeat("c", 64) }
func (streamFixtureRules) FighterClass(string, int64) (string, bool, bool) {
	return "Lvmeng", true, true
}
func (streamFixtureRules) BattleLineup(int64) ([][]int64, []int64, error) { return nil, nil, nil }

// TestFreezeSelectsStreamForClientCapableMode freezes a template fight under an
// unflagged and a test-only flagged registration: only the flagged one records
// MRG32K3A_CLIENT_V1 in the snapshot.
func TestFreezeSelectsStreamForClientCapableMode(t *testing.T) {
	observedAt := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	freezer := &freezer{service: Service{Rules: streamFixtureRules{}}, scope: ca.CoherentReadScope{ContentRevision: strings.Repeat("a", 64), ObservedAt: observedAt}}
	template := Participant{Origin: d.Template, Kind: d.HeroActor, Identity: 10001001, TemplateParams: map[string]any{"table_id": 10001001}}
	request := BattleRequest{CampaignType: 1, TeamA: []Participant{template}, WavesB: [][]Participant{{template}}}
	locator := d.Locator{DomainKind: "TOP_FLOOR", AuthorityScope: "server:1", DomainLocator: "player:1"}
	cases := []struct {
		name         string
		registration d.ModeRegistration
		want         string
	}{
		{name: "unflagged mode stays HMAC", registration: d.ModeRegistration{Key: d.ModeTopFloor}, want: d.EntropyPolicyVersion},
		{name: "flagged mode freezes MRG", registration: d.ModeRegistration{Key: d.ModeTopFloor, ClientCapable: true}, want: d.ClientEntropyPolicyVersion},
	}
	for _, testCase := range cases {
		snapshot, err := freezer.freeze(context.Background(), locator, request, nil, d.ServerReport, testCase.registration.EntropyPolicy())
		if err != nil {
			t.Fatalf("%s: %v", testCase.name, err)
		}
		if snapshot.EntropyPolicy != testCase.want {
			t.Fatalf("%s: snapshot froze %q, want %q", testCase.name, snapshot.EntropyPolicy, testCase.want)
		}
	}
}
