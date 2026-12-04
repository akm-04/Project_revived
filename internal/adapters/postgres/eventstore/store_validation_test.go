package eventstore

import (
	"context"
	"errors"
	"testing"

	"gxb.local/backend/v2/internal/foundation/tx"
)

type hardeningQueryer struct{ calls int }

func (queryer *hardeningQueryer) QueryRow(context.Context, string, ...any) tx.Row {
	queryer.calls++
	return hardeningRow{}
}

type hardeningRow struct{}

func (hardeningRow) Scan(...any) error { return errors.New("the invalid period reached the query") }

// TestClaimTxRejectsInvalidUTF8PeriodBeforeQuery is A6/X4: invalid UTF-8 bytes
// must fail the invalid-input guard instead of reaching PostgreSQL.
func TestClaimTxRejectsInvalidUTF8PeriodBeforeQuery(t *testing.T) {
	for _, period := range []string{"\xff", "a\xfe"} {
		queryer := &hardeningQueryer{}
		if _, err := (Store{}).ClaimTx(context.Background(), queryer, 1, 1, 1, period); !errors.Is(err, errInvalid) {
			t.Fatalf("period %q = %v, want errInvalid", period, err)
		}
		if queryer.calls != 0 {
			t.Fatalf("period %q ran %d queries", period, queryer.calls)
		}
	}
}
