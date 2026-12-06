package logicalserver

import (
	"errors"
	"strconv"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
)

const (
	// MinimumVisibleServers is the owner-accepted S7 floor: a retirement may
	// not leave fewer than four servers in the MID 18 region list.
	MinimumVisibleServers = 4
	// DefaultTimeZone is the creation-time zone of a new server. Every server
	// today is GMT+8 05:00 and the value never changes while it runs (CPO-36).
	DefaultTimeZone = "GMT+8"
)

// ErrMinimumVisibleServers is the refusal of a retirement that would hide too
// much of the region list.
var ErrMinimumVisibleServers = errors.New("retirement would leave too few visible servers")

// MinimumVisibleServersError names the count that stopped a retirement.
// Visible is the count that would remain.
type MinimumVisibleServersError struct {
	Minimum int
	Visible int
}

func (err *MinimumVisibleServersError) Error() string {
	return "retirement would leave " + strconv.Itoa(err.Visible) + " visible servers; " + strconv.Itoa(err.Minimum) + " must stay"
}

func (err *MinimumVisibleServersError) Is(target error) bool {
	return target == ErrMinimumVisibleServers
}

// NewServer builds the row a created server starts with: the seeded shape, the
// allocator band above the stock robot table ids, and the requested visibility.
func NewServer(id identity.LogicalServerID, name string, visible bool, at time.Time) (Server, error) {
	if !id.Valid() || name == "" || at.IsZero() {
		return Server{}, errors.New("invalid new logical server")
	}
	base := Server{ID: id, Name: name, NextPlayerID: BandMin(id), MaxPlayerID: BandMax(id), StateVersion: 1, CreatedAt: at.UTC()}
	state := Provisioned
	if visible {
		state = Open
	}
	return ApplyLifecycle(base, state, at)
}

// PlanRetirement applies the terminal tombstone, refusing while this server is
// one of the last visible ones.
func PlanRetirement(server Server, visibleServers int, now time.Time) (Server, error) {
	if server.RetiredAt == nil && server.DirectoryVisible && visibleServers <= MinimumVisibleServers {
		remaining := visibleServers - 1
		if remaining < 0 {
			remaining = 0
		}
		return server, &MinimumVisibleServersError{Minimum: MinimumVisibleServers, Visible: remaining}
	}
	return ApplyLifecycle(server, Retired, now)
}

func ApplyLifecycle(s Server, state Lifecycle, now time.Time) (Server, error) {
	if now.IsZero() {
		return s, errors.New("authoritative lifecycle time required")
	}
	if s.RetiredAt != nil {
		if state != Retired {
			return s, ErrServerRetired
		}
		// Retirement is a terminal tombstone. Reapplying the same state is
		// idempotent and preserves the original timestamp/version.
		if err := s.Validate(); err != nil {
			return s, err
		}
		return s, nil
	}
	out := s
	switch state {
	case Provisioned:
		if s.FirstOpenedAt != nil {
			return s, errors.New("opened server cannot return to provisioned")
		}
		out.DirectoryVisible = false
		out.ExistingLoginAllowed = false
		out.NewCharacterAllowed = false
	case Open:
		out.DirectoryVisible = true
		out.ExistingLoginAllowed = true
		out.NewCharacterAllowed = true
		if out.FirstOpenedAt == nil {
			x := now.UTC()
			out.FirstOpenedAt = &x
		}
	case ExistingOnly:
		if out.FirstOpenedAt == nil {
			x := now.UTC()
			out.FirstOpenedAt = &x
		}
		out.DirectoryVisible = true
		out.ExistingLoginAllowed = true
		out.NewCharacterAllowed = false
	case Maintenance:
		out.ExistingLoginAllowed = false
		out.NewCharacterAllowed = false
	case Retired:
		x := now.UTC()
		out.RetiredAt = &x
		out.DirectoryVisible = false
		out.ExistingLoginAllowed = false
		out.NewCharacterAllowed = false
	default:
		return s, errors.New("unknown lifecycle")
	}
	out.StateVersion++
	if err := out.Validate(); err != nil {
		return s, err
	}
	return out, nil
}
