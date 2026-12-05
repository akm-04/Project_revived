package lvbu

import (
	"context"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// The client's rank mail strings (translation.lua:11476-11488).
const (
	tournamentMailTitle  = "Rewards of World Tournament"
	tournamentMailBody   = "Warrior, according to your performance in World Tournament. You have fully proven your capabilities, thus, we are giving you this as a affirmation:  "
	tournamentMailSender = "Committee of World Tournament"
	// TournamentRankSourceKind is the i5 mail source of one settled rank.
	TournamentRankSourceKind = "EVENT_LVBU_RANK"
)

// SettlementMailer is the I5 settlement mail seam the child mails ranks through.
type SettlementMailer interface {
	DeliverTx(context.Context, tx.Tx, i5.SettlementMailRequest) (mail.Record, bool, error)
}

// Child is the EA-16 MINIGAME child the events settlement job calls for 1083:
// it mails the tournament rank rewards and purges the progress and record rows.
type Child struct {
	Store   Store
	Content Content
	Mail    SettlementMailer
}

// SettleMinigameTx mails ranks 1-100 of activity_lvbu_award to the players with
// a positive score, one mail per player keyed event:<occurrence>:<player>:lvbu:rank
// (I11A_EVENT_LVBU_L3_V1 section 5). A rerun finds the same source mail and
// sends nothing.
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if c.Store == nil || c.Content == nil || c.Mail == nil || t == nil || at.IsZero() {
		return d.ErrUnavailable
	}
	revision, err := c.Content.ActiveRevision(ctx, t)
	if err != nil {
		return err
	}
	catalog, err := c.Content.EventLvbuCatalogTx(ctx, t, revision)
	if err != nil {
		return err
	}
	rows, err := c.Store.LvbuLadderTx(ctx, t, occurrence.ID, d.TournamentRankLimit)
	if err != nil {
		return err
	}
	ranked, err := d.RankedAwards(catalog, rows)
	if err != nil {
		return err
	}
	for _, entry := range ranked {
		lines := rankGrantLines(entry.Award)
		if len(lines) == 0 {
			continue
		}
		key := fmt.Sprintf("event:%d:%d:lvbu:rank", occurrence.ID, int64(entry.Player))
		if _, _, err := c.Mail.DeliverTx(ctx, t, i5.SettlementMailRequest{Recipient: entry.Player, SourceKind: TournamentRankSourceKind, SourceKey: key,
			Title: tournamentMailTitle, Sender: tournamentMailSender, Body: tournamentMailBody, PolicyVersion: d.PolicyID, Lines: lines, At: at.UTC()}); err != nil {
			return err
		}
	}
	return nil
}

// PurgeMinigameTx deletes one bounded batch of 1083 progress rows and the
// records of the same settled occurrences, 15 days after settlement.
func (c Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if c.Store == nil {
		return 0, d.ErrUnavailable
	}
	records, err := c.Store.PurgeLvbuRecordsSettledTx(ctx, t, settledBefore, limit)
	if err != nil {
		return 0, err
	}
	states, err := c.Store.PurgeLvbuSettledTx(ctx, t, settledBefore, limit)
	return records + states, err
}

// PurgeBlockedTx holds the 1083 purge while a closed occurrence still has a
// pending run: the run's record and state rows are its settlement input
// (EVENT_BATTLE_BRIDGE_V1 H5).
func (c Child) PurgeBlockedTx(ctx context.Context, q tx.Queryer, cutoff time.Time) (bool, error) {
	if c.Store == nil {
		return false, d.ErrUnavailable
	}
	return c.Store.HasPendingLvbuRunsSettledBeforeTx(ctx, q, cutoff)
}

func rankGrantLines(award d.RankAward) []grant.Line {
	lines := make([]grant.Line, 0, 1+len(award.Items))
	if award.Diamond > 0 {
		lines = append(lines, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: award.Diamond})
	}
	for _, item := range award.Items {
		if item.ItemID <= 0 || item.ItemNum <= 0 {
			continue
		}
		lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: item.ItemID, Amount: item.ItemNum})
	}
	return lines
}

var (
	_ appevents.MinigameChild          = Child{}
	_ appevents.PendingBattlePurgeGate = Child{}
)
