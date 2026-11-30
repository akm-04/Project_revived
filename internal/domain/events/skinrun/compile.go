package skinrun

import (
	"encoding/json"
	"fmt"
	"reflect"

	"gxb.local/backend/v2/internal/foundation/eventskinconsume"
)

// Patch kinds the builder emits. They are the otabuild patch kinds
// (internal/application/otabuild/patches.go); the builder adds no new kind.
const (
	PatchKindReplaceExact = "replace_exact"
	giftPatchPrefix       = "skinrun_gift_"
	labelPatchPrefix      = "skinrun_label_"
	overlayMember         = "overlay.lua"
)

// Patch is one client patch the run overlay carries: a replace_exact over the
// stock gift or translation row, pinned to the stock file's sha256.
type Patch struct {
	Name        string
	Target      string
	Kind        string
	Anchor      string
	Insert      []byte
	StockSHA256 string
}

// OverlayMember is the overlay file name inside every patch directory.
func (patch Patch) OverlayMember() string { return overlayMember }

// Compiled is the validated run's three outputs: the whole client table, the
// six stock-row patches and the backend catalogue; Atlas is the 1149 layout.
type Compiled struct {
	ClientTable []byte
	Patches     []Patch
	Catalogue   eventskinconsume.Catalog
	Atlas       AtlasPlan
}

// Compile validates the run (rule 4) and produces every output. It then
// recomputes the backend catalogue from the emitted client bytes and refuses
// unless both agree (rule 4's last clause).
func Compile(definition Definition, environment Environment) (Compiled, error) {
	if err := ValidateWithEnvironment(definition, environment); err != nil {
		return Compiled{}, err
	}
	return CompileStored(definition)
}

// CompileStored emits every output from a definition that already passed
// validation, as a staged run does. It re-checks the catalogue shape and the
// client/catalogue agreement, so a stored run can never drift.
func CompileStored(definition Definition) (Compiled, error) {
	template, err := ValidateCatalogue(definition)
	if err != nil {
		return Compiled{}, err
	}
	table := renderClientTable(template, definition.Rows)
	patches := make([]Patch, 0, len(template.Rows)*2)
	giftInserts := make(map[int64][]byte, len(template.Rows))
	for _, rowID := range template.Rows {
		row, found := definition.RowOf(rowID)
		if !found {
			return Compiled{}, refuse(ErrRowIDs, "RUN_ROW_IDS", "row %d is missing", rowID)
		}
		giftID, found := template.GiftID(rowID)
		if !found {
			return Compiled{}, refuse(ErrTemplate, "RUN_TEMPLATE_UNKNOWN", "row %d has no gift id", rowID)
		}
		insert := renderGiftRow(template, giftID, row.Name, row.GiftItems)
		giftInserts[giftID] = insert
		patches = append(patches, Patch{
			Name: giftPatchPrefix + fmt.Sprint(giftID), Target: template.GiftPath, Kind: PatchKindReplaceExact,
			Anchor: string(renderGiftRow(template, giftID, template.StockGiftRows[giftID].Description, stockGiftItems(template.StockGiftRows[giftID]))),
			Insert: insert, StockSHA256: template.StockGiftSHA256,
		})
	}
	for _, rowID := range template.Rows {
		key, found := template.LabelKey(rowID)
		if !found {
			return Compiled{}, refuse(ErrTemplate, "RUN_TEMPLATE_UNKNOWN", "row %d has no label key", rowID)
		}
		label, found := definition.Labels.LabelOf(rowID)
		if !found {
			return Compiled{}, refuse(ErrName, "RUN_LABEL", "row %d has no label", rowID)
		}
		stock, found := template.StockTranslations[key]
		if !found {
			return Compiled{}, refuse(ErrTemplate, "RUN_TEMPLATE_UNKNOWN", "label %s has no stock value", key)
		}
		patches = append(patches, Patch{
			Name: labelPatchPrefix + key, Target: template.TranslationPath, Kind: PatchKindReplaceExact,
			Anchor: string(renderTranslationRow(key, stock)), Insert: renderTranslationRow(key, label),
			StockSHA256: template.StockTranslationSHA256,
		})
	}
	compiled := Compiled{ClientTable: table, Patches: patches, Atlas: PlanAtlas(template)}
	intended, err := CatalogueOf(definition)
	if err != nil {
		return Compiled{}, err
	}
	recomputed, err := recomputeCatalogue(template, table, patches)
	if err != nil {
		return Compiled{}, err
	}
	if !reflect.DeepEqual(intended, recomputed) {
		return Compiled{}, refuse(ErrConsistency, "RUN_CONSISTENCY", "the emitted client table and the backend catalogue disagree")
	}
	compiled.Catalogue = recomputed
	return compiled, nil
}

// ValidateCompiled validates a run with its environment and returns its
// template.
func ValidateCompiled(definition Definition, environment Environment) (Template, error) {
	template, err := ValidateCatalogue(definition)
	if err != nil {
		return Template{}, err
	}
	if err := ValidateWithEnvironment(definition, environment); err != nil {
		return Template{}, err
	}
	return template, nil
}

// CatalogueOf builds the backend catalogue directly from the definition. The
// runtime 1149 child uses it to serve a pinned occurrence without a content
// revision lookup.
func CatalogueOf(definition Definition) (eventskinconsume.Catalog, error) {
	template, err := ValidateCatalogue(definition)
	if err != nil {
		return eventskinconsume.Catalog{}, err
	}
	rows := make([]eventskinconsume.Row, 0, len(template.Rows))
	for _, rowID := range template.Rows {
		row, found := definition.RowOf(rowID)
		if !found {
			return eventskinconsume.Catalog{}, refuse(ErrRowIDs, "RUN_ROW_IDS", "row %d is missing", rowID)
		}
		items := make([]eventskinconsume.Item, 0, len(row.GiftItems))
		for _, item := range row.GiftItems {
			items = append(items, eventskinconsume.Item{ItemID: item.ItemID, ItemNum: item.Num})
		}
		giftID, _ := template.GiftID(rowID)
		exclude := append([]int64{}, template.Exclude[rowID]...)
		rows = append(rows, eventskinconsume.Row{
			ID: row.ID, Name: row.Name, Consume: row.Consume, Exclude: exclude,
			GiftID: giftID, VIPLimit: row.VIPLimit, Items: items,
		})
	}
	catalogue := eventskinconsume.Catalog{
		SchemaVersion: 1, ContractID: eventskinconsume.ContractID, ActivityID: template.ActivityID,
		DefaultDays: eventskinconsume.DefaultDays, Rows: rows,
	}
	if err := catalogue.Validate(); err != nil {
		return eventskinconsume.Catalog{}, fmt.Errorf("%w: %v", ErrConsistency, err)
	}
	return catalogue, nil
}

// CheckCatalogue agrees with CatalogueOf; it is the read-path guard used after
// decoding a stored definition.
func CheckCatalogue(definition Definition, catalogue eventskinconsume.Catalog) error {
	intended, err := CatalogueOf(definition)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(intended, catalogue) {
		return refuse(ErrConsistency, "RUN_CONSISTENCY", "the stored catalogue differs from the stored definition")
	}
	return nil
}

// recomputeCatalogue parses the emitted client bytes back into a catalogue.
func recomputeCatalogue(template Template, table []byte, patches []Patch) (eventskinconsume.Catalog, error) {
	parsed, err := ParseClientTable(table)
	if err != nil {
		return eventskinconsume.Catalog{}, refuse(ErrConsistency, "RUN_CONSISTENCY", "the emitted client table is unreadable: %v", err)
	}
	tableRows, err := catalogueRowsFromTable(parsed)
	if err != nil {
		return eventskinconsume.Catalog{}, refuse(ErrConsistency, "RUN_CONSISTENCY", "the emitted client table is unreadable: %v", err)
	}
	itemsByGift := make(map[int64][]eventskinconsume.Item, len(patches))
	for _, patch := range patches {
		if patch.Kind != PatchKindReplaceExact || patch.Target != template.GiftPath {
			continue
		}
		giftID, _, items, err := parseGiftRow(template, patch.Insert)
		if err != nil {
			return eventskinconsume.Catalog{}, refuse(ErrConsistency, "RUN_CONSISTENCY", "the emitted gift row is unreadable: %v", err)
		}
		lines := make([]eventskinconsume.Item, 0, len(items))
		for _, item := range items {
			lines = append(lines, eventskinconsume.Item{ItemID: item.ItemID, ItemNum: item.Num})
		}
		itemsByGift[giftID] = lines
	}
	rows := make([]eventskinconsume.Row, 0, len(tableRows))
	for _, row := range tableRows {
		items, found := itemsByGift[row.GiftID]
		if !found {
			return eventskinconsume.Catalog{}, refuse(ErrConsistency, "RUN_CONSISTENCY", "gift %d has no emitted row", row.GiftID)
		}
		rows = append(rows, eventskinconsume.Row{
			ID: row.ID, Name: row.Name, Consume: row.Consume, Exclude: row.Exclude,
			GiftID: row.GiftID, VIPLimit: row.VIPLimit, Items: items,
		})
	}
	catalogue := eventskinconsume.Catalog{
		SchemaVersion: 1, ContractID: eventskinconsume.ContractID, ActivityID: template.ActivityID,
		DefaultDays: eventskinconsume.DefaultDays, Rows: rows,
	}
	if err := catalogue.Validate(); err != nil {
		return eventskinconsume.Catalog{}, refuse(ErrConsistency, "RUN_CONSISTENCY", "the recomputed catalogue is invalid: %v", err)
	}
	return catalogue, nil
}

func stockGiftItems(row StockGiftRow) []GiftItem {
	items := make([]GiftItem, 0, len(row.ItemIDs))
	for index, itemID := range row.ItemIDs {
		items = append(items, GiftItem{ItemID: itemID, Num: row.ItemNums[index]})
	}
	return items
}

// DefinitionBytes is the canonical stored document. Staging stores exactly
// these bytes and their sha256; a later read decodes them and re-checks the
// catalogue.
func DefinitionBytes(definition Definition) ([]byte, error) {
	return json.Marshal(definition)
}
