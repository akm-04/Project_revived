package stockruntime

import (
	"context"
	"testing"

	app "gxb.local/backend/v2/internal/application/campaign"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
)

type campaignRentalAliasProbe struct {
	CampaignPort
	fights []app.Fight
}

func (p *campaignRentalAliasProbe) Fight(_ context.Context, _ identity.ActorContext, request app.Fight, _ operation.Context) (map[string]any, error) {
	p.fights = append(p.fights, request)
	return map[string]any{}, nil
}

func campaignRentalAliasDispatch(t *testing.T, probe *campaignRentalAliasProbe, params map[string]any) int {
	t.Helper()
	dispatcher := CampaignDispatcher{Authority: httpAuthority{actorForHTTP(t)}, Service: probe}
	return dispatcher.Dispatch(context.Background(), heroReq(t, 113, params)).HTTPStatus
}

func campaignRentalAliasParams() map[string]any {
	return map[string]any{"campaign_id": int64(100001), "campaign_type": int64(1), "formation": "1|2"}
}

func TestCampaignFightAnniversaryRentalAliasesReachService(t *testing.T) {
	for _, tc := range []struct {
		name   string
		player any
		unit   any
	}{
		{"stock numeric pair", int64(20000002), int64(30001)},
		{"string unit", int64(20000002), "30001"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := &campaignRentalAliasProbe{}
			params := campaignRentalAliasParams()
			params["rent_hero_player"] = tc.player
			params["rent_hero_id"] = tc.unit
			if status := campaignRentalAliasDispatch(t, probe, params); status != 200 {
				t.Fatalf("status %d", status)
			}
			if len(probe.fights) != 1 {
				t.Fatalf("service calls %d", len(probe.fights))
			}
			fight := probe.fights[0]
			if fight.CampaignID != 100001 || fight.Type != 1 || len(fight.Formation) != 2 || fight.Formation[0] != 1 || fight.Formation[1] != 2 {
				t.Fatalf("ordinary fight fields lost: %+v", fight)
			}
			if fight.RentPlayer != 20000002 || fight.RentFormation != 30001 || fight.RentPetPlayer != 0 || fight.RentPetID != 0 {
				t.Fatalf("alias not normalized: %+v", fight)
			}
		})
	}
}

func TestCampaignFightAnniversaryRentalAliasesRejectConflictsAndPartialPairs(t *testing.T) {
	cases := map[string]map[string]any{
		"canonical player conflicts": {
			"rent_player_id": int64(20000009), "rent_formation": "30001",
			"rent_hero_player": int64(20000002), "rent_hero_id": int64(30001),
		},
		"canonical unit conflicts": {
			"rent_player_id": int64(20000002), "rent_formation": "30002",
			"rent_hero_player": int64(20000002), "rent_hero_id": int64(30001),
		},
		"alias player without unit": {"rent_hero_player": int64(20000002)},
		"alias unit without player": {"rent_hero_id": int64(30001)},
	}
	for name, fields := range cases {
		t.Run(name, func(t *testing.T) {
			probe := &campaignRentalAliasProbe{}
			params := campaignRentalAliasParams()
			for key, value := range fields {
				params[key] = value
			}
			if status := campaignRentalAliasDispatch(t, probe, params); status != 400 {
				t.Fatalf("status %d", status)
			}
			if len(probe.fights) != 0 {
				t.Fatalf("invalid request reached service: %+v", probe.fights)
			}
		})
	}
}

func TestCampaignFightKeepsTutorRentalRejected(t *testing.T) {
	probe := &campaignRentalAliasProbe{}
	params := campaignRentalAliasParams()
	params["tutor_rent_hero"] = "tutor-info"
	if status := campaignRentalAliasDispatch(t, probe, params); status != 400 {
		t.Fatalf("status %d", status)
	}
	params["rent_hero_player"] = int64(20000002)
	params["rent_hero_id"] = int64(30001)
	if status := campaignRentalAliasDispatch(t, probe, params); status != 400 {
		t.Fatalf("alias pair with tutor field status %d", status)
	}
	if len(probe.fights) != 0 {
		t.Fatalf("tutor rental reached service: %+v", probe.fights)
	}
}

func TestCampaignFightCanonicalRentalUnaffected(t *testing.T) {
	probe := &campaignRentalAliasProbe{}
	params := campaignRentalAliasParams()
	params["rent_player_id"] = int64(20000002)
	params["rent_formation"] = "30001"
	if status := campaignRentalAliasDispatch(t, probe, params); status != 200 {
		t.Fatalf("status %d", status)
	}
	if len(probe.fights) != 1 || probe.fights[0].RentPlayer != 20000002 || probe.fights[0].RentFormation != 30001 {
		t.Fatalf("canonical rental changed: %+v", probe.fights)
	}
	probe = &campaignRentalAliasProbe{}
	params = campaignRentalAliasParams()
	params["rent_player_id"] = int64(20000002)
	params["rent_formation"] = "30001"
	params["rent_hero_player"] = int64(20000002)
	params["rent_hero_id"] = int64(30001)
	if status := campaignRentalAliasDispatch(t, probe, params); status != 200 {
		t.Fatalf("matching canonical and alias status %d", status)
	}
}
