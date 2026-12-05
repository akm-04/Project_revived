package skinrun

import (
	"errors"
	"regexp"
)

var sha256Pattern = regexp.MustCompile("^[0-9a-f]{64}$")

// Validate applies rule 4's catalogue clauses to one run definition and
// refuses with a named reason. Art facts need ValidateWithEnvironment.
func Validate(definition Definition) error {
	_, err := ValidateCatalogue(definition)
	return err
}

// ValidateCatalogue applies the rule 4 clauses that do not need item or art
// facts. A stored run uses it on every read.
func ValidateCatalogue(definition Definition) (Template, error) {
	template, err := TemplateOf(definition.Template)
	if err != nil {
		return Template{}, refuse(ErrTemplate, "RUN_TEMPLATE_UNKNOWN", "template %q is not registered", definition.Template)
	}
	if definition.ActivityID != template.ActivityID {
		return Template{}, refuse(ErrTemplate, "RUN_TEMPLATE_UNKNOWN", "activity %d is not template %s's activity %d", definition.ActivityID, template.ID, template.ActivityID)
	}
	if template.CodeOnly {
		if err := validateMarketShape(definition); err != nil {
			return Template{}, err
		}
		if !validText(definition.Name, MaxNameRunes) {
			return Template{}, refuse(ErrName, "RUN_NAME", "the run name is empty or longer than %d characters", MaxNameRunes)
		}
		return template, nil
	}
	if err := validateRowsShape(definition, template); err != nil {
		return Template{}, err
	}
	if !validText(definition.Name, MaxNameRunes) {
		return Template{}, refuse(ErrName, "RUN_NAME", "the run name is empty or longer than %d characters", MaxNameRunes)
	}
	if err := validateLabels(definition, template); err != nil {
		return Template{}, err
	}
	return template, nil
}

// ValidateWithEnvironment applies all of rule 4, including the skin, gift and
// art facts the caller looked up.
func ValidateWithEnvironment(definition Definition, environment Environment) error {
	template, err := ValidateCatalogue(definition)
	if err != nil {
		return err
	}
	if template.CodeOnly {
		return validateMarketItems(definition, environment)
	}
	if err := validateSkins(definition, environment); err != nil {
		return err
	}
	if err := validateGifts(definition, environment); err != nil {
		return err
	}
	if definition.BundleFromBoth() {
		if err := validateBundle(definition); err != nil {
			return err
		}
	}
	return validateArt(definition, template, environment)
}

func validateMarketShape(definition Definition) error {
	if len(definition.Rows) != 0 {
		return refuse(ErrRowIDs, "RUN_ROW_IDS", "the academy_market template takes no skin rows, got %d", len(definition.Rows))
	}
	if definition.Art != (Art{}) {
		return refuse(ErrArt, "RUN_ART", "the academy_market template takes no art")
	}
	if definition.Labels != (Labels{}) {
		return refuse(ErrName, "RUN_LABEL", "the academy_market template takes no labels")
	}
	if len(definition.MarketRows) < 1 || len(definition.MarketRows) > MaxMarketSlots {
		return refuse(ErrRowIDs, "RUN_ROW_IDS", "the run needs 1..%d market slots, got %d", MaxMarketSlots, len(definition.MarketRows))
	}
	for index, row := range definition.MarketRows {
		expected := int64(index + 1)
		if row.ID != expected {
			return refuse(ErrRowIDs, "RUN_ROW_IDS", "market slot %d is id %d, the slot order must be contiguous from 1", index+1, row.ID)
		}
		if row.ItemID <= 0 {
			return refuse(ErrGiftItem, "RUN_GIFT_ITEM", "market slot %d has no item", row.ID)
		}
		if !validText(row.Name, MaxMarketRowNameRunes) {
			return refuse(ErrName, "RUN_ROW_NAME", "market slot %d name is empty or invalid", row.ID)
		}
		if row.Num <= 0 || row.Num > MaxMarketNum {
			return refuse(ErrRowIDs, "RUN_ROW_NUM", "market slot %d num %d is not in 1..%d", row.ID, row.Num, MaxMarketNum)
		}
		if row.Price <= 0 || row.Price > MaxMarketPrice {
			return refuse(ErrRowIDs, "RUN_ROW_PRICE", "market slot %d price %d is not in 1..%d", row.ID, row.Price, MaxMarketPrice)
		}
		if row.PersonalLimit != -1 && row.PersonalLimit <= 0 {
			return refuse(ErrRowIDs, "RUN_ROW_LIMIT", "market slot %d personal_limit %d is neither -1 nor positive", row.ID, row.PersonalLimit)
		}
		if row.AllserverLimit != -1 && row.AllserverLimit <= 0 {
			return refuse(ErrRowIDs, "RUN_ROW_LIMIT", "market slot %d allserver_limit %d is neither -1 nor positive", row.ID, row.AllserverLimit)
		}
		if row.PersonalLimit > 0 && row.AllserverLimit > 0 && row.PersonalLimit > row.AllserverLimit {
			return refuse(ErrRowIDs, "RUN_ROW_LIMIT", "market slot %d personal_limit %d exceeds allserver_limit %d", row.ID, row.PersonalLimit, row.AllserverLimit)
		}
	}
	return nil
}

func validateMarketItems(definition Definition, environment Environment) error {
	for _, row := range definition.MarketRows {
		facts, found := environment.Item(row.ItemID)
		if row.Hero {
			// The operator catalogue intentionally has no PARTNER_ENTITY rows
			// (internal/application/i5/grant_lock_plan.go), so a hero slot is
			// present in the run but absent from the item lookup. Its item id is
			// the client hero id the runtime grant resolves.
			if found && facts.ItemType == -1 {
				continue
			}
			if _, known := environment.Heroes[row.ItemID]; known {
				continue
			}
			return refuse(ErrGiftItem, "RUN_GIFT_ITEM", "hero item id %d is unknown", row.ItemID)
		}
		if !found {
			return refuse(ErrGiftItem, "RUN_GIFT_ITEM", "market slot %d item %d is not in the item catalogue", row.ID, row.ItemID)
		}
		if facts.ItemType == -1 {
			return refuse(ErrGiftItem, "RUN_GIFT_ITEM", "market slot %d item %d hero flag %v does not match the catalogue", row.ID, row.ItemID, row.Hero)
		}
	}
	return nil
}

func validateRowsShape(definition Definition, template Template) error {
	if len(definition.Rows) != len(template.Rows) {
		return refuse(ErrRowIDs, "RUN_ROW_IDS", "the template needs %d rows, got %d", len(template.Rows), len(definition.Rows))
	}
	seen := make(map[int64]struct{}, len(definition.Rows))
	for index, row := range definition.Rows {
		expected := template.Rows[index]
		if row.ID != expected {
			return refuse(ErrRowIDs, "RUN_ROW_IDS", "row %d is id %d, the template order is %v", index+1, row.ID, template.Rows)
		}
		seen[row.ID] = struct{}{}
		if row.Consume <= 0 || row.Consume > MaxConsume {
			return refuse(ErrRowIDs, "RUN_ROW_PRICE", "row %d consume %d is not a positive price", row.ID, row.Consume)
		}
		if row.VIPLimit < 0 {
			return refuse(ErrRowIDs, "RUN_ROW_VIP", "row %d vip_limit %d is negative", row.ID, row.VIPLimit)
		}
		if !validText(row.Name, MaxNameRunes) {
			return refuse(ErrName, "RUN_ROW_NAME", "row %d name is empty or invalid", row.ID)
		}
	}
	for _, rowID := range template.Rows {
		if _, found := seen[rowID]; !found {
			return refuse(ErrRowIDs, "RUN_ROW_IDS", "row id %d is missing", rowID)
		}
	}
	return nil
}

func validateSkins(definition Definition, environment Environment) error {
	var leftSkin, rightSkin int64
	for _, row := range definition.Rows {
		switch row.ID {
		case 1:
			leftSkin = row.SkinItemID
		case 3:
			rightSkin = row.SkinItemID
		default:
			if row.SkinItemID != 0 {
				return refuse(ErrSkinItem, "RUN_SKIN_ITEM", "row %d must not carry a skin item", row.ID)
			}
			continue
		}
		if row.SkinItemID <= 0 {
			return refuse(ErrSkinItem, "RUN_SKIN_ITEM", "row %d has no skin item", row.ID)
		}
		facts, found := environment.Item(row.SkinItemID)
		if !found || facts.SubType != SkinItemSubType {
			return refuse(ErrSkinItem, "RUN_SKIN_ITEM", "item %d (row %d) is not a skin item (sub_type %d)", row.SkinItemID, row.ID, SkinItemSubType)
		}
	}
	if leftSkin == 0 || rightSkin == 0 {
		return refuse(ErrSkinItem, "RUN_SKIN_ITEM", "both side rows need a skin item")
	}
	if leftSkin == rightSkin {
		return refuse(ErrSkinPair, "RUN_SKIN_PAIR", "both sides use skin item %d", leftSkin)
	}
	return nil
}

func validateGifts(definition Definition, environment Environment) error {
	for _, row := range definition.Rows {
		if len(row.GiftItems) == 0 {
			return refuse(ErrGiftItem, "RUN_GIFT_ITEM", "row %d has no gift item", row.ID)
		}
		seen := make(map[int64]struct{}, len(row.GiftItems))
		for _, item := range row.GiftItems {
			if item.ItemID <= 0 || item.Num <= 0 {
				return refuse(ErrGiftItem, "RUN_GIFT_ITEM", "row %d gift line %d x%d is invalid", row.ID, item.ItemID, item.Num)
			}
			if _, duplicate := seen[item.ItemID]; duplicate {
				return refuse(ErrGiftItem, "RUN_GIFT_ITEM", "row %d lists item %d twice", row.ID, item.ItemID)
			}
			seen[item.ItemID] = struct{}{}
			if _, found := environment.Item(item.ItemID); !found {
				return refuse(ErrGiftItem, "RUN_GIFT_ITEM", "row %d gift item %d is not in the item catalogue", row.ID, item.ItemID)
			}
		}
	}
	return nil
}

func validateBundle(definition Definition) error {
	left, leftFound := definition.RowOf(1)
	right, rightFound := definition.RowOf(3)
	bundle, bundleFound := definition.RowOf(2)
	if !leftFound || !rightFound || !bundleFound {
		return refuse(ErrRowIDs, "RUN_ROW_IDS", "the run needs rows 1, 2 and 3")
	}
	expected := unionGift(left.GiftItems, right.GiftItems)
	if !sameGiftLines(bundle.GiftItems, expected) {
		return refuse(ErrBundleGift, "RUN_BUNDLE_GIFT", "row 2 gift is not the union of rows 1 and 3: got %v, want %v", bundle.GiftItems, expected)
	}
	return nil
}

func sameGiftLines(actual, expected []GiftItem) bool {
	if len(actual) != len(expected) {
		return false
	}
	counts := make(map[int64]int64, len(expected))
	for _, item := range expected {
		counts[item.ItemID] += item.Num
	}
	for _, item := range actual {
		counts[item.ItemID] -= item.Num
		if counts[item.ItemID] < 0 {
			return false
		}
	}
	for _, remainder := range counts {
		if remainder != 0 {
			return false
		}
	}
	return true
}

func validateLabels(definition Definition, template Template) error {
	for _, rowID := range template.Rows {
		label, found := definition.Labels.LabelOf(rowID)
		if !found || !validText(label, MaxNameRunes) {
			return refuse(ErrName, "RUN_LABEL", "row %d label is empty or invalid", rowID)
		}
	}
	return nil
}

func validateArt(definition Definition, template Template, environment Environment) error {
	for _, role := range Roles {
		ref, _ := definition.Art.RefOf(role)
		if (ref.Media == "") == (ref.Path == "") {
			return refuse(ErrArt, "RUN_ART", "art %s needs exactly one of media or path", role)
		}
		expected := artSize(template, role)
		if expected.Width > 0 && (ref.Width != expected.Width || ref.Height != expected.Height) {
			return refuse(ErrArt, "RUN_ART", "art %s is %dx%d, the template needs %dx%d", role, ref.Width, ref.Height, expected.Width, expected.Height)
		}
		if ref.Width <= 0 || ref.Height <= 0 {
			return refuse(ErrArt, "RUN_ART", "art %s has no probed size", role)
		}
		if !sha256Pattern.MatchString(ref.SHA256) {
			return refuse(ErrArt, "RUN_ART", "art %s has no probed sha256", role)
		}
		probe, found := environment.ArtProbe(role)
		if !found || !probe.Decoded {
			return refuse(ErrArt, "RUN_ART", "art %s does not decode as a PNG", role)
		}
		if probe.SHA256 != ref.SHA256 || probe.Width != ref.Width || probe.Height != ref.Height {
			return refuse(ErrArt, "RUN_ART", "art %s changed since it was probed", role)
		}
	}
	return nil
}

func artSize(template Template, role string) Size {
	switch role {
	case RoleLeft, RoleRight:
		return template.PersonFrame
	case RoleTab:
		return template.TabFrame
	case RoleSelectedTab:
		return template.SelectedTabFrame
	default:
		return Size{}
	}
}

// IsRefusal reports whether err is one named rule 4 refusal.
func IsRefusal(err error) bool {
	var refusal *Refusal
	return errors.As(err, &refusal)
}
