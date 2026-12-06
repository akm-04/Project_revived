//go:build postgres

package playerdisplay_test

import (
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	app "gxb.local/backend/v2/internal/application/playerdisplay"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func TestOperatorRenameNativeAppliesTheClientRulesWithoutCost(t *testing.T) {
	p := pool(t)
	rev := installed(t, p)
	a := actor(t, p)
	s := service(p, p)
	exec(t, p, `UPDATE player_profiles SET display_name='Before' WHERE player_id=$1`, int64(a.PlayerID))
	exec(t, p, `UPDATE player_directory_profiles SET name='Before' WHERE player_id=$1`, int64(a.PlayerID))

	at := time.Now().UTC()
	transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.OperatorRenameTx(ctx, transaction, a.LogicalServerID, a.PlayerID, "After", at)
	if err != nil {
		transaction.Rollback(ctx)
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if result.OldName != "Before" || result.NewName != "After" || result.PlayerID != int64(a.PlayerID) {
		t.Fatalf("result = %+v", result)
	}
	state, err := (i5store.Store{}).ReadDisplayStateTx(ctx, p, a.PlayerID, false)
	if err != nil {
		t.Fatal(err)
	}
	if state.Basis.Profile.DisplayName != "After" {
		t.Fatalf("canonical display = %q", state.Basis.Profile.DisplayName)
	}
	var directoryName string
	if err := p.Raw().QueryRow(ctx, `SELECT name FROM player_directory_profiles WHERE player_id=$1`, int64(a.PlayerID)).Scan(&directoryName); err != nil {
		t.Fatal(err)
	}
	if directoryName != "After" {
		t.Fatalf("directory display = %q", directoryName)
	}
	var crystals int64
	if err := p.Raw().QueryRow(ctx, `SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='crystal'`, int64(a.PlayerID)).Scan(&crystals); err != nil {
		t.Fatal(err)
	}
	if crystals != 1000 {
		t.Fatalf("the operator rename charged crystals: %d", crystals)
	}
	catalog, err := (contentstore.Store{}).ReadPlayerDisplayCatalogTx(ctx, p, rev)
	if err != nil {
		t.Fatal(err)
	}
	badTransaction, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer badTransaction.Rollback(ctx)
	if _, err := s.OperatorRenameTx(ctx, badTransaction, a.LogicalServerID, a.PlayerID, catalog.Words[0], at); !errors.Is(err, app.ErrRequest) {
		t.Fatalf("a banned word was accepted: %v", err)
	}
}
