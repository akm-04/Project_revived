package operator

import (
	"context"
	"errors"
	"testing"
	"time"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type summaryDirectory struct {
	player playerdirectory.OperatorPlayer
	exists bool
	err    error
}

func (fake summaryDirectory) FindPlayersTx(context.Context, tx.Queryer, playerdirectory.OperatorFind) ([]playerdirectory.OperatorPlayer, error) {
	return nil, errors.New("unused fake directory")
}

func (summaryDirectory) OperatorPlayersTx(context.Context, tx.Queryer, []identity.PlayerID) ([]playerdirectory.OperatorPlayer, error) {
	return nil, nil
}

func (fake summaryDirectory) OperatorPlayerTx(context.Context, tx.Queryer, identity.PlayerID) (playerdirectory.OperatorPlayer, bool, error) {
	return fake.player, fake.exists, fake.err
}

type summaryWallet struct {
	wallet appi5.OperatorWallet
	err    error
}

func (fake summaryWallet) OperatorWalletTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.OperatorWallet, error) {
	return fake.wallet, fake.err
}

func summaryFixture() summaryDirectory {
	return summaryDirectory{
		player: playerdirectory.OperatorPlayer{PlayerID: 100001, AccountUID: "acct-100001", Name: "Alice", Level: 42, LogicalServerID: 1, CreatedAt: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)},
		exists: true,
	}
}

func summaryService(directory summaryDirectory, wallet summaryWallet) PlayerReadService {
	return PlayerReadService{
		Runner:     tx.Runner{DB: inventoryRunner{}},
		Operations: operationForInventoryTest(),
		Directory:  directory,
		Wallet:     wallet,
	}
}

func TestPlayerSummaryShowsIdentityWhenTheWalletReadFails(t *testing.T) {
	service := summaryService(summaryFixture(), summaryWallet{err: errors.New("privilege catalog for the stored revision is gone")})
	summary, err := service.Summary(context.Background(), 100001)
	if err != nil {
		t.Fatalf("summary = %v", err)
	}
	if summary.Name != "Alice" || summary.PlayerID != 100001 || summary.Level != 42 || summary.LogicalServerID != 1 {
		t.Fatalf("identity = %+v", summary.PlayerRow)
	}
	if summary.WalletError == "" {
		t.Fatal("the failed wallet read is not named")
	}
}

func TestPlayerSummaryReadsTheWalletWhenItAnswers(t *testing.T) {
	service := summaryService(summaryFixture(), summaryWallet{wallet: appi5.OperatorWallet{Gold: 1234, Crystals: 99, VIPLevel: 3, Exp: 456}})
	summary, err := service.Summary(context.Background(), 100001)
	if err != nil {
		t.Fatalf("summary = %v", err)
	}
	if summary.Gold != 1234 || summary.Crystals != 99 || summary.VIPLevel != 3 || summary.Exp != 456 || summary.WalletError != "" {
		t.Fatalf("summary = %+v", summary)
	}
}
