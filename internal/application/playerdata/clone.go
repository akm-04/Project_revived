package playerdata

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/player"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Clone copies the player-owned state the generated manifest marks restorable
// into a new account, login and character on the operator's server. Shared rows
// (guild, friends, chat, mail, arena/ranking places, pending payments) stay with
// the source player, as the owner ruling on G52 requires.

const (
	// ClonePasswordMinimum and ClonePasswordMaximum follow the G51-F operator
	// password rule (F5).
	ClonePasswordMinimum = 6
	ClonePasswordMaximum = 128

	// clonePlayersTable is the plan member whose identity columns are rewritten.
	clonePlayersTable = "players"
)

var (
	ErrUnavailable             = errors.New("player data service unavailable")
	ErrCloneInvalidRequest     = errors.New("invalid account clone request")
	ErrCloneSourceUnknown      = errors.New("clone source player not found")
	ErrCloneTargetServerGone   = errors.New("clone target server not found")
	ErrCloneTargetServerClosed = errors.New("clone target server is closed to new characters")
	ErrCloneLoginExists        = errors.New("clone login already exists")
	ErrCloneLoginRace          = errors.New("clone login was registered concurrently")
	ErrCloneNameInvalid        = errors.New("clone player name is refused by the client rename rules")
	ErrCloneCatalogUnavailable = errors.New("clone catalogue unavailable")
)

// CloneRefusal is a permanent, explained refusal the operator edge turns into a
// 409 with its own code. It is only returned before any write.
type CloneRefusal struct {
	Reason string
	Detail map[string]any
}

func (refusal *CloneRefusal) Error() string { return refusal.Reason }

func cloneRefused(reason string, detail map[string]any) error {
	return &CloneRefusal{Reason: reason, Detail: detail}
}

// ManifestTable is the part of docs/data/PLAYER_DATA_MANIFEST.json the clone
// selection reads: the owner and cross-player columns and the row kind.
type ManifestTable struct {
	Table        string   `json:"table"`
	Scope        string   `json:"scope"`
	Owner        []string `json:"owner"`
	References   []string `json:"references"`
	Kind         string   `json:"kind"`
	RestoreOrder int64    `json:"restore_order"`
}

type Manifest struct {
	Tables []ManifestTable `json:"tables"`
}

// OwnershipTable is one entry of docs/architecture/CANONICAL_TABLE_OWNERSHIP.json.
type OwnershipTable struct {
	Owner string         `json:"owner"`
	Data  *OwnershipData `json:"data"`
}

type OwnershipData struct {
	Scope string `json:"scope"`
	Kind  string `json:"kind"`
}

type OwnershipDocument struct {
	Tables map[string]OwnershipTable `json:"tables"`
}

// sharedOwnerDomains are the systems whose rows are shared with another player
// or with the whole server. The owner ruling for G52 names exactly these
// categories: guild, friends, chat, mail, arena/ranking places, pending
// payments. The table list itself still comes from the generated plan and
// manifest; this set only picks the domains.
var sharedOwnerDomains = map[string]bool{
	"mail":             true,
	"Arena":            true,
	"Ranking":          true,
	"ChampionsLeague":  true,
	"OneOnOne":         true,
	"TopFloor":         true,
	"broadcast":        true,
	"friend-dm":        true,
	"personal-dm":      true,
	"social-inbox":     true,
	"social-gift":      true,
	"social-relation":  true,
	"socialrecall":     true,
	"guild-core":       true,
	"guildcampaign":    true,
	"mentor":           true,
	"library-forum":    true,
	"gmquestion":       true,
	"profile-feedback": true,
	"public-profile":   true,
}

// sharedCloneTables are restorable rows whose identity is a server-wide public
// record rather than the player's own: a conquest report is keyed by its
// attempt and a report key other players view, and its combat chain stays with
// the source. Copying them would duplicate a shared record or collide on those
// keys, so a clone skips them like the arena and ranking rows.
var sharedCloneTables = map[string]bool{
	"conquer_school_reports":      true,
	"conquer_school_report_views": true,
}

// CloneCatalog is the generated plan, manifest and ownership classification
// loaded once by the operator process.
type CloneCatalog struct {
	Plan      Plan
	Manifest  Manifest
	Ownership OwnershipDocument
}

// LoadCloneCatalog reads the three generated documents under one backend root.
func LoadCloneCatalog(root string) (CloneCatalog, error) {
	plan, _, err := LoadPlan(filepath.Join(root, "docs", "data", "PLAYER_RESTORE_PLAN.json"))
	if err != nil {
		return CloneCatalog{}, err
	}
	manifest, err := loadManifest(filepath.Join(root, "docs", "data", "PLAYER_DATA_MANIFEST.json"))
	if err != nil {
		return CloneCatalog{}, err
	}
	ownership, err := loadOwnership(filepath.Join(root, "docs", "architecture", "CANONICAL_TABLE_OWNERSHIP.json"))
	if err != nil {
		return CloneCatalog{}, err
	}
	catalog := CloneCatalog{Plan: plan, Manifest: manifest, Ownership: ownership}
	if _, err := catalog.SelectedTables(); err != nil {
		return CloneCatalog{}, err
	}
	return catalog, nil
}

func loadManifest(path string) (Manifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, err
	}
	var manifest Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("read player data manifest: %w", err)
	}
	if len(manifest.Tables) == 0 {
		return Manifest{}, errors.New("player data manifest has no tables")
	}
	return manifest, nil
}

func loadOwnership(path string) (OwnershipDocument, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return OwnershipDocument{}, err
	}
	var document OwnershipDocument
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&document); err != nil {
		return OwnershipDocument{}, fmt.Errorf("read table ownership: %w", err)
	}
	if len(document.Tables) == 0 {
		return OwnershipDocument{}, errors.New("table ownership has no tables")
	}
	return document, nil
}

// SelectedTables returns the plan tables one clone copies, in restore order:
// restorable state only, no shared kind and no shared owner domain. A table
// pointing at another player is shared too, so it stays behind.
func (catalog CloneCatalog) SelectedTables() ([]PlanTable, error) {
	manifest := make(map[string]ManifestTable, len(catalog.Manifest.Tables))
	for _, table := range catalog.Manifest.Tables {
		manifest[table.Table] = table
	}
	selected := make([]PlanTable, 0, len(catalog.Plan.Tables))
	for _, table := range catalog.Plan.Tables {
		entry, classified := manifest[table.Table]
		if !classified {
			return nil, fmt.Errorf("clone table %s is missing from the player data manifest", table.Table)
		}
		ownership, owned := catalog.Ownership.Tables[table.Table]
		if !owned {
			return nil, fmt.Errorf("clone table %s is missing from the table ownership classification", table.Table)
		}
		if table.Action != ActionRestore {
			continue
		}
		if entry.Kind == "shared" {
			continue
		}
		if sharedOwnerDomains[ownership.Owner] || sharedCloneTables[table.Table] {
			continue
		}
		if externalPlayerReference(entry) {
			continue
		}
		selected = append(selected, table)
	}
	if len(selected) == 0 {
		return nil, errors.New("clone selection has no tables")
	}
	return selected, nil
}

func externalPlayerReference(table ManifestTable) bool {
	owned := make(map[string]bool, len(table.Owner))
	for _, column := range table.Owner {
		owned[column] = true
	}
	for _, column := range table.References {
		if !owned[column] {
			return true
		}
	}
	return false
}

// CloneRequest is the accounts.clone command payload.
type CloneRequest struct {
	SourcePlayerID int64  `json:"source_player_id"`
	TargetServerID int32  `json:"target_server"`
	Login          string `json:"login"`
	Password       string `json:"password"`
	Name           string `json:"name"`
}

// CloneResult is the accounts.clone reply; it never carries the password.
type CloneResult struct {
	PlayerID        int64  `json:"player_id"`
	AccountUID      string `json:"account_uid"`
	LogicalServerID int32  `json:"logical_server_id"`
	Name            string `json:"name"`
	Tables          int    `json:"tables"`
	Rows            int    `json:"rows"`
}

// CloneAccount is one new SDK account row.
type CloneAccount struct {
	ID        identity.AccountID
	UID       string
	Kind      string
	Username  string
	CreatedAt time.Time
}

// CloneAccountWriter inserts the new account and its password login in the
// clone transaction. A false inserted means the normalized login already
// exists and nothing was written.
type CloneAccountWriter interface {
	CloneLoginExistsTx(context.Context, tx.Queryer, string) (bool, error)
	CreateCloneAccountTx(context.Context, tx.Tx, CloneAccount, string, string) (bool, error)
}

// ClonePlayerAllocator allocates the new player id from the target server band.
// found is false when the server does not exist; a closed or full server is an
// error before any write.
type ClonePlayerAllocator interface {
	AllocateClonePlayerTx(context.Context, tx.Tx, int32) (playerID int64, found bool, err error)
}

// CloneStore executes the generated plan selections and writes whole rows.
type CloneStore interface {
	PlayerServer(context.Context, tx.Queryer, int64) (int32, bool, error)
	Columns(context.Context, tx.Queryer, string) ([]string, error)
	PrimaryKey(context.Context, tx.Queryer, string) ([]string, error)
	SelectRows(context.Context, tx.Queryer, string, int64) ([]json.RawMessage, error)
	InsertRow(context.Context, tx.Tx, string, []string, json.RawMessage) error
}

// CloneContent reads the active display catalog for the client name rules.
type CloneContent interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	ReadPlayerDisplayCatalogTx(context.Context, tx.Queryer, string) (player.DisplayCatalog, error)
}

// CloneService applies one accounts.clone inside the operator transaction.
type CloneService struct {
	Store     CloneStore
	Accounts  CloneAccountWriter
	Players   ClonePlayerAllocator
	Directory DirectoryRebuilder
	Content   CloneContent
	Catalog   CloneCatalog
}

func (service CloneService) validate() error {
	if service.Store == nil || service.Accounts == nil || service.Players == nil || service.Directory == nil || service.Content == nil {
		return ErrUnavailable
	}
	if len(service.Catalog.Plan.Tables) == 0 || len(service.Catalog.Manifest.Tables) == 0 || len(service.Catalog.Ownership.Tables) == 0 {
		return ErrCloneCatalogUnavailable
	}
	return nil
}

// Clone copies the selected rows and writes the new account, login and player.
func (service CloneService) Clone(ctx context.Context, transaction tx.Tx, request CloneRequest, startedAt time.Time) (CloneResult, error) {
	if err := service.validate(); err != nil {
		return CloneResult{}, err
	}
	if transaction == nil || startedAt.IsZero() {
		return CloneResult{}, ErrUnavailable
	}
	request, err := validateCloneRequest(request)
	if err != nil {
		return CloneResult{}, err
	}
	sourceServer, found, err := service.Store.PlayerServer(ctx, transaction, request.SourcePlayerID)
	if err != nil {
		return CloneResult{}, err
	}
	if !found {
		return CloneResult{}, ErrCloneSourceUnknown
	}
	tables, err := service.Catalog.SelectedTables()
	if err != nil {
		return CloneResult{}, err
	}
	at := startedAt.UTC()
	name, err := service.validateName(ctx, transaction, request.Name)
	if err != nil {
		return CloneResult{}, err
	}
	rows, err := service.readRows(ctx, transaction, tables, request.SourcePlayerID)
	if err != nil {
		return CloneResult{}, err
	}
	exists, err := service.Accounts.CloneLoginExistsTx(ctx, transaction, request.Login)
	if err != nil {
		return CloneResult{}, err
	}
	if exists {
		return CloneResult{}, ErrCloneLoginExists
	}
	playerID, found, err := service.Players.AllocateClonePlayerTx(ctx, transaction, request.TargetServerID)
	if err != nil {
		return CloneResult{}, err
	}
	if !found {
		return CloneResult{}, ErrCloneTargetServerGone
	}
	account, err := newCloneAccount(request.Login, at)
	if err != nil {
		return CloneResult{}, err
	}
	inserted, err := service.Accounts.CreateCloneAccountTx(ctx, transaction, account, request.Login, request.Password)
	if err != nil {
		return CloneResult{}, err
	}
	if !inserted {
		return CloneResult{}, ErrCloneLoginRace
	}
	rewritten, err := rewriteCloneRows(tables, rows, cloneRewrite{
		SourcePlayerID: request.SourcePlayerID,
		TargetPlayerID: playerID,
		SourceServerID: sourceServer,
		TargetServerID: request.TargetServerID,
		AccountUID:     account.UID,
		Name:           name,
		CreatedAt:      at,
	}, service.playerColumns(), service.Store, ctx, transaction)
	if err != nil {
		return CloneResult{}, err
	}
	insertedRows := 0
	for index, table := range tables {
		columns, err := service.Store.Columns(ctx, transaction, table.Table)
		if err != nil {
			return CloneResult{}, fmt.Errorf("%s columns: %w", table.Table, err)
		}
		for _, row := range rewritten[index] {
			if err := service.Store.InsertRow(ctx, transaction, table.Table, columns, row); err != nil {
				return CloneResult{}, fmt.Errorf("%s insert: %w", table.Table, err)
			}
			insertedRows++
		}
	}
	if err := service.Directory.RebuildPlayerDirectoryTx(ctx, transaction, playerID, at); err != nil {
		return CloneResult{}, fmt.Errorf("rebuild player directory: %w", err)
	}
	return CloneResult{PlayerID: playerID, AccountUID: account.UID, LogicalServerID: request.TargetServerID, Name: name, Tables: len(tables), Rows: insertedRows}, nil
}

func validateCloneRequest(request CloneRequest) (CloneRequest, error) {
	if request.SourcePlayerID <= 0 {
		return CloneRequest{}, cloneRefused("source_player_id must be a positive player id", nil)
	}
	if request.TargetServerID <= 0 {
		return CloneRequest{}, cloneRefused("target_server must be a positive server id", nil)
	}
	request.Login = strings.TrimSpace(request.Login)
	if request.Login == "" || utf8.RuneCountInString(request.Login) > 128 {
		return CloneRequest{}, cloneRefused("login must be 1 to 128 characters", nil)
	}
	if !utf8.ValidString(request.Login) || strings.ContainsRune(request.Login, 0) {
		return CloneRequest{}, cloneRefused("login is not a valid UTF-8 login name", nil)
	}
	passwordLength := utf8.RuneCountInString(request.Password)
	if passwordLength < ClonePasswordMinimum || passwordLength > ClonePasswordMaximum {
		return CloneRequest{}, cloneRefused(fmt.Sprintf("password must be %d to %d characters", ClonePasswordMinimum, ClonePasswordMaximum), nil)
	}
	request.Name = strings.TrimSpace(request.Name)
	if request.Name == "" {
		return CloneRequest{}, cloneRefused("name is required", nil)
	}
	return request, nil
}

func (service CloneService) validateName(ctx context.Context, transaction tx.Queryer, name string) (string, error) {
	name = strings.TrimSpace(name)
	revision, err := service.Content.ActiveRevision(ctx, transaction)
	if err != nil {
		return "", err
	}
	catalog, err := service.Content.ReadPlayerDisplayCatalogTx(ctx, transaction, revision)
	if err != nil {
		return "", err
	}
	if catalog.ValidateName(name) != nil {
		return "", ErrCloneNameInvalid
	}
	return name, nil
}

func (service CloneService) readRows(ctx context.Context, transaction tx.Queryer, tables []PlanTable, playerID int64) ([][]json.RawMessage, error) {
	rows := make([][]json.RawMessage, len(tables))
	for index, table := range tables {
		selected, err := service.Store.SelectRows(ctx, transaction, table.Select, playerID)
		if err != nil {
			return nil, fmt.Errorf("%s rows: %w", table.Table, err)
		}
		rows[index] = selected
	}
	return rows, nil
}

type cloneRewrite struct {
	SourcePlayerID int64
	TargetPlayerID int64
	SourceServerID int32
	TargetServerID int32
	AccountUID     string
	Name           string
	CreatedAt      time.Time
}

// rewriteCloneRows replaces the player identity and every generated id before
// the rows are written. It runs to completion before the first insert so a
// refusal never leaves a partial clone behind.
func rewriteCloneRows(tables []PlanTable, rows [][]json.RawMessage, rewrite cloneRewrite, playerColumns map[string][]string, store CloneStore, ctx context.Context, transaction tx.Queryer) ([][]json.RawMessage, error) {
	rewritten := make([][]json.RawMessage, len(rows))
	identifierMap := map[string]string{}
	for index, table := range tables {
		primaryKey, err := store.PrimaryKey(ctx, transaction, table.Table)
		if err != nil {
			return nil, fmt.Errorf("%s primary key: %w", table.Table, err)
		}
		rewritten[index] = make([]json.RawMessage, len(rows[index]))
		for rowIndex, raw := range rows[index] {
			row, err := rewriteCloneRow(table.Table, playerColumns[table.Table], raw, rewrite, primaryKey, identifierMap)
			if err != nil {
				return nil, fmt.Errorf("%s row %d: %w", table.Table, rowIndex, err)
			}
			rewritten[index][rowIndex] = row
		}
	}
	return rewritten, nil
}

func rewriteCloneRow(table string, playerColumns []string, raw json.RawMessage, rewrite cloneRewrite, primaryKey []string, identifierMap map[string]string) (json.RawMessage, error) {
	var row map[string]json.RawMessage
	if err := json.Unmarshal(raw, &row); err != nil {
		return nil, fmt.Errorf("%w: row is not a JSON object", ErrInvalidExport)
	}
	changed := false
	set := func(column string, value any) error {
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		row[column] = encoded
		changed = true
		return nil
	}
	switch table {
	case clonePlayersTable:
		if err := set("player_id", rewrite.TargetPlayerID); err != nil {
			return nil, err
		}
		if err := set("account_id", rewrite.AccountUID); err != nil {
			return nil, err
		}
		if err := set("logical_server_id", rewrite.TargetServerID); err != nil {
			return nil, err
		}
		if err := set("created_at", rewrite.CreatedAt.UTC()); err != nil {
			return nil, err
		}
	case "player_profiles":
		if err := set("display_name", rewrite.Name); err != nil {
			return nil, err
		}
	}
	for _, column := range playerColumns {
		if table == clonePlayersTable && column == "player_id" {
			continue
		}
		value, present := row[column]
		if !present {
			continue
		}
		if integerEquals(value, rewrite.SourcePlayerID) {
			if err := set(column, rewrite.TargetPlayerID); err != nil {
				return nil, err
			}
		}
	}
	for _, column := range primaryKey {
		if column == "player_id" || column == "logical_server_id" {
			continue
		}
		value, ok := row[column]
		if !ok {
			continue
		}
		var text string
		if err := json.Unmarshal(value, &text); err != nil {
			continue
		}
		if len(text) != 36 {
			continue
		}
		key := column + "" + text
		replacement, known := identifierMap[key]
		if !known {
			value, err := ids.NewUUID()
			if err != nil {
				return nil, err
			}
			replacement = value.String()
			identifierMap[key] = replacement
		}
		if err := set(column, replacement); err != nil {
			return nil, err
		}
	}
	if err := rewriteServerColumn(row, rewrite, set); err != nil {
		return nil, err
	}
	if !changed {
		return raw, nil
	}
	encoded, err := json.Marshal(row)
	if err != nil {
		return nil, err
	}
	return encoded, nil
}

func rewriteServerColumn(row map[string]json.RawMessage, rewrite cloneRewrite, set func(string, any) error) error {
	value, ok := row["logical_server_id"]
	if !ok || rewrite.SourceServerID == 0 || rewrite.SourceServerID == rewrite.TargetServerID {
		return nil
	}
	if !integerEquals(value, int64(rewrite.SourceServerID)) {
		return nil
	}
	return set("logical_server_id", rewrite.TargetServerID)
}

func (service CloneService) playerColumns() map[string][]string {
	manifest := make(map[string]ManifestTable, len(service.Catalog.Manifest.Tables))
	for _, table := range service.Catalog.Manifest.Tables {
		manifest[table.Table] = table
	}
	columns := make(map[string][]string, len(manifest))
	for name, table := range manifest {
		seen := make(map[string]bool, len(table.Owner)+len(table.References))
		for _, column := range append(append([]string{}, table.Owner...), table.References...) {
			if seen[column] {
				continue
			}
			seen[column] = true
			columns[name] = append(columns[name], column)
		}
	}
	return columns
}

func integerEquals(raw json.RawMessage, want int64) bool {
	var value int64
	if err := json.Unmarshal(raw, &value); err != nil {
		return false
	}
	return value == want
}

func newCloneAccount(login string, at time.Time) (CloneAccount, error) {
	value, err := ids.NewUUID()
	if err != nil {
		return CloneAccount{}, err
	}
	accountID, err := identity.AccountIDFrom(value)
	if err != nil {
		return CloneAccount{}, err
	}
	uid := accountID.UUID().String()
	return CloneAccount{ID: accountID, UID: uid, Kind: "normal", Username: login, CreatedAt: at}, nil
}
