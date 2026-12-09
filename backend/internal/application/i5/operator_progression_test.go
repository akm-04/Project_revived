package i5

import (
	"context"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/player"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func testProgressionPolicy() player.ProgressionPolicy {
	return player.ProgressionPolicy{Revision: "test-progression", Rows: []player.ProgressionRow{
		{Level: 1, MaxEnergy: 60, AwardEnergy: 5, TotalExp: 10},
		{Level: 2, MaxEnergy: 70, AwardEnergy: 6, TotalExp: 30},
		{Level: 3, MaxEnergy: 80, AwardEnergy: 7, TotalExp: 60},
	}}
}

func TestOperatorProgressionTargetUsesTheLevelThresholdWhenExpIsAbsent(t *testing.T) {
	policy := testProgressionPolicy()
	cases := map[int64]int64{1: 0, 2: 10, 3: 30}
	for level, want := range cases {
		got, err := operatorProgressionTarget(policy, level, nil)
		if err != nil || got != want {
			t.Fatalf("level %d: target = %d, %v; want %d", level, got, err, want)
		}
	}
}

func TestOperatorProgressionTargetAcceptsExpInsideTheBand(t *testing.T) {
	for _, testCase := range []struct {
		level int64
		exp   int64
	}{{1, 0}, {1, 9}, {2, 10}, {2, 29}, {3, 30}, {3, 59}} {
		got, err := operatorProgressionTarget(testProgressionPolicy(), testCase.level, &testCase.exp)
		if err != nil || got != testCase.exp {
			t.Fatalf("level %d exp %d: target = %d, %v", testCase.level, testCase.exp, got, err)
		}
	}
}

func TestOperatorProgressionTargetRefusesLevelsAndExpOutsideTheBand(t *testing.T) {
	policy := testProgressionPolicy()
	for _, level := range []int64{0, 4} {
		if _, err := operatorProgressionTarget(policy, level, nil); !errors.Is(err, ErrOperatorProgressionLevel) {
			t.Fatalf("level %d: err = %v", level, err)
		}
	}
	for _, testCase := range []struct {
		level int64
		exp   int64
	}{{1, 10}, {2, 9}, {2, 30}, {3, 60}, {3, 1000}} {
		exp := testCase.exp
		if _, err := operatorProgressionTarget(policy, testCase.level, &exp); !errors.Is(err, ErrOperatorProgressionExp) {
			t.Fatalf("level %d exp %d: err = %v", testCase.level, testCase.exp, err)
		}
	}
}

func TestOperatorProgressionRefusesAnOutOfRangeLevelBeforeTouchingDependencies(t *testing.T) {
	_, err := (Service{}).OperatorSetProgressionTx(context.Background(), statsTestTx{}, AdminOperator{ID: "root", ReasonCode: "test"}, identity.PlayerID(1), 0, nil, "key", operation.Context{StartedAt: time.Unix(5000, 0).UTC()})
	if !errors.Is(err, ErrOperatorProgressionLevel) {
		t.Fatalf("err = %v", err)
	}
}

type statsTestTx struct{}

func (statsTestTx) QueryRow(context.Context, string, ...any) tx.Row { panic("unused") }
func (statsTestTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) {
	panic("unused")
}
func (statsTestTx) Commit(context.Context) error   { return nil }
func (statsTestTx) Rollback(context.Context) error { return nil }
