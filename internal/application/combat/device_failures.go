package combat

import (
	"container/list"
	"sync"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/clock"
)

// CLIENT_BATTLE_ROUTE_V3 ruling 6 bounds.
const (
	// ClientBattleDeviceFailureStreak is the number of consecutive DECLINED
	// or EXPIRED jobs that marks a device failing.
	ClientBattleDeviceFailureStreak = 3
	// ClientBattleDeviceFailureWindow is how long the mark keeps the device
	// on the SERVER route.
	ClientBattleDeviceFailureWindow = time.Hour
	// ClientBattleDeviceFailureCapacity bounds the process-local cache.
	ClientBattleDeviceFailureCapacity = 1024
)

// DeviceFailureCache remembers, in process memory only, which devices have
// declined or expired three jobs in a row (CLIENT_BATTLE_ROUTE_V3 ruling 6).
// It is not durable and carries no gameplay authority: a restart forgets every
// mark, and a mark only selects the SERVER route.
type DeviceFailureCache struct {
	mutex    sync.Mutex
	clock    clock.Clock
	capacity int
	entries  map[string]*deviceFailureEntry
	order    *list.List
}

type deviceFailureEntry struct {
	deviceID     string
	streak       int
	failingUntil time.Time
	element      *list.Element
}

// DeviceFailureSnapshot is the process-local ruling-6 view a status read
// prints. It resets on every process start and is never stored.
type DeviceFailureSnapshot struct {
	ProcessLocal bool `json:"process_local"`
	Failing      int  `json:"failing"`
	Size         int  `json:"size"`
	Capacity     int  `json:"capacity"`
}

// NewDeviceFailureCache starts one process's empty cache for the given clock.
// A nil clock falls back to the system clock.
func NewDeviceFailureCache(now clock.Clock) *DeviceFailureCache {
	return newDeviceFailureCache(now, ClientBattleDeviceFailureCapacity)
}

func newDeviceFailureCache(now clock.Clock, capacity int) *DeviceFailureCache {
	if now == nil {
		now = clock.System{}
	}
	if capacity < 1 {
		capacity = ClientBattleDeviceFailureCapacity
	}
	return &DeviceFailureCache{
		clock:    now,
		capacity: capacity,
		entries:  make(map[string]*deviceFailureEntry, capacity),
		order:    list.New(),
	}
}

// Observe records one finished job state for a device. DECLINED and EXPIRED
// grow the consecutive streak; reaching the third marks the device failing for
// one hour from that observation. UPLOADED resets the streak but does not clear
// an existing mark, which is time-bound. ISSUED and an empty device id change
// nothing. The most recent observation moves the device to the front of the
// eviction order.
func (cache *DeviceFailureCache) Observe(deviceID string, state d.ClientJobState) {
	if cache == nil || deviceID == "" {
		return
	}
	if state != d.ClientJobUploaded && state != d.ClientJobDeclined && state != d.ClientJobExpired {
		return
	}
	now := cache.clock.Now().UTC()
	cache.mutex.Lock()
	defer cache.mutex.Unlock()

	entry := cache.entries[deviceID]
	if entry == nil {
		if state == d.ClientJobUploaded {
			return
		}
		entry = &deviceFailureEntry{deviceID: deviceID}
		cache.entries[deviceID] = entry
		entry.element = cache.order.PushFront(entry)
		cache.evictOverflowLocked()
	} else {
		cache.order.MoveToFront(entry.element)
	}
	if !entry.failingUntil.IsZero() && !now.Before(entry.failingUntil) {
		entry.failingUntil = time.Time{}
	}
	switch state {
	case d.ClientJobUploaded:
		entry.streak = 0
	case d.ClientJobDeclined, d.ClientJobExpired:
		if entry.failing(now) {
			return
		}
		entry.streak++
		if entry.streak >= ClientBattleDeviceFailureStreak {
			entry.failingUntil = now.Add(ClientBattleDeviceFailureWindow)
			entry.streak = 0
		}
	}
}

// Failing reports whether the device is marked failing now. Reading does not
// change the eviction order; the order tracks observations, not lookups.
func (cache *DeviceFailureCache) Failing(deviceID string) bool {
	if cache == nil || deviceID == "" {
		return false
	}
	now := cache.clock.Now().UTC()
	cache.mutex.Lock()
	defer cache.mutex.Unlock()
	entry := cache.entries[deviceID]
	return entry != nil && entry.failing(now)
}

// Snapshot counts the currently failing devices and the tracked size. The
// answer is labelled process-local because ruling 6 stores no mark.
func (cache *DeviceFailureCache) Snapshot() DeviceFailureSnapshot {
	if cache == nil {
		return DeviceFailureSnapshot{ProcessLocal: true}
	}
	now := cache.clock.Now().UTC()
	cache.mutex.Lock()
	defer cache.mutex.Unlock()
	snapshot := DeviceFailureSnapshot{ProcessLocal: true, Size: len(cache.entries), Capacity: cache.capacity}
	for _, entry := range cache.entries {
		if entry.failing(now) {
			snapshot.Failing++
		}
	}
	return snapshot
}

func (entry *deviceFailureEntry) failing(now time.Time) bool {
	return !entry.failingUntil.IsZero() && now.Before(entry.failingUntil)
}

func (cache *DeviceFailureCache) evictOverflowLocked() {
	for len(cache.entries) > cache.capacity {
		oldest := cache.order.Back()
		if oldest == nil {
			return
		}
		entry := oldest.Value.(*deviceFailureEntry)
		cache.order.Remove(oldest)
		delete(cache.entries, entry.deviceID)
	}
}
