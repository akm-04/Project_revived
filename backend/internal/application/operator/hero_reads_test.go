package operator

import (
	"context"
	"errors"
	"testing"

	"gxb.local/backend/v2/internal/application/characterhero"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type heroReadFake struct {
	rows []characterhero.OperatorHeroRow
	err  error
}

func (fake heroReadFake) OperatorHeroesTx(context.Context, tx.Queryer, identity.PlayerID) ([]characterhero.OperatorHeroRow, error) {
	return fake.rows, fake.err
}

func heroReadService(directory summaryDirectory, heroes heroReadFake) PlayerHeroReadService {
	return PlayerHeroReadService{Runner: tx.Runner{DB: inventoryRunner{}}, Operations: operationForInventoryTest(), Directory: directory, Heroes: heroes}
}

func TestPlayerHeroesReadAnswersThePickerRows(t *testing.T) {
	rows := []characterhero.OperatorHeroRow{{PartnerID: 1, TableID: 10001001, Level: 40, Star: 5, Color: 2}}
	service := heroReadService(summaryFixture(), heroReadFake{rows: rows})
	reply, err := service.Read(context.Background(), 100001)
	if err != nil {
		t.Fatal(err)
	}
	if reply.PlayerID != 100001 || len(reply.Heroes) != 1 || reply.Heroes[0].PartnerID != 1 || reply.Heroes[0].Color != 2 {
		t.Fatalf("reply = %+v", reply)
	}
}

func TestPlayerHeroesReadRefusesUnknownPlayersAndBadIDs(t *testing.T) {
	unknown := heroReadService(summaryDirectory{}, heroReadFake{})
	_, err := unknown.Read(context.Background(), 100001)
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != CodePlayerUnknown {
		t.Fatalf("unknown player error = %v", err)
	}
	_, err = unknown.Read(context.Background(), 0)
	if !errors.As(err, &refusal) || refusal.Code != CodeReadInvalid {
		t.Fatalf("bad id error = %v", err)
	}
}
