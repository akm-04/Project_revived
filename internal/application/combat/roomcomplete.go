package combat

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
)

// CompleteRoomAttempts runs one mode's A-270 completion scan oldest first. A
// poisoned attempt, one whose completion fails with anything but a retryable
// resolver state or a cancelled request, is logged and skipped so it cannot
// wedge every later attempt; a retryable one keeps the old quiet continue.
func (s Service) CompleteRoomAttempts(ctx context.Context, domainKind string, now time.Time, limit int, complete func(d.Attempt) error) (scanned, settled, skipped int, err error) {
	if limit < 1 {
		return 0, 0, 0, nil
	}
	attempts, err := s.PendingRoomAttempts(ctx, s.Fresh, domainKind, now, min(limit, MaxPendingRoomAttempts))
	if err != nil {
		return 0, 0, 0, err
	}
	for _, attempt := range attempts {
		if err = ctx.Err(); err != nil {
			return scanned, settled, skipped, err
		}
		scanned++
		if err = complete(attempt); err == nil {
			settled++
			continue
		}
		if errors.Is(err, d.ErrNotReady) || errors.Is(err, d.ErrResolverRetryable) {
			continue
		}
		log.Printf("combat: room attempt %s (%s) skipped: %v", attempt.ID, domainKind, err)
		skipped++
	}
	return scanned, settled, skipped, nil
}

// RoomRef reads the room a frozen room locator names: the authority scope is
// "server:<id>" and the domain locator "room:<id>". A completion that finds no
// room row rebuilds the settlement identity from these frozen values.
func RoomRef(locator d.Locator) (identity.LogicalServerID, int64, error) {
	var server, room int64
	if _, err := fmt.Sscanf(locator.AuthorityScope, "server:%d", &server); err != nil || server <= 0 {
		return 0, 0, d.ErrInvalid
	}
	if _, err := fmt.Sscanf(locator.DomainLocator, "room:%d", &room); err != nil || room <= 0 {
		return 0, 0, d.ErrInvalid
	}
	return identity.LogicalServerID(server), room, nil
}
