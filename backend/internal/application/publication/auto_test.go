package publication

import (
	"context"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	pub "gxb.local/backend/v2/internal/domain/publication"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeAutoStore struct {
	fakePublicationStore
	manual    map[string]pub.Set
	automatic map[string]pub.Set
	hidden    []int64
}

func (fake *fakeAutoStore) ManualSetTx(_ context.Context, _ tx.Queryer, family string, _ identity.LogicalServerID, _ time.Time) (pub.Set, bool, error) {
	set, found := fake.manual[family]
	return set, found, nil
}

func (fake *fakeAutoStore) AutomaticSetTx(_ context.Context, _ tx.Queryer, family string, _ identity.LogicalServerID, _ time.Time) (pub.Set, bool, error) {
	set, found := fake.automatic[family]
	return set, found, nil
}

func (fake *fakeAutoStore) HiddenActivitiesTx(context.Context, tx.Queryer, identity.LogicalServerID) ([]int64, error) {
	return fake.hidden, nil
}

func (fake *fakeAutoStore) HideActivityTx(_ context.Context, _ tx.Tx, _ identity.LogicalServerID, activityID int64, _ time.Time) error {
	fake.hidden = append(fake.hidden, activityID)
	return nil
}

func (fake *fakeAutoStore) ShowActivityTx(_ context.Context, _ tx.Tx, _ identity.LogicalServerID, activityID int64) error {
	kept := fake.hidden[:0]
	for _, hidden := range fake.hidden {
		if hidden != activityID {
			kept = append(kept, hidden)
		}
	}
	fake.hidden = kept
	return nil
}

func (fake *fakeAutoStore) InstallTx(ctx context.Context, transaction tx.Tx, set pub.Set, digest string) error {
	if set.Source == pub.SourceAutomatic {
		if fake.automatic == nil {
			fake.automatic = map[string]pub.Set{}
		}
		fake.automatic[set.Family] = set
	}
	return fake.fakePublicationStore.InstallTx(ctx, transaction, set, digest)
}

type staticOccurrences []NoticeOccurrence

func (source staticOccurrences) NoticeOccurrencesTx(context.Context, tx.Queryer, int64, time.Time) ([]NoticeOccurrence, error) {
	return source, nil
}

func noticeOccurrence(activityID int64, startsAt time.Time, endsAt *time.Time, picture string) NoticeOccurrence {
	return NoticeOccurrence{
		Occurrence: events.Occurrence{ActivityID: activityID, StartsAt: startsAt, EndsAt: endsAt},
		Name:       "Activity",
		PictureURL: picture,
		SmallURL:   picture,
	}
}

func automaticService(store *fakeAutoStore, source OccurrenceSource) AutoService {
	next := 0
	return AutoService{
		Store:  store,
		Source: source,
		NewUUID: func() (ids.UUID, error) {
			next++
			return ids.UUID{byte(next)}, nil
		},
	}
}

func TestReconcileMergesManualEntriesAheadOfAutomaticOnes(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	endsAt := now.Add(48 * time.Hour)
	store := &fakeAutoStore{manual: map[string]pub.Set{
		pub.Board: {ID: ids.UUID{9}, Family: pub.Board, ServerID: 7, StartsAt: now.Add(-time.Hour), Items: []pub.Item{
			{Board: &pub.BoardItem{ID: 2001, Title: "Operator entry", StartDate: "2026-12-06"}},
		}},
		pub.Picture: {ID: ids.UUID{8}, Family: pub.Picture, ServerID: 7, StartsAt: now.Add(-time.Hour), Items: []pub.Item{
			{Picture: &pub.PictureItem{Weight: 5, Pic: "http://example.test/operator.png", SmallPic: "http://example.test/operator.png"}},
		}},
	}}
	source := staticOccurrences{
		noticeOccurrence(1200, now.Add(-time.Hour), &endsAt, "http://example.test/1200.png"),
		noticeOccurrence(1300, now.Add(24*time.Hour), nil, "http://example.test/1300.png"),
	}
	service := automaticService(store, source)

	if err := service.ReconcileNoticesTx(context.Background(), publicationTx{}, []int64{7}, now); err != nil {
		t.Fatal(err)
	}

	board := store.automatic[pub.Board]
	if len(board.Items) != 3 {
		t.Fatalf("board items = %d, want the manual entry plus two events", len(board.Items))
	}
	if board.Items[0].Source != pub.SourceManual || board.Items[0].Board.ID != 2001 {
		t.Fatalf("first board item must be the manual entry: %+v", board.Items[0])
	}
	if board.Items[1].Source != pub.SourceAutomatic || board.Items[1].ActivityID != 1200 {
		t.Fatalf("running event must follow the manual entry: %+v", board.Items[1])
	}
	if board.Source != pub.SourceAutomatic || board.ServerID != 7 {
		t.Fatalf("automatic board set = %+v", board)
	}
	picture := store.automatic[pub.Picture]
	if len(picture.Items) != 2 {
		t.Fatalf("picture items = %d, want the manual picture plus the running event", len(picture.Items))
	}
	if picture.Items[0].Picture.Weight != 5 {
		t.Fatalf("a manual picture keeps its weight: %+v", picture.Items[0].Picture)
	}
	if picture.Items[1].Picture.Weight <= 5 {
		t.Fatalf("an automatic picture follows the manual weight: %+v", picture.Items[1].Picture)
	}
}

func TestReconcileSkipsHiddenAndUnchangedSets(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	endsAt := now.Add(48 * time.Hour)
	store := &fakeAutoStore{hidden: []int64{1200}}
	source := staticOccurrences{
		noticeOccurrence(1200, now.Add(-time.Hour), &endsAt, "http://example.test/1200.png"),
		noticeOccurrence(1300, now.Add(-time.Hour), &endsAt, "http://example.test/1300.png"),
	}
	service := automaticService(store, source)
	if err := service.ReconcileNoticesTx(context.Background(), publicationTx{}, []int64{7}, now); err != nil {
		t.Fatal(err)
	}
	board := store.automatic[pub.Board]
	if len(board.Items) != 1 || board.Items[0].ActivityID != 1300 {
		t.Fatalf("a hidden activity must not be published: %+v", board.Items)
	}
	picture := store.automatic[pub.Picture]
	if len(picture.Items) != 1 || picture.Items[0].ActivityID != 1300 {
		t.Fatalf("a hidden activity must not be pictured: %+v", picture.Items)
	}

	installs := len(store.installed)
	if err := service.ReconcileNoticesTx(context.Background(), publicationTx{}, []int64{7}, now.Add(minute)); err != nil {
		t.Fatal(err)
	}
	if len(store.installed) != installs {
		t.Fatalf("an unchanged window must not install another revision, installed %d -> %d", installs, len(store.installed))
	}
}

const minute = time.Minute

func TestSelectNoticesPrefersTheLiveOccurrence(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	endsAt := now.Add(time.Hour)
	archivedAt := now.Add(-48 * time.Hour)
	archivedEnd := now.Add(-47 * time.Hour)
	archived := noticeOccurrence(1400, archivedAt, &archivedEnd, "")
	archived.Occurrence.SettledAt = &archivedAt
	occurrences := []NoticeOccurrence{
		noticeOccurrence(1200, now.Add(-time.Hour), &endsAt, ""),
		noticeOccurrence(1200, now.Add(24*time.Hour), nil, ""),
		noticeOccurrence(1300, now.Add(48*time.Hour), nil, ""),
		noticeOccurrence(1300, now.Add(72*time.Hour), nil, ""),
		archived,
		noticeOccurrence(1400, now.Add(96*time.Hour), nil, ""),
	}
	chosen := selectNotices(occurrences, now)
	if len(chosen) != 3 {
		t.Fatalf("one notice per activity, got %d", len(chosen))
	}
	if !chosen[0].Occurrence.StartsAt.Equal(now.Add(-time.Hour)) {
		t.Fatalf("the running occurrence must win: %s", chosen[0].Occurrence.StartsAt)
	}
	if !chosen[1].Occurrence.StartsAt.Equal(now.Add(48 * time.Hour)) {
		t.Fatalf("the nearest scheduled occurrence must win: %s", chosen[1].Occurrence.StartsAt)
	}
	if !chosen[2].Occurrence.StartsAt.Equal(now.Add(96 * time.Hour)) {
		t.Fatalf("a scheduled occurrence beats an archived one: %s", chosen[2].Occurrence.StartsAt)
	}
}

func TestOverrideHidesAndShowsThroughTheStore(t *testing.T) {
	store := &fakeAutoStore{}
	commands := OperatorCommands{Store: store}
	payload := []byte(`{"server_id":7,"activity_id":1200}`)
	if _, err := commands.hide(context.Background(), publicationTx{}, payload); err != nil {
		t.Fatal(err)
	}
	if len(store.hidden) != 1 || store.hidden[0] != 1200 {
		t.Fatalf("hidden = %v", store.hidden)
	}
	if _, err := commands.show(context.Background(), publicationTx{}, payload); err != nil {
		t.Fatal(err)
	}
	if len(store.hidden) != 0 {
		t.Fatalf("hidden = %v after show", store.hidden)
	}
}

func TestBoardListsScheduledEventsOnlyInsideSevenDays(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	endsAt := now.Add(48 * time.Hour)
	source := staticOccurrences{
		noticeOccurrence(1200, now.Add(-time.Hour), &endsAt, "http://example.test/1200.png"),
		noticeOccurrence(1300, now.Add(8*24*time.Hour), nil, "http://example.test/1300.png"),
		noticeOccurrence(1400, now.Add(6*24*time.Hour), nil, "http://example.test/1400.png"),
	}
	store := &fakeAutoStore{}
	service := automaticService(store, source)
	if err := service.ReconcileNoticesTx(context.Background(), publicationTx{}, []int64{7}, now); err != nil {
		t.Fatal(err)
	}
	board := store.automatic[pub.Board]
	listed := make(map[int64]bool, len(board.Items))
	for _, item := range board.Items {
		listed[item.ActivityID] = true
	}
	if !listed[1200] || !listed[1400] || listed[1300] {
		t.Fatalf("board must announce only the next seven days: %+v", board.Items)
	}
}
