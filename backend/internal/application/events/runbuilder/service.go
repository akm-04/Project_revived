// Package runbuilder applies the I11A_SKIN_EVENT_BUILDER_V1 run workflow on
// the events owner: validate, stage, list and show one immutable skin-event
// run, and materialise its code-lane and assets-lane overlays for otabuild.
// The rules live in internal/domain/events/skinrun; this package owns the
// transaction, the item catalogue lookup and the PNG decode.
package runbuilder

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"gxb.local/backend/v2/internal/application/operatorcatalog"
	"gxb.local/backend/v2/internal/domain/events/skinrun"
	"gxb.local/backend/v2/internal/foundation/eventskinconsume"
	"gxb.local/backend/v2/internal/foundation/eventwavee5"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ErrUnavailable is a missing store or an unusable definition.
var ErrUnavailable = errors.New("runbuilder: unavailable")

// ErrRunNotFound is a run id no staged run carries.
var ErrRunNotFound = errors.New("runbuilder: run not found")

// Store is the events owner's staged-run port.
type Store interface {
	InsertSkinRunTx(context.Context, tx.Tx, skinrun.Stored) (int64, error)
	SkinRunTx(context.Context, tx.Queryer, int64) (*skinrun.Stored, error)
	ListSkinRunsTx(context.Context, tx.Queryer, int, int64) ([]skinrun.Stored, error)
}

// Service validates and stages runs. It holds no request state.
type Service struct {
	Store Store
}

// RunView is the events.run.* reply: the stored identity, the definition the
// operator may edit and the catalogue every reader will see.
type RunView struct {
	RunID             int64                    `json:"run_id,omitempty"`
	Template          string                   `json:"template"`
	ActivityID        int64                    `json:"activity_id"`
	Name              string                   `json:"name"`
	SHA256            string                   `json:"sha256,omitempty"`
	CreatedAt         *time.Time               `json:"created_at,omitempty"`
	StagedBy          string                   `json:"staged_by,omitempty"`
	Definition        skinrun.Definition       `json:"definition"`
	Catalogue         eventskinconsume.Catalog `json:"catalogue"`
	MarketCatalogue   []eventwavee5.MarketItem `json:"market_catalogue,omitempty"`
	ClientTableSHA256 string                   `json:"client_table_sha256,omitempty"`
}

// ListView is the events.run.list reply.
type ListView struct {
	Runs  []RunView `json:"runs"`
	After int64     `json:"after,omitempty"`
	Limit int       `json:"limit"`
}

// Validate compiles one draft and returns the catalogue and client hash without
// writing anything.
func (service Service) Validate(definition skinrun.Definition, environment skinrun.Environment) (RunView, error) {
	prepared, compiled, err := prepare(definition, environment)
	if err != nil {
		return RunView{}, err
	}
	return viewOf(skinrun.Stored{Definition: prepared, SHA256: compiledTableSHA(compiled.ClientTable)}, compiled), nil
}

// Stage validates and stores one immutable run. stagedBy is the operator
// principal the audit row names.
func (service Service) Stage(ctx context.Context, transaction tx.Tx, definition skinrun.Definition, environment skinrun.Environment, stagedBy string, at time.Time) (RunView, error) {
	if service.Store == nil || transaction == nil || stagedBy == "" || at.IsZero() {
		return RunView{}, ErrUnavailable
	}
	prepared, compiled, err := prepare(definition, environment)
	if err != nil {
		return RunView{}, err
	}
	bytes, err := skinrun.DefinitionBytes(prepared)
	if err != nil {
		return RunView{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	sum := sha256.Sum256(bytes)
	digest := hex.EncodeToString(sum[:])
	stored := skinrun.Stored{
		Template: prepared.Template, ActivityID: prepared.ActivityID, Name: prepared.Name,
		Definition: prepared, DefinitionBytes: bytes, SHA256: digest, CreatedAt: at.UTC(), StagedBy: stagedBy,
	}
	runID, err := service.Store.InsertSkinRunTx(ctx, transaction, stored)
	if err != nil {
		return RunView{}, err
	}
	stored.RunID = runID
	return viewOf(stored, compiled), nil
}

// Show returns one staged run.
func (service Service) Show(ctx context.Context, query tx.Queryer, runID int64) (RunView, error) {
	if service.Store == nil || query == nil || runID <= 0 {
		return RunView{}, ErrUnavailable
	}
	stored, err := service.Store.SkinRunTx(ctx, query, runID)
	if err != nil {
		return RunView{}, err
	}
	if stored == nil {
		return RunView{}, ErrRunNotFound
	}
	compiled, err := compiledCatalogue(stored.Definition)
	if err != nil {
		return RunView{}, err
	}
	return viewOf(*stored, compiled), nil
}

// compiledCatalogue reads one stored definition through the template's own
// catalogue and read-path guard.
func compiledCatalogue(definition skinrun.Definition) (skinrun.Compiled, error) {
	template, err := skinrun.TemplateOf(definition.Template)
	if err != nil {
		return skinrun.Compiled{}, err
	}
	if template.CodeOnly {
		items, err := skinrun.MarketCatalogueOf(definition)
		if err != nil {
			return skinrun.Compiled{}, err
		}
		if err := skinrun.CheckMarketCatalogue(definition, items); err != nil {
			return skinrun.Compiled{}, err
		}
		return skinrun.Compiled{MarketCatalogue: items}, nil
	}
	catalogue, err := skinrun.CatalogueOf(definition)
	if err != nil {
		return skinrun.Compiled{}, err
	}
	if err := skinrun.CheckCatalogue(definition, catalogue); err != nil {
		return skinrun.Compiled{}, err
	}
	return skinrun.Compiled{Catalogue: catalogue}, nil
}

// List returns one page of staged runs, newest first.
func (service Service) List(ctx context.Context, query tx.Queryer, limit int, afterRunID int64) (ListView, error) {
	if service.Store == nil || query == nil {
		return ListView{}, ErrUnavailable
	}
	if limit <= 0 || limit > 100 || afterRunID < 0 {
		return ListView{}, fmt.Errorf("%w: limit must be 1..100", ErrUnavailable)
	}
	stored, err := service.Store.ListSkinRunsTx(ctx, query, limit, afterRunID)
	if err != nil {
		return ListView{}, err
	}
	views := make([]RunView, 0, len(stored))
	for _, run := range stored {
		compiled, err := compiledCatalogue(run.Definition)
		if err != nil {
			return ListView{}, err
		}
		views = append(views, viewOf(run, compiled))
	}
	page := ListView{Runs: views, Limit: limit}
	if len(views) == limit {
		page.After = views[len(views)-1].RunID
	}
	return page, nil
}

func prepare(definition skinrun.Definition, environment skinrun.Environment) (skinrun.Definition, skinrun.Compiled, error) {
	prepared := skinrun.ResolveArt(skinrun.Defaults(definition, environment), environment)
	prepared.RunID = 0
	compiled, err := skinrun.Compile(prepared, environment)
	if err != nil {
		return skinrun.Definition{}, skinrun.Compiled{}, err
	}
	return prepared, compiled, nil
}

func viewOf(stored skinrun.Stored, compiled skinrun.Compiled) RunView {
	view := RunView{
		RunID: stored.RunID, Template: stored.Definition.Template, ActivityID: stored.Definition.ActivityID,
		Name: stored.Definition.Name, SHA256: stored.SHA256, Definition: stored.Definition,
		Catalogue: compiled.Catalogue, MarketCatalogue: compiled.MarketCatalogue, StagedBy: stored.StagedBy,
	}
	if !stored.CreatedAt.IsZero() {
		created := stored.CreatedAt.UTC()
		view.CreatedAt = &created
	}
	if len(compiled.ClientTable) > 0 {
		view.ClientTableSHA256 = compiledTableSHA(compiled.ClientTable)
	}
	return view
}

func compiledTableSHA(table []byte) string {
	if len(table) == 0 {
		return ""
	}
	sum := sha256.Sum256(table)
	return hex.EncodeToString(sum[:])
}

// EnvironmentFromCatalogue joins the operator item catalogue with the probed
// art facts. ids are every item the definition names.
func EnvironmentFromCatalogue(document operatorcatalog.Document, ids []int64, probes map[string]skinrun.ArtProbe) skinrun.Environment {
	wanted := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		wanted[id] = struct{}{}
	}
	items := make(map[int64]skinrun.ItemFacts, len(ids))
	for _, entry := range document.Entries {
		if entry.ItemID == nil {
			continue
		}
		if _, found := wanted[*entry.ItemID]; !found {
			continue
		}
		subType := int64(0)
		if entry.SubType != nil {
			subType = *entry.SubType
		}
		itemType := int64(0)
		if entry.ItemType != nil {
			itemType = *entry.ItemType
		}
		items[*entry.ItemID] = skinrun.ItemFacts{ID: *entry.ItemID, Name: entry.Name, SubType: subType, ItemType: itemType, Exists: true}
	}
	return skinrun.Environment{Items: items, Art: probes}
}

// ItemIDs lists every item id a definition names.
func ItemIDs(definition skinrun.Definition) []int64 {
	seen := make(map[int64]struct{})
	out := make([]int64, 0, len(definition.Rows)*3)
	add := func(id int64) {
		if id <= 0 {
			return
		}
		if _, found := seen[id]; found {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	for _, row := range definition.Rows {
		add(row.SkinItemID)
		for _, item := range row.GiftItems {
			add(item.ItemID)
		}
	}
	for _, row := range definition.MarketRows {
		add(row.ItemID)
	}
	return out
}
