package i4store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/logicalserver"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// lockServerDirectory locks the whole logical-server directory in id order.
// The set is the server population itself, so the scan is bounded by design;
// taking it means a create allocates one id and a retire counts the visible
// servers over one stable snapshot without relying on the caller's isolation.
const lockServerDirectory = `
SELECT COALESCE(jsonb_agg(jsonb_build_object(
  'server_id',logical_server_id,'visible',directory_visible) ORDER BY logical_server_id),'[]'::jsonb)::text
FROM (SELECT logical_server_id,directory_visible FROM logical_servers ORDER BY logical_server_id FOR UPDATE) s`

const insertLogicalServer = `
INSERT INTO logical_servers(logical_server_id,name,first_opened_at,directory_visible,existing_login_allowed,new_character_allowed,next_player_id,max_player_id,state_version,created_at,time_zone)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`

const updateServerRetired = `
UPDATE logical_servers
SET directory_visible=$2,existing_login_allowed=$3,new_character_allowed=$4,retired_at=$5,state_version=$6
WHERE logical_server_id=$1`

type serverDirectoryRow struct {
	ServerID int64 `json:"server_id"`
	Visible  bool  `json:"visible"`
}

func readServerDirectory(ctx context.Context, transaction tx.Tx) ([]serverDirectoryRow, error) {
	var raw string
	if err := transaction.QueryRow(ctx, lockServerDirectory).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []serverDirectoryRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func visibleServerCount(rows []serverDirectoryRow) int {
	visible := 0
	for _, row := range rows {
		if row.Visible {
			visible++
		}
	}
	return visible
}

// CreateServerTx is the logicalserver owner's server.create write: it allocates
// the id after the highest registered one and inserts the seeded bootstrap row
// with the creation-time zone.
func (ServerDirectoryReader) CreateServerTx(ctx context.Context, transaction tx.Tx, request operator.ServerCreation) (operator.ServerCreate, error) {
	if transaction == nil || strings.TrimSpace(request.Name) == "" || request.TimeZone == "" || request.At.IsZero() {
		return operator.ServerCreate{}, errors.New("invalid server create")
	}
	rows, err := readServerDirectory(ctx, transaction)
	if err != nil {
		return operator.ServerCreate{}, err
	}
	next := int64(1)
	for _, row := range rows {
		if row.ServerID >= next {
			next = row.ServerID + 1
		}
	}
	server, err := logicalserver.NewServer(identity.LogicalServerID(next), request.Name, request.Visible, request.At)
	if err != nil {
		return operator.ServerCreate{}, err
	}
	var firstOpenedAt any
	if server.FirstOpenedAt != nil {
		firstOpenedAt = server.FirstOpenedAt.UTC()
	}
	if _, err := transaction.Exec(ctx, insertLogicalServer, int64(server.ID), server.Name, firstOpenedAt, server.DirectoryVisible, server.ExistingLoginAllowed, server.NewCharacterAllowed, int64(server.NextPlayerID), int64(server.MaxPlayerID), server.StateVersion, server.CreatedAt, request.TimeZone); err != nil {
		return operator.ServerCreate{}, err
	}
	return operator.ServerCreate{ServerID: int64(server.ID), Name: server.Name, Visible: server.DirectoryVisible, TimeZone: request.TimeZone}, nil
}

// RetireServerTx is the logicalserver owner's server.retire write: it locks the
// directory, checks the confirmation name and the visible floor, then applies
// the terminal tombstone. Player rows are untouched.
func (ServerDirectoryReader) RetireServerTx(ctx context.Context, transaction tx.Tx, request operator.ServerRetirement) (operator.ServerRetire, error) {
	if transaction == nil || request.ServerID <= 0 || request.ConfirmName == "" || request.At.IsZero() {
		return operator.ServerRetire{}, errors.New("invalid server retirement")
	}
	rows, err := readServerDirectory(ctx, transaction)
	if err != nil {
		return operator.ServerRetire{}, err
	}
	server, err := loadServerForUpdate(ctx, transaction, identity.LogicalServerID(request.ServerID))
	if errors.Is(err, kernelstore.ErrNoRows) {
		return operator.ServerRetire{}, &operator.ServerNotFoundError{ServerID: request.ServerID}
	}
	if err != nil {
		return operator.ServerRetire{}, err
	}
	if server.Name != request.ConfirmName {
		return operator.ServerRetire{}, operator.ErrServerNameMismatch
	}
	retired, err := logicalserver.PlanRetirement(server, visibleServerCount(rows), request.At)
	if err != nil {
		return operator.ServerRetire{}, err
	}
	var retiredAt any
	if retired.RetiredAt != nil {
		retiredAt = retired.RetiredAt.UTC()
	}
	if _, err := transaction.Exec(ctx, updateServerRetired, int64(retired.ID), retired.DirectoryVisible, retired.ExistingLoginAllowed, retired.NewCharacterAllowed, retiredAt, retired.StateVersion); err != nil {
		return operator.ServerRetire{}, err
	}
	remaining := int64(visibleServerCount(rows))
	if server.DirectoryVisible {
		remaining--
	}
	return operator.ServerRetire{ServerID: int64(retired.ID), Name: retired.Name, RetiredAt: retired.RetiredAt.UTC(), VisibleServers: remaining}, nil
}
