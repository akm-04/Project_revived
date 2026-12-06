package events

import (
	"context"
	"math"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"gxb.local/backend/v2/internal/application/activitydirectory"
	"gxb.local/backend/v2/internal/domain/activity"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// permanentEndTime is the int32-safe far future a permanent occurrence reports
// so neither stock drop rule fires (EA-1 amendment 3).
const permanentEndTime int64 = math.MaxInt32

// ActivityProvider projects one events activity into the I6B directory. It is
// present only while the server has a RUNNING or CLAIM_WINDOW occurrence, and
// reads the occurrence and the player's claims through the caller's snapshot.
type ActivityProvider struct {
	Store         Store
	TableID       int64
	Queryer       tx.Queryer
	DisplayUnsafe DisplayUnsafeActivities
	Modules       Modules
	memo          *occurrenceMemo
}

// ActivityDetailBuilder builds the stock MID 229 details object of one activity
// from an indexed read. It must not insert or advance shared state.
type ActivityDetailBuilder interface {
	DetailsTx(context.Context, tx.Queryer, identity.PlayerID, events.Occurrence, time.Time) (map[string]any, error)
}

// ExactActivityDetailBuilder is the optional details builder that also has to
// see the occurrence's exact pinned definition revision and content pin.
type ExactActivityDetailBuilder interface {
	ExactDetailsTx(context.Context, tx.Queryer, identity.PlayerID, events.Occurrence, DefinitionRecord, time.Time) (map[string]any, error)
}

// ExactAnyActivityDetailBuilder is the optional details builder for a window
// whose MID 229 details is not a JSON object (1031 answers an array). The
// directory checks it before the map-returning builders.
type ExactAnyActivityDetailBuilder interface {
	ExactAnyDetailsTx(context.Context, tx.Queryer, identity.PlayerID, events.Occurrence, DefinitionRecord, time.Time) (any, error)
}

// occurrenceMemoLimit bounds the recent (queryer, server, decision time) keys a
// registration set remembers; one entry per MID 229 list collapses its 233
// provider reads into one occurrence query (login path).
const occurrenceMemoLimit = 8

type occurrenceKey struct {
	queryer tx.Queryer
	server  int64
	at      time.Time
}

// occurrenceMemo serves one server's active occurrences to every provider of an
// activity list. It is shared by all providers of one registration set.
type occurrenceMemo struct {
	mutex  sync.Mutex
	order  []occurrenceKey
	cached map[occurrenceKey][]events.Occurrence
}

func newOccurrenceMemo() *occurrenceMemo {
	return &occurrenceMemo{cached: make(map[occurrenceKey][]events.Occurrence)}
}

func (m *occurrenceMemo) activeAt(ctx context.Context, store Store, queryer tx.Queryer, server int64, at time.Time) ([]events.Occurrence, error) {
	if !memoizableQueryer(queryer) {
		return store.ActiveOccurrencesTx(ctx, queryer, server, at)
	}
	key := occurrenceKey{queryer: queryer, server: server, at: at}
	m.mutex.Lock()
	cached, hit := m.cached[key]
	m.mutex.Unlock()
	if hit {
		return cached, nil
	}
	occurrences, err := store.ActiveOccurrencesTx(ctx, queryer, server, at)
	if err != nil {
		return nil, err
	}
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if cached, hit := m.cached[key]; hit {
		return cached, nil
	}
	if len(m.order) >= occurrenceMemoLimit {
		delete(m.cached, m.order[0])
		m.order = m.order[1:]
	}
	m.cached[key] = occurrences
	m.order = append(m.order, key)
	return occurrences, nil
}

// memoizableQueryer rejects a queryer whose dynamic type cannot key a map; such
// a caller reads without memoization instead of panicking on insert.
func memoizableQueryer(queryer tx.Queryer) bool {
	if queryer == nil {
		return false
	}
	return reflect.TypeOf(queryer).Comparable()
}

// ActivityRegistrations is one registration per activity id the events owner
// serves. The caller passes the client activity ids that no other owner already
// registers; the I6B registry refuses a duplicate table id (registry.go:34).
func ActivityRegistrations(store Store, queryer tx.Queryer, displayUnsafe DisplayUnsafeActivities, modules Modules, activityIDs []int64) []activitydirectory.Registration {
	memo := newOccurrenceMemo()
	out := make([]activitydirectory.Registration, 0, len(activityIDs))
	for _, activityID := range activityIDs {
		id := strconv.FormatInt(activityID, 10)
		out = append(out, activitydirectory.Registration{
			Name: "events-" + id, TableID: activityID,
			RuntimeCapability: "activity.events." + id,
			Provider:          ActivityProvider{Store: store, TableID: activityID, Queryer: queryer, DisplayUnsafe: displayUnsafe, Modules: modules, memo: memo},
		})
	}
	return out
}

func (p ActivityProvider) Project(c context.Context, pc activitydirectory.ProjectionContext) (activity.Projection, bool, error) {
	queryer := p.Queryer
	if carried, ok := activitydirectory.QueryerValue(c); ok {
		if scoped, isQueryer := carried.(tx.Queryer); isQueryer {
			queryer = scoped
		}
	}
	if p.Store == nil || queryer == nil {
		return activity.Projection{}, false, ErrUnavailable
	}
	activityID := p.activityID()
	if p.Modules.compiledDisabled(activityID) {
		return activity.Projection{}, false, nil
	}
	occurrences, err := p.activeOccurrences(c, queryer, int64(pc.Actor.LogicalServerID), pc.DecisionAt)
	if err != nil {
		return activity.Projection{}, false, err
	}
	occurrence := occurrenceOf(occurrences, activityID)
	if occurrence == nil {
		return activity.Projection{}, false, nil
	}
	definition, err := p.Store.DefinitionTx(c, queryer, occurrence.ActivityID, occurrence.DefinitionRevision)
	if err != nil {
		return activity.Projection{}, false, err
	}
	if definition == nil {
		return activity.Projection{}, false, ErrUnavailable
	}
	if expected, served := p.Modules.Served(activityID); served {
		if definition.Body.Archetype != expected {
			return activity.Projection{}, false, nil
		}
	} else {
		if definition.Body.Archetype != events.ArchetypeDisplay {
			return activity.Projection{}, false, nil
		}
		// A row stored before the deploy guard (T0015) can still name a lobby-read
		// id, and a DISPLAY has no claims, so an ended occurrence must not stay
		// listed through its claim window.
		if _, unsafe := p.DisplayUnsafe[activityID]; unsafe {
			return activity.Projection{}, false, nil
		}
		if occurrence.EndsAt != nil && !pc.DecisionAt.Before(*occurrence.EndsAt) {
			return activity.Projection{}, false, nil
		}
	}
	start := occurrence.StartsAt.Unix()
	end := permanentEndTime
	if occurrence.EndsAt != nil {
		end = occurrence.EndsAt.Unix()
	}
	var details any = map[string]any{}
	if activityID == 1071 {
		claims, err := p.Store.ClaimsForPlayerTx(c, queryer, int64(pc.Actor.PlayerID), occurrence.ID, MaxClaimsLimit)
		if err != nil {
			return activity.Projection{}, false, err
		}
		details = map[string]any{
			"is_awards":  awardFlags(definition.Body, claims),
			"start_time": start,
			"end_time":   end,
		}
	}
	if builder := p.Modules.Details(activityID); builder != nil {
		var built any
		switch exact := builder.(type) {
		case ExactAnyActivityDetailBuilder:
			exactDefinition, err := ExactDefinitionTx(c, queryer, p.Store, p.Modules, occurrence.ActivityID, occurrence.DefinitionRevision)
			if err != nil {
				return activity.Projection{}, false, err
			}
			built, err = exact.ExactAnyDetailsTx(c, queryer, pc.Actor.PlayerID, *occurrence, *exactDefinition, pc.DecisionAt)
			if err != nil {
				return activity.Projection{}, false, err
			}
		case ExactActivityDetailBuilder:
			exactDefinition, err := ExactDefinitionTx(c, queryer, p.Store, p.Modules, occurrence.ActivityID, occurrence.DefinitionRevision)
			if err != nil {
				return activity.Projection{}, false, err
			}
			built, err = exact.ExactDetailsTx(c, queryer, pc.Actor.PlayerID, *occurrence, *exactDefinition, pc.DecisionAt)
			if err != nil {
				return activity.Projection{}, false, err
			}
		default:
			built, err = builder.DetailsTx(c, queryer, pc.Actor.PlayerID, *occurrence, pc.DecisionAt)
			if err != nil {
				return activity.Projection{}, false, err
			}
		}
		details = built
	}
	return activity.Projection{TableID: activityID, IsOpen: 1, StartTime: start, EndTime: end, Days: definition.Body.DefaultDays, Details: details}, true, nil
}

func (p ActivityProvider) activeOccurrences(c context.Context, queryer tx.Queryer, server int64, at time.Time) ([]events.Occurrence, error) {
	if p.memo == nil {
		return p.Store.ActiveOccurrencesTx(c, queryer, server, at)
	}
	return p.memo.activeAt(c, p.Store, queryer, server, at)
}

func occurrenceOf(occurrences []events.Occurrence, activityID int64) *events.Occurrence {
	for index := range occurrences {
		if occurrences[index].ActivityID == activityID {
			return &occurrences[index]
		}
	}
	return nil
}

// activityID is the registration's table id; the provider is constructed per
// registration, so the store lookup above is the only mutable input.
func (p ActivityProvider) activityID() int64 { return p.TableID }

// awardFlags builds the pipe string the 1071 window indexes by tier row id:
// "0" is claimable, "1" claimed (Activity1071.lua:138,153-158). Positions come
// from the definition's tier ids, so a sparse or high id keeps its slot.
func awardFlags(definition events.Definition, claims []Claim) string {
	tierIDs := make(map[int64]struct{}, len(definition.Tiers))
	maximum := int64(0)
	for _, tier := range definition.Tiers {
		tierIDs[tier.ID] = struct{}{}
		if tier.ID > maximum {
			maximum = tier.ID
		}
	}
	if maximum == 0 {
		maximum = 1
	}
	claimed := make(map[int64]struct{}, len(claims))
	for _, claim := range claims {
		if _, isTier := tierIDs[claim.Tier]; isTier {
			claimed[claim.Tier] = struct{}{}
		}
	}
	flags := make([]string, maximum)
	for id := int64(1); id <= maximum; id++ {
		flags[id-1] = "0"
		if _, isClaimed := claimed[id]; isClaimed {
			flags[id-1] = "1"
		}
	}
	return strings.Join(flags, "|")
}

// compile-time guard that the provider satisfies the directory interface.
var _ activitydirectory.Provider = ActivityProvider{}
