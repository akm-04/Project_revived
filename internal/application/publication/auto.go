package publication

import (
	"context"
	"reflect"
	"sort"
	"strconv"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	pub "gxb.local/backend/v2/internal/domain/publication"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// AutoStore is the publication owner's write/read surface for automatic sets.
type AutoStore interface {
	Store
	ManualSetTx(context.Context, tx.Queryer, string, identity.LogicalServerID, time.Time) (pub.Set, bool, error)
	AutomaticSetTx(context.Context, tx.Queryer, string, identity.LogicalServerID, time.Time) (pub.Set, bool, error)
	HiddenActivitiesTx(context.Context, tx.Queryer, identity.LogicalServerID) ([]int64, error)
	HideActivityTx(context.Context, tx.Tx, identity.LogicalServerID, int64, time.Time) error
	ShowActivityTx(context.Context, tx.Tx, identity.LogicalServerID, int64) error
}

// NoticeOccurrence is one event the notice builder may publish.
type NoticeOccurrence struct {
	Occurrence events.Occurrence
	Name       string
	PictureURL string
	SmallURL   string
}

// OccurrenceSource reads the events owner's window without publication reading
// the events tables itself.
type OccurrenceSource interface {
	NoticeOccurrencesTx(context.Context, tx.Queryer, int64, time.Time) ([]NoticeOccurrence, error)
}

// ServerDirectory enumerates every registered logical server.
type ServerDirectory interface {
	OperatorServersTx(context.Context, tx.Queryer) ([]operator.OperatorServer, error)
}

// AutoService derives the automatic board and picture sets from event
// occurrences and merges the operator's manual entries ahead of them.
type AutoService struct {
	Store      AutoStore
	Source     OccurrenceSource
	Servers    ServerDirectory
	Runner     tx.Runner
	Operations operation.Factory
	Clock      func() time.Time
	NewUUID    func() (ids.UUID, error)
}

func (service AutoService) now() time.Time {
	if service.Clock == nil {
		return time.Now().UTC()
	}
	return service.Clock().UTC()
}

func (service AutoService) mintUUID() (ids.UUID, error) {
	if service.NewUUID == nil {
		return ids.NewUUID()
	}
	return service.NewUUID()
}

// ReconcileNotices refreshes every registered server in one transaction.
func (service AutoService) ReconcileNotices(ctx context.Context) error {
	if service.Store == nil || service.Source == nil || service.Runner.DB == nil || service.Operations.Clock == nil {
		return ErrUnavailable
	}
	current, err := service.Operations.New(policy.Set{})
	if err != nil {
		return err
	}
	_, err = service.Runner.Run(ctx, current, autoProfile(), tx.Options{Isolation: tx.ReadCommitted}, tx.RetryPolicy{MaxAttempts: 3, RetryDefiniteAbort: true}, nil, func(ctx context.Context, scope tx.Scope) error {
		return service.ReconcileNoticesTx(ctx, scope.Tx, nil, service.now())
	})
	return err
}

// ReconcileNoticesTx refreshes the named servers (0 or none means every
// registered server) in the caller's transaction.
func (service AutoService) ReconcileNoticesTx(ctx context.Context, transaction tx.Tx, servers []int64, at time.Time) error {
	if transaction == nil || at.IsZero() || service.Store == nil || service.Source == nil {
		return ErrUnavailable
	}
	targets, err := service.targets(ctx, transaction, servers)
	if err != nil {
		return err
	}
	for _, server := range targets {
		if err := service.reconcileServer(ctx, transaction, server, at.UTC()); err != nil {
			return err
		}
	}
	return nil
}

func (service AutoService) targets(ctx context.Context, transaction tx.Tx, servers []int64) ([]int64, error) {
	all := len(servers) == 0
	for _, server := range servers {
		if server == 0 {
			all = true
			break
		}
	}
	if all {
		if service.Servers == nil {
			return nil, ErrUnavailable
		}
		directory, err := service.Servers.OperatorServersTx(ctx, transaction)
		if err != nil {
			return nil, err
		}
		servers = make([]int64, 0, len(directory))
		for _, server := range directory {
			servers = append(servers, server.ServerID)
		}
	}
	seen := make(map[int64]struct{}, len(servers))
	unique := make([]int64, 0, len(servers))
	for _, server := range servers {
		if server <= 0 {
			continue
		}
		if _, duplicate := seen[server]; duplicate {
			continue
		}
		seen[server] = struct{}{}
		unique = append(unique, server)
	}
	return unique, nil
}

func (service AutoService) reconcileServer(ctx context.Context, transaction tx.Tx, server int64, at time.Time) error {
	occurrences, err := service.Source.NoticeOccurrencesTx(ctx, transaction, server, at)
	if err != nil {
		return err
	}
	hiddenRows, err := service.Store.HiddenActivitiesTx(ctx, transaction, identity.LogicalServerID(server))
	if err != nil {
		return err
	}
	hidden := make(map[int64]struct{}, len(hiddenRows))
	for _, activityID := range hiddenRows {
		hidden[activityID] = struct{}{}
	}
	for _, family := range []string{pub.Board, pub.Picture} {
		manual, found, err := service.Store.ManualSetTx(ctx, transaction, family, identity.LogicalServerID(server), at)
		if err != nil {
			return err
		}
		if found && manual.EndsAt != nil && !at.Before(*manual.EndsAt) {
			found = false
		}
		var manualItems []pub.Item
		if found {
			manualItems = manual.Items
		}
		items := buildItems(family, occurrences, hidden, manualItems, at)
		previous, found, err := service.Store.AutomaticSetTx(ctx, transaction, family, identity.LogicalServerID(server), at)
		if err != nil {
			return err
		}
		if found && reflect.DeepEqual(previous.Items, items) {
			continue
		}
		setID, err := service.mintUUID()
		if err != nil {
			return err
		}
		set := pub.Set{
			ID: setID, Family: family, ServerID: int32(server),
			StartsAt: at.UTC().Truncate(time.Microsecond),
			Items:    items, Source: pub.SourceAutomatic,
		}
		canonical, digest, err := set.Canonical()
		if err != nil {
			return err
		}
		if err := service.Store.InstallTx(ctx, transaction, canonical, digest); err != nil {
			return err
		}
	}
	return nil
}

func buildItems(family string, occurrences []NoticeOccurrence, hidden map[int64]struct{}, manual []pub.Item, at time.Time) []pub.Item {
	items := make([]pub.Item, 0, len(manual)+len(occurrences))
	boardIDs := make(map[int64]struct{}, len(manual))
	maximumWeight := 0.0
	for _, source := range manual {
		item := source
		item.Source = pub.SourceManual
		item.ActivityID = 0
		items = append(items, item)
		if item.Board != nil {
			boardIDs[item.Board.ID] = struct{}{}
		}
		if item.Picture != nil && item.Picture.Weight > maximumWeight {
			maximumWeight = item.Picture.Weight
		}
	}
	sequence := 0
	for _, candidate := range selectNotices(occurrences, at) {
		activityID := candidate.Occurrence.ActivityID
		if activityID <= 0 {
			continue
		}
		if _, skipped := hidden[activityID]; skipped {
			continue
		}
		phase := candidate.Occurrence.State(at)
		switch family {
		case pub.Board:
			// The Activities board announces the next seven days as well as
			// what a player can join now (T0080 build step 1).
			if phase != events.PhaseRunning && phase != events.PhaseScheduled && phase != events.PhaseClaimWindow {
				continue
			}
			if phase == events.PhaseScheduled && candidate.Occurrence.StartsAt.After(at.Add(boardNoticeHorizon)) {
				continue
			}
			if _, taken := boardIDs[activityID]; taken {
				continue
			}
			boardIDs[activityID] = struct{}{}
			items = append(items, pub.Item{Board: &pub.BoardItem{
				ID:        activityID,
				Title:     activityName(candidate, activityID),
				StartDate: candidate.Occurrence.StartsAt.UTC().Format("2006-01-02"),
				ImageURL:  candidate.PictureURL,
			}, Source: pub.SourceAutomatic, ActivityID: activityID})
		case pub.Picture:
			// The lobby picture announces only a reachable event; the claim
			// window still offers the activity UI (Active).
			if !candidate.Occurrence.Active(at) || candidate.PictureURL == "" {
				continue
			}
			sequence++
			small := candidate.SmallURL
			if small == "" {
				small = candidate.PictureURL
			}
			items = append(items, pub.Item{Picture: &pub.PictureItem{
				Weight: maximumWeight + float64(sequence), Pic: candidate.PictureURL, SmallPic: small,
			}, Source: pub.SourceAutomatic, ActivityID: activityID})
		}
	}
	return items
}

// boardNoticeHorizon is the lead's seven-day announcement window for the
// Activities board; a scheduled occurrence past it is not listed yet.
const boardNoticeHorizon = 7 * 24 * time.Hour

// selectNotices keeps one occurrence per activity: the live one first, else the
// nearest scheduled one. A stable activity order keeps a recompute idempotent.
func selectNotices(occurrences []NoticeOccurrence, at time.Time) []NoticeOccurrence {
	chosen := make(map[int64]NoticeOccurrence, len(occurrences))
	ids := make([]int64, 0, len(occurrences))
	for _, candidate := range occurrences {
		activityID := candidate.Occurrence.ActivityID
		if activityID <= 0 {
			continue
		}
		existing, found := chosen[activityID]
		if !found {
			chosen[activityID] = candidate
			ids = append(ids, activityID)
			continue
		}
		if preferNotice(candidate, existing, at) {
			chosen[activityID] = candidate
		}
	}
	sort.Slice(ids, func(left, right int) bool { return ids[left] < ids[right] })
	out := make([]NoticeOccurrence, 0, len(ids))
	for _, activityID := range ids {
		out = append(out, chosen[activityID])
	}
	return out
}

func preferNotice(candidate, existing NoticeOccurrence, at time.Time) bool {
	candidateRank := noticeRank(candidate.Occurrence, at)
	existingRank := noticeRank(existing.Occurrence, at)
	if candidateRank != existingRank {
		return candidateRank > existingRank
	}
	if candidateRank == 2 {
		return candidate.Occurrence.StartsAt.After(existing.Occurrence.StartsAt)
	}
	return candidate.Occurrence.StartsAt.Before(existing.Occurrence.StartsAt)
}

// noticeRank puts a live occurrence above a scheduled one above an ended,
// cancelled or archived one, so a stale row never hides a current event.
func noticeRank(occurrence events.Occurrence, at time.Time) int {
	phase := occurrence.State(at)
	if phase == events.PhaseRunning || phase == events.PhaseClaimWindow {
		return 2
	}
	if phase == events.PhaseScheduled {
		return 1
	}
	return 0
}

func activityName(candidate NoticeOccurrence, activityID int64) string {
	if candidate.Name != "" {
		return candidate.Name
	}
	return "Activity " + strconv.FormatInt(activityID, 10)
}

func autoProfile() tx.Profile {
	return tx.Profile{Name: "publication-notices", AcquireTimeout: 2 * time.Second, LockTimeout: 2 * time.Second, StatementTimeout: 5 * time.Second, TransactionTimeout: 10 * time.Second, CleanupTimeout: 2 * time.Second, ReconcileTimeout: 5 * time.Second, OperationTimeout: 20 * time.Second}
}
