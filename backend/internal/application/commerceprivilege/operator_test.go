package commerceprivilege

import (
	"context"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func TestOperatorVIPEditorRefusesLevelsOutsideTheCatalog(t *testing.T) {
	editor := OperatorVIPEditor{}
	for _, level := range []int64{-1, 16, 100} {
		_, err := editor.OperatorSetVIPTx(context.Background(), vipTestTx{}, i5.AdminOperator{ID: "root", ReasonCode: "test"}, identity.PlayerID(1), identity.LogicalServerID(1), level, "key", operation.Context{StartedAt: time.Unix(5000, 0).UTC()})
		if !errors.Is(err, ErrOperatorVIPLevel) {
			t.Fatalf("level %d: err = %v", level, err)
		}
	}
}

type vipTestTx struct{}

func (vipTestTx) QueryRow(context.Context, string, ...any) tx.Row { panic("unused") }
func (vipTestTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) {
	panic("unused")
}
func (vipTestTx) Commit(context.Context) error   { return nil }
func (vipTestTx) Rollback(context.Context) error { return nil }
