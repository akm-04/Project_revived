package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// CodeReadInvalid is the refusal of a malformed operator read query.
const CodeReadInvalid = "OPERATOR_READ_INVALID"

const (
	defaultAuditLimit = 50
	maxAuditLimit     = 200
)

// The two audit trails operator.audit.list can page.
const (
	AuditSourceCommands = "commands"
	AuditSourceAdmin    = "admin"
)

// AuditFilter is the operator.audit.list query (ruling 6).
type AuditFilter struct {
	From        *time.Time
	To          *time.Time
	Module      string
	Principal   string
	SemanticKey string
	Source      string
	Limit       int
	Cursor      *AuditCursor
	AdminCursor *AdminAuditCursor
}

// AuditCursor is the (created_at, semantic_key) position of the last row.
type AuditCursor struct {
	CreatedAt   time.Time
	SemanticKey string
}

func (cursor AuditCursor) String() string {
	return cursor.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + cursor.SemanticKey
}

// ParseAuditCursor reads the opaque cursor the page returned.
func ParseAuditCursor(text string) (*AuditCursor, error) {
	createdText, semanticKey, found := strings.Cut(text, "|")
	if !found || semanticKey == "" {
		return nil, Refuse(CodeReadInvalid, "cursor is not a (created_at, semantic_key) position", nil)
	}
	createdAt, err := time.Parse(time.RFC3339Nano, createdText)
	if err != nil {
		return nil, Refuse(CodeReadInvalid, fmt.Sprintf("cursor time %q is not RFC3339: %v", createdText, err), nil)
	}
	return &AuditCursor{CreatedAt: createdAt, SemanticKey: semanticKey}, nil
}

// AdminAuditCursor is the (recorded_at, id) position of the last admin audit row.
type AdminAuditCursor struct {
	RecordedAt time.Time
	ID         int64
}

func (cursor AdminAuditCursor) String() string {
	return cursor.RecordedAt.UTC().Format(time.RFC3339Nano) + "|" + strconv.FormatInt(cursor.ID, 10)
}

// ParseAdminAuditCursor reads the opaque cursor of a source=admin page.
func ParseAdminAuditCursor(text string) (*AdminAuditCursor, error) {
	recordedText, idText, found := strings.Cut(text, "|")
	if !found {
		return nil, Refuse(CodeReadInvalid, "cursor is not a (recorded_at, id) position", nil)
	}
	recordedAt, err := time.Parse(time.RFC3339Nano, recordedText)
	if err != nil {
		return nil, Refuse(CodeReadInvalid, fmt.Sprintf("cursor time %q is not RFC3339: %v", recordedText, err), nil)
	}
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id <= 0 {
		return nil, Refuse(CodeReadInvalid, fmt.Sprintf("cursor id %q is not a positive integer", idText), nil)
	}
	return &AdminAuditCursor{RecordedAt: recordedAt, ID: id}, nil
}

// ParseAuditSource normalizes the optional source field of operator.audit.list.
func ParseAuditSource(source string) (string, error) {
	switch source {
	case "", AuditSourceCommands:
		return AuditSourceCommands, nil
	case AuditSourceAdmin:
		return AuditSourceAdmin, nil
	default:
		return "", Refuse(CodeReadInvalid, "source must be commands or admin", nil)
	}
}

// NormalizeAuditFilter applies the optional source and validates its filters.
func NormalizeAuditFilter(filter AuditFilter) (AuditFilter, error) {
	source, err := ParseAuditSource(filter.Source)
	if err != nil {
		return AuditFilter{}, err
	}
	filter.Source = source
	if source != AuditSourceAdmin {
		return filter, nil
	}
	if filter.Module != "" {
		return AuditFilter{}, Refuse(CodeReadInvalid, "module is not available with source=admin", nil)
	}
	if filter.SemanticKey != "" {
		return AuditFilter{}, Refuse(CodeReadInvalid, "semantic_key is not available with source=admin", nil)
	}
	return filter, nil
}

// AdminEvent is one operator_audit_events row written by gxb-admin or restore.
// ID orders the cursor and is returned with the row.
type AdminEvent struct {
	ID            int64     `json:"id"`
	OccurredAt    time.Time `json:"occurred_at"`
	RecordedAt    time.Time `json:"recorded_at"`
	ActorKind     string    `json:"actor_kind"`
	ActorID       string    `json:"actor_id"`
	Action        string    `json:"action"`
	TargetKind    string    `json:"target_kind"`
	TargetKey     string    `json:"target_key"`
	Outcome       string    `json:"outcome"`
	CorrelationID string    `json:"correlation_id"`
	PolicyVersion string    `json:"policy_version"`
}

// AuditPage is the operator.audit.list reply, newest first. A commands page
// carries Commands; an admin page carries AdminEvents.
type AuditPage struct {
	Commands    []Record
	AdminEvents []AdminEvent
	NextCursor  string
}

// MarshalJSON keeps the commands reply byte-identical and gives the admin reply
// its own shape.
func (page AuditPage) MarshalJSON() ([]byte, error) {
	if page.AdminEvents != nil {
		return json.Marshal(struct {
			AdminEvents []AdminEvent `json:"admin_events,omitempty"`
			NextCursor  string       `json:"next_cursor,omitempty"`
		}{page.AdminEvents, page.NextCursor})
	}
	return json.Marshal(struct {
		Commands   []Record `json:"commands"`
		NextCursor string   `json:"next_cursor,omitempty"`
	}{page.Commands, page.NextCursor})
}

// AuditReader is the operator_commands read port. It returns at most filter.Limit rows.
type AuditReader interface {
	ListCommandsTx(context.Context, tx.Queryer, AuditFilter) ([]Record, error)
}

// AdminAuditReader is the operator_audit_events read port. It returns at most filter.Limit rows.
type AdminAuditReader interface {
	ListEventsTx(context.Context, tx.Queryer, AuditFilter) ([]AdminEvent, error)
}

// AuditService pages either audit trail in one read-only transaction.
type AuditService struct {
	Runner      tx.Runner
	Operations  operation.Factory
	Reader      AuditReader
	AdminReader AdminAuditReader
}

func (s AuditService) List(ctx context.Context, filter AuditFilter) (AuditPage, error) {
	normalized, err := NormalizeAuditFilter(filter)
	if err != nil {
		return AuditPage{}, err
	}
	if normalized.Limit == 0 {
		normalized.Limit = defaultAuditLimit
	}
	if normalized.Limit < 1 || normalized.Limit > maxAuditLimit {
		return AuditPage{}, Refuse(CodeReadInvalid, fmt.Sprintf("limit must be between 1 and %d", maxAuditLimit), nil)
	}
	if normalized.Source == AuditSourceAdmin {
		return s.listAdminEvents(ctx, normalized)
	}
	return s.listCommands(ctx, normalized)
}

func (s AuditService) listCommands(ctx context.Context, filter AuditFilter) (AuditPage, error) {
	if s.Reader == nil || s.Runner.DB == nil {
		return AuditPage{}, ErrUnavailable
	}
	current, err := s.Operations.New(policy.Set{})
	if err != nil {
		return AuditPage{}, err
	}
	requested := filter.Limit
	filter.Limit = requested + 1
	var rows []Record
	_, err = s.Runner.Run(ctx, current, readProfile("operator-audit-read-v1"), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		loaded, readErr := s.Reader.ListCommandsTx(ctx, scope.Tx, filter)
		if readErr == nil {
			rows = loaded
		}
		return readErr
	})
	if err != nil {
		return AuditPage{}, err
	}
	page := AuditPage{Commands: rows}
	if len(rows) > requested {
		page.Commands = rows[:requested]
		last := page.Commands[len(page.Commands)-1]
		page.NextCursor = AuditCursor{CreatedAt: last.CreatedAt, SemanticKey: last.SemanticKey}.String()
	}
	if page.Commands == nil {
		page.Commands = []Record{}
	}
	return page, nil
}

func (s AuditService) listAdminEvents(ctx context.Context, filter AuditFilter) (AuditPage, error) {
	if s.AdminReader == nil || s.Runner.DB == nil {
		return AuditPage{}, ErrUnavailable
	}
	current, err := s.Operations.New(policy.Set{})
	if err != nil {
		return AuditPage{}, err
	}
	requested := filter.Limit
	filter.Limit = requested + 1
	var rows []AdminEvent
	_, err = s.Runner.Run(ctx, current, readProfile("operator-admin-audit-read-v1"), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		loaded, readErr := s.AdminReader.ListEventsTx(ctx, scope.Tx, filter)
		if readErr == nil {
			rows = loaded
		}
		return readErr
	})
	if err != nil {
		return AuditPage{}, err
	}
	page := AuditPage{AdminEvents: rows}
	if len(rows) > requested {
		page.AdminEvents = rows[:requested]
		last := page.AdminEvents[len(page.AdminEvents)-1]
		page.NextCursor = AdminAuditCursor{RecordedAt: last.RecordedAt, ID: last.ID}.String()
	}
	if page.AdminEvents == nil {
		page.AdminEvents = []AdminEvent{}
	}
	return page, nil
}

func readProfile(name string) tx.Profile {
	return tx.Profile{Name: name, AcquireTimeout: 500 * time.Millisecond, LockTimeout: 500 * time.Millisecond, StatementTimeout: 1500 * time.Millisecond, TransactionTimeout: 2 * time.Second, CleanupTimeout: 500 * time.Millisecond, ReconcileTimeout: 500 * time.Millisecond, OperationTimeout: 3 * time.Second}
}
