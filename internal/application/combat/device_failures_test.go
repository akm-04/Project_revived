package combat

import (
	"sync"
	"testing"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
)

type steppingClock struct {
	mutex sync.Mutex
	now   time.Time
}

func (stepping *steppingClock) Now() time.Time {
	stepping.mutex.Lock()
	defer stepping.mutex.Unlock()
	return stepping.now
}

func (stepping *steppingClock) Advance(delta time.Duration) {
	stepping.mutex.Lock()
	defer stepping.mutex.Unlock()
	stepping.now = stepping.now.Add(delta)
}

var deviceFailureBase = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func TestDeviceFailureCacheMarksAfterThreeConsecutiveFailures(t *testing.T) {
	now := &steppingClock{now: deviceFailureBase}
	cache := NewDeviceFailureCache(now)

	cache.Observe("device-a", d.ClientJobDeclined)
	cache.Observe("device-a", d.ClientJobExpired)
	if cache.Failing("device-a") {
		t.Fatal("two consecutive failures marked the device failing")
	}
	cache.Observe("device-a", d.ClientJobDeclined)
	if !cache.Failing("device-a") {
		t.Fatal("three consecutive failures did not mark the device failing")
	}
	snapshot := cache.Snapshot()
	if !snapshot.ProcessLocal || snapshot.Failing != 1 || snapshot.Size != 1 || snapshot.Capacity != ClientBattleDeviceFailureCapacity {
		t.Fatalf("snapshot = %+v, want one local failing device of %d", snapshot, ClientBattleDeviceFailureCapacity)
	}
	if ClientBattleDeviceFailureCapacity != 1024 {
		t.Fatalf("capacity = %d, want 1024", ClientBattleDeviceFailureCapacity)
	}
}

func TestDeviceFailureCacheUploadResetsTheStreak(t *testing.T) {
	now := &steppingClock{now: deviceFailureBase}
	cache := NewDeviceFailureCache(now)

	cache.Observe("device-a", d.ClientJobDeclined)
	cache.Observe("device-a", d.ClientJobDeclined)
	cache.Observe("device-a", d.ClientJobUploaded)
	cache.Observe("device-a", d.ClientJobDeclined)
	cache.Observe("device-a", d.ClientJobDeclined)
	if cache.Failing("device-a") {
		t.Fatal("an upload did not reset the consecutive streak")
	}
	cache.Observe("device-a", d.ClientJobDeclined)
	if !cache.Failing("device-a") {
		t.Fatal("three failures after the reset did not mark the device failing")
	}
}

func TestDeviceFailureCacheUploadDoesNotClearATimeBoundMark(t *testing.T) {
	now := &steppingClock{now: deviceFailureBase}
	cache := NewDeviceFailureCache(now)

	cache.Observe("device-a", d.ClientJobDeclined)
	cache.Observe("device-a", d.ClientJobDeclined)
	cache.Observe("device-a", d.ClientJobDeclined)
	cache.Observe("device-a", d.ClientJobUploaded)
	if !cache.Failing("device-a") {
		t.Fatal("an upload cleared a mark that ruling 6 bounds by time")
	}
	now.Advance(ClientBattleDeviceFailureWindow)
	if cache.Failing("device-a") {
		t.Fatal("the mark outlived its one-hour window")
	}
}

func TestDeviceFailureCacheExpiresAtExactlyOneHour(t *testing.T) {
	now := &steppingClock{now: deviceFailureBase}
	cache := NewDeviceFailureCache(now)

	cache.Observe("device-a", d.ClientJobDeclined)
	cache.Observe("device-a", d.ClientJobDeclined)
	cache.Observe("device-a", d.ClientJobDeclined)
	now.Advance(ClientBattleDeviceFailureWindow - time.Nanosecond)
	if !cache.Failing("device-a") {
		t.Fatal("the mark expired before one hour")
	}
	now.Advance(time.Nanosecond)
	if cache.Failing("device-a") {
		t.Fatal("the mark was still failing at exactly one hour")
	}
	cache.Observe("device-a", d.ClientJobDeclined)
	if cache.Failing("device-a") {
		t.Fatal("one failure after expiry immediately re-marked the device")
	}
	cache.Observe("device-a", d.ClientJobDeclined)
	cache.Observe("device-a", d.ClientJobDeclined)
	if !cache.Failing("device-a") {
		t.Fatal("three failures after expiry did not mark the device again")
	}
}

func TestDeviceFailureCacheEvictsTheLeastRecentlyObservedDevice(t *testing.T) {
	now := &steppingClock{now: deviceFailureBase}
	cache := newDeviceFailureCache(now, 2)

	for index := 0; index < ClientBattleDeviceFailureStreak; index++ {
		cache.Observe("device-a", d.ClientJobDeclined)
		cache.Observe("device-b", d.ClientJobExpired)
	}
	cache.Observe("device-a", d.ClientJobDeclined)
	cache.Observe("device-c", d.ClientJobDeclined)

	if !cache.Failing("device-a") {
		t.Fatal("the recently observed device was evicted")
	}
	if cache.Failing("device-b") {
		t.Fatal("the least recently observed device kept its mark")
	}
	snapshot := cache.Snapshot()
	if snapshot.Size != 2 || snapshot.Capacity != 2 {
		t.Fatalf("snapshot = %+v, want size 2 of capacity 2", snapshot)
	}
}

func TestDeviceFailureCacheReadsDoNotRefreshTheEvictionOrder(t *testing.T) {
	now := &steppingClock{now: deviceFailureBase}
	cache := newDeviceFailureCache(now, 2)

	for index := 0; index < ClientBattleDeviceFailureStreak; index++ {
		cache.Observe("device-a", d.ClientJobDeclined)
		cache.Observe("device-b", d.ClientJobDeclined)
	}
	if !cache.Failing("device-a") {
		t.Fatal("fixture did not mark device-a failing")
	}
	cache.Observe("device-c", d.ClientJobDeclined)

	if cache.Failing("device-a") {
		t.Fatal("a read refreshed the eviction order")
	}
	if !cache.Failing("device-b") {
		t.Fatal("device-b was evicted instead of device-a")
	}
}

func TestDeviceFailureCacheIgnoresEmptyDevicesAndIssuedJobs(t *testing.T) {
	now := &steppingClock{now: deviceFailureBase}
	cache := NewDeviceFailureCache(now)

	cache.Observe("", d.ClientJobDeclined)
	cache.Observe("", d.ClientJobExpired)
	cache.Observe("", d.ClientJobDeclined)
	cache.Observe("device-a", d.ClientJobIssued)
	if cache.Failing("") || cache.Failing("device-a") {
		t.Fatal("an empty device id or an ISSUED job marked a device")
	}
	if snapshot := cache.Snapshot(); snapshot.Size != 0 || snapshot.Failing != 0 {
		t.Fatalf("snapshot = %+v, want an empty cache", snapshot)
	}
	if cache.Failing("never-observed") {
		t.Fatal("an unknown device was failing")
	}
}

func TestDeviceFailureCacheConcurrentObservations(t *testing.T) {
	now := &steppingClock{now: deviceFailureBase}
	cache := newDeviceFailureCache(now, 16)

	var wait sync.WaitGroup
	for worker := 0; worker < 32; worker++ {
		wait.Add(1)
		go func(worker int) {
			defer wait.Done()
			states := []d.ClientJobState{d.ClientJobDeclined, d.ClientJobExpired, d.ClientJobUploaded, d.ClientJobIssued}
			for index := 0; index < 200; index++ {
				device := "device-" + string(rune('a'+worker%8))
				cache.Observe(device, states[(worker+index)%len(states)])
				_ = cache.Failing(device)
				_ = cache.Snapshot()
			}
		}(worker)
	}
	wait.Wait()

	snapshot := cache.Snapshot()
	if snapshot.Size > snapshot.Capacity {
		t.Fatalf("size %d exceeds capacity %d", snapshot.Size, snapshot.Capacity)
	}
	if snapshot.Failing > snapshot.Size {
		t.Fatalf("failing %d exceeds size %d", snapshot.Failing, snapshot.Size)
	}
}
