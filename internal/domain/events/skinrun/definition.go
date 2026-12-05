package skinrun

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"unicode"
	"unicode/utf8"
)

// Named refusals. Every validation failure wraps exactly one of them, so the
// operator command can name the rule that refused the run (rule 4).
var (
	ErrTemplate    = errors.New("skinrun: template unknown")
	ErrRowIDs      = errors.New("skinrun: row ids do not match the template")
	ErrSkinItem    = errors.New("skinrun: a skin item is not a skin")
	ErrSkinPair    = errors.New("skinrun: the two skins must differ")
	ErrGiftItem    = errors.New("skinrun: a gift item is unknown or invalid")
	ErrBundleGift  = errors.New("skinrun: the bundle gift is not the union of the two rows")
	ErrArt         = errors.New("skinrun: art is missing, unreadable or the wrong size")
	ErrName        = errors.New("skinrun: a name or label is empty or too long")
	ErrConsistency = errors.New("skinrun: the client table and the catalogue disagree")
	ErrInvalid     = errors.New("skinrun: invalid run definition")
)

// Refusal is one named rule 4 refusal. Code is stable for the operator reply.
type Refusal struct {
	Code    string
	Message string
	rule    error
}

func (refusal *Refusal) Error() string { return refusal.Code + ": " + refusal.Message }

// Unwrap exposes the rule sentinel for errors.Is.
func (refusal *Refusal) Unwrap() error { return refusal.rule }

func refuse(rule error, code, format string, args ...any) error {
	return &Refusal{Code: code, Message: fmt.Sprintf(format, args...), rule: rule}
}

// GiftItem is one gift line of a run row.
type GiftItem struct {
	ItemID int64 `json:"item_id"`
	Num    int64 `json:"num"`
}

// ArtRef is one run picture: an operatormedia item or an allow-listed file of
// the configured res tree, never a free path. SHA256 and the dimensions are the
// probed bytes at stage time, so a later media overwrite cannot silently change
// a staged run.
type ArtRef struct {
	Media  string `json:"media,omitempty"`
	Path   string `json:"path,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

// Reference returns the operator-facing reference, empty when neither kind is
// set.
func (ref ArtRef) Reference() string {
	if ref.Media != "" {
		return "media:" + ref.Media
	}
	if ref.Path != "" {
		return "path:" + ref.Path
	}
	return ""
}

// Art is the five picture slots of one run.
type Art struct {
	Background  ArtRef `json:"background"`
	Left        ArtRef `json:"left"`
	Right       ArtRef `json:"right"`
	Tab         ArtRef `json:"tab"`
	SelectedTab ArtRef `json:"selected_tab"`
}

// RefOf returns the slot of one role.
func (art Art) RefOf(role string) (ArtRef, bool) {
	switch role {
	case RoleBackground:
		return art.Background, true
	case RoleLeft:
		return art.Left, true
	case RoleRight:
		return art.Right, true
	case RoleTab:
		return art.Tab, true
	case RoleSelectedTab:
		return art.SelectedTab, true
	default:
		return ArtRef{}, false
	}
}

// Labels are the three button translation values, derived from the row names
// unless the operator overrides them (rule 3 default).
type Labels struct {
	Left  string `json:"left"`
	Mid   string `json:"mid"`
	Right string `json:"right"`
}

// LabelOf returns one label by row id.
func (labels Labels) LabelOf(rowID int64) (string, bool) {
	switch rowID {
	case 1:
		return labels.Left, true
	case 2:
		return labels.Mid, true
	case 3:
		return labels.Right, true
	default:
		return "", false
	}
}

// MarketRow is one activity_market_item slot of an academy_market run.
type MarketRow struct {
	ID             int64  `json:"id"`
	ItemID         int64  `json:"item_id"`
	Name           string `json:"name"`
	Num            int64  `json:"num"`
	Price          int64  `json:"price"`
	PersonalLimit  int64  `json:"personal_limit"`
	AllserverLimit int64  `json:"allserver_limit"`
	Hero           bool   `json:"hero,omitempty"`
}

// Row is one activity_skin_consume_set row of the run.
type Row struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	SkinItemID int64      `json:"skin_item_id,omitempty"`
	Consume    int64      `json:"consume"`
	VIPLimit   int64      `json:"vip_limit"`
	GiftItems  []GiftItem `json:"gift_items"`
}

// Definition is the one immutable run document (rule 3). Edits create a new
// run id; a staged definition is never rewritten.
type Definition struct {
	RunID      int64       `json:"run_id,omitempty"`
	Template   string      `json:"template"`
	ActivityID int64       `json:"activity_id"`
	Name       string      `json:"name"`
	Rows       []Row       `json:"rows"`
	MarketRows []MarketRow `json:"market_rows,omitempty"`
	Labels     Labels      `json:"labels"`
	Art        Art         `json:"art"`
	// BundleEqualsBoth is rule 3's default. nil and true require the bundle
	// gift to be the union of rows 1 and 3; false means the operator unticked
	// it and a different bundle gift is allowed.
	BundleEqualsBoth *bool `json:"bundle_equals_both,omitempty"`
}

// BundleFromBoth reports the rule 3 tick, defaulting to true.
func (definition Definition) BundleFromBoth() bool {
	return definition.BundleEqualsBoth == nil || *definition.BundleEqualsBoth
}

// RowOf returns one run row by id.
func (definition Definition) RowOf(rowID int64) (Row, bool) {
	for _, row := range definition.Rows {
		if row.ID == rowID {
			return row, true
		}
	}
	return Row{}, false
}

// ItemFacts is the item catalogue knowledge validation needs: existence, the
// client item name and the consumable sub_type.
type ItemFacts struct {
	ID       int64
	Name     string
	SubType  int64
	ItemType int64
	Exists   bool
}

// ArtProbe is the decoded fact of one art reference, produced by the caller
// with image/png. Decoded false means the bytes are not a readable PNG.
type ArtProbe struct {
	Role    string
	SHA256  string
	Width   int
	Height  int
	Decoded bool
}

// Environment is the pure lookup validation takes. The application fills it
// from the operator catalogue, the hero catalogue and a PNG decode; tests fill
// it with a map.
type Environment struct {
	Items map[int64]ItemFacts
	// Heroes maps a hero table id to its client name. The operator catalogue
	// has no PARTNER_ENTITY rows, so a goods slot's hero id is proved here.
	Heroes map[int64]string
	Art    map[string]ArtProbe
}

// Item returns one item fact.
func (environment Environment) Item(id int64) (ItemFacts, bool) {
	facts, found := environment.Items[id]
	return facts, found && facts.Exists
}

// ArtProbe returns one role's probe.
func (environment Environment) ArtProbe(role string) (ArtProbe, bool) {
	probe, found := environment.Art[role]
	return probe, found
}

// ParseDefinition decodes the one strict JSON value an operator submits.
func ParseDefinition(raw []byte) (Definition, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var definition Definition
	if err := decoder.Decode(&definition); err != nil {
		return Definition{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err == nil {
		return Definition{}, fmt.Errorf("%w: trailing data after the run definition", ErrInvalid)
	}
	return definition, nil
}

// Defaults fills rule 3's defaults the GUI and the CLI leave to the server:
// the row names, the three labels, the bundle gift union and the current
// background. It never overwrites an explicit operator value.
func Defaults(definition Definition, environment Environment) Definition {
	template, err := TemplateOf(definition.Template)
	if err != nil {
		return definition
	}
	if template.CodeOnly {
		return marketDefaults(definition, environment)
	}
	out := definition
	out.Rows = make([]Row, len(definition.Rows))
	copy(out.Rows, definition.Rows)
	for index := range out.Rows {
		row := &out.Rows[index]
		if row.Name != "" {
			continue
		}
		facts, _ := environment.Item(row.SkinItemID)
		row.Name = template.DefaultRowName(row.ID, facts.Name)
	}
	if out.Labels.Left == "" && len(out.Rows) > 0 {
		out.Labels.Left = out.Rows[0].Name
	}
	if out.Labels.Right == "" && len(out.Rows) > 2 {
		out.Labels.Right = out.Rows[2].Name
	}
	if out.Labels.Mid == "" {
		out.Labels.Mid = template.StockMIDLabel
	}
	if out.BundleFromBoth() {
		if bundle, found := out.RowOf(2); found && len(bundle.GiftItems) == 0 {
			if left, leftFound := out.RowOf(1); leftFound {
				if right, rightFound := out.RowOf(3); rightFound {
					bundle.GiftItems = unionGift(left.GiftItems, right.GiftItems)
					for index := range out.Rows {
						if out.Rows[index].ID == 2 {
							out.Rows[index].GiftItems = bundle.GiftItems
						}
					}
				}
			}
		}
	}
	if out.Art.Background.Reference() == "" {
		out.Art.Background = ArtRef{Path: template.DefaultBackgroundPath}
	}
	return out
}

// ResolveArt writes each slot's probed sha256 and dimensions into the
// definition, so a staged run carries the exact bytes it was validated with.
// A missing probe leaves the slot unresolved and validation refuses it.
func ResolveArt(definition Definition, environment Environment) Definition {
	if template, err := TemplateOf(definition.Template); err == nil && template.CodeOnly {
		return definition
	}
	out := definition
	set := func(ref *ArtRef, role string) {
		probe, found := environment.ArtProbe(role)
		if !found {
			return
		}
		ref.SHA256 = probe.SHA256
		ref.Width = probe.Width
		ref.Height = probe.Height
	}
	set(&out.Art.Background, RoleBackground)
	set(&out.Art.Left, RoleLeft)
	set(&out.Art.Right, RoleRight)
	set(&out.Art.Tab, RoleTab)
	set(&out.Art.SelectedTab, RoleSelectedTab)
	return out
}

// marketDefaults fills the market run name and each row's item name and hero
// flag. It never overwrites an explicit operator value.
func marketDefaults(definition Definition, environment Environment) Definition {
	out := definition
	if out.Name == "" {
		out.Name = DefaultAcademyMarketName
	}
	out.MarketRows = append([]MarketRow(nil), definition.MarketRows...)
	for index := range out.MarketRows {
		row := &out.MarketRows[index]
		if facts, found := environment.Item(row.ItemID); found {
			if row.Name == "" {
				row.Name = facts.Name
			}
			if facts.ItemType == -1 {
				row.Hero = true
			}
			continue
		}
		if row.Hero && row.Name == "" {
			if heroName, found := environment.Heroes[row.ItemID]; found {
				row.Name = heroName
			}
		}
	}
	return out
}

// unionGift merges two gift lists by item id: row 1's order first, then the
// ids only row 3 carries; a shared id sums its count.
func unionGift(left, right []GiftItem) []GiftItem {
	out := make([]GiftItem, 0, len(left)+len(right))
	index := make(map[int64]int, len(left))
	for _, item := range left {
		index[item.ItemID] = len(out)
		out = append(out, item)
	}
	for _, item := range right {
		if position, found := index[item.ItemID]; found {
			out[position].Num += item.Num
			continue
		}
		index[item.ItemID] = len(out)
		out = append(out, item)
	}
	return out
}

func validText(text string, maxRunes int) bool {
	if text == "" || !utf8.ValidString(text) {
		return false
	}
	if utf8.RuneCountInString(text) > maxRunes {
		return false
	}
	for _, character := range text {
		if unicode.IsControl(character) {
			return false
		}
		if character == '"' || character == '\\' {
			return false
		}
	}
	return true
}
