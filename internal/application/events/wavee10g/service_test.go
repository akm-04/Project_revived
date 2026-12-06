package wavee10g

import (
	"context"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee10g"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type absentRevisionQueryer struct{}

func (absentRevisionQueryer) QueryRow(context.Context, string, ...any) tx.Row {
	return absentRevisionRow{}
}

type absentRevisionRow struct{}

func (absentRevisionRow) Scan(...any) error {
	return errors.New("unexpected scan")
}

type trapClaims struct{ t *testing.T }

func (f trapClaims) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	f.t.Fatalf("claims read on an absent content revision")
	return nil, nil
}

type trapFacts struct{ t *testing.T }

func (f trapFacts) SumFactDeltaTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	f.t.Fatalf("fact sum on an absent content revision")
	return 0, nil
}

func (f trapFacts) CountFactDaysTx(context.Context, tx.Queryer, identity.PlayerID, string, int64, time.Time, time.Time) (int64, error) {
	f.t.Fatalf("fact day count on an absent content revision")
	return 0, nil
}

type trapSpends struct{ t *testing.T }

func (f trapSpends) SpendWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	f.t.Fatalf("spend window on an absent content revision")
	return 0, nil
}

type trapGains struct{ t *testing.T }

func (f trapGains) GainWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	f.t.Fatalf("gain window on an absent content revision")
	return 0, nil
}

func (f trapGains) GainResourcesWindowTx(context.Context, tx.Queryer, identity.PlayerID, []string, time.Time, time.Time) (int64, error) {
	f.t.Fatalf("gain resource window on an absent content revision")
	return 0, nil
}

type recordingContent struct{ activeCalls int }

func (f *recordingContent) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	f.activeCalls++
	return "active-revision", nil
}

func (f *recordingContent) HeroPieceMappingsTx(context.Context, tx.Queryer, string) ([]character.HeroPieceMapping, error) {
	return nil, nil
}

// TestExactDetailsRefusesAbsentContentRevision proves X3: an occurrence whose
// definition carries no content pin refuses instead of reading ActiveRevision.
func TestExactDetailsRefusesAbsentContentRevision(t *testing.T) {
	content := &recordingContent{}
	child := Child{
		ActivityID: d.Activity1064ID,
		Claims:     trapClaims{t}, Facts: trapFacts{t}, Spends: trapSpends{t},
		Gains: trapGains{t}, Content: content,
	}
	occurrence := events.Occurrence{
		ID: 1, ActivityID: d.Activity1064ID,
		StartsAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	}
	at := occurrence.StartsAt.Add(24 * time.Hour)
	if _, err := child.ExactDetailsTx(context.Background(), absentRevisionQueryer{}, identity.PlayerID(7), occurrence, appevents.DefinitionRecord{}, at); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("err = %v, want ErrCatalogueMissing", err)
	}
	if content.activeCalls != 0 {
		t.Fatalf("ActiveRevision calls = %d, want 0", content.activeCalls)
	}
	if _, err := child.scrolls(context.Background(), absentRevisionQueryer{}, identity.PlayerID(7), "", occurrence.StartsAt, at); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("scrolls err = %v, want ErrCatalogueMissing", err)
	}
}
