package skinshop

import (
	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/skinshop"
)

// Reads of the skin-shop overlay the CLI and GUI share.
const (
	ReadTuningGet       = "tuning.skinshop.get"
	ReadTuningStatus    = "tuning.skinshop.status"
	ReadTuningRevisions = "tuning.skinshop.revisions"
	ReadTuningCatalog   = "tuning.skinshop.catalog"
)

// TuningDocumentFields is the set payload and the GUI form. The writer replaces
// revision with the history revision it writes.
func TuningDocumentFields() []operator.Field {
	defaults := d.FactoryOverlay()
	return []operator.Field{
		operator.NewField("revision", operator.FieldInt, false, "document revision; a set replaces it with the history revision it writes").Bounded(0, maxTuningRevision).WithDefault(defaults.Revision),
		operator.NewField("mode", operator.FieldString, false, "stock_only (default), all_skins, manual or auto_rotate").WithDefault(defaults.Mode),
		operator.NewField("pinned", operator.FieldArray, false, "avartar_mall row ids the manual and auto_rotate modes always show").WithDefault(defaults.Pinned),
		operator.NewField("disabled", operator.FieldArray, false, "row ids hidden in every mode").WithDefault(defaults.Disabled),
		operator.NewField("global_discount", operator.FieldInt, false, "percent off every visible row, 0 to 90").Bounded(0, d.MaxDiscount).WithDefault(defaults.GlobalDiscount),
		operator.NewField("discount", operator.FieldObject, false, "per-row percent off overrides {row_id: 0..90}").WithDefault(defaults.Discount),
		operator.NewField("price", operator.FieldObject, false, "per-row price overrides in the row's currency {row_id: amount}").WithDefault(defaults.Price),
		operator.NewField("currency", operator.FieldObject, false, "per-row currency overrides {row_id: 2 crystal, 3 skin_coin, 9 old skin ticket, 10 skin_fragment}").WithDefault(defaults.Currency),
		operator.NewField("rotation", operator.FieldObject, false, "auto_rotate window {period_hours, seed, count}").WithDefault(defaults.Rotation),
	}
}

// Module is the skin-shop part of the tuning module
// (I11A_OPERATOR_COMMANDS_V1 ruling 10). It is merged onto combat's tuning
// module at composition, so the shared tuning card carries every overlay.
func (commands TuningCommands) Module() operator.Module {
	return operator.Module{
		ID:         "tuning",
		Title:      "Tuning overlays",
		Role:       operator.RoleRoot,
		LogChannel: "tuning",
		Commands: []operator.CommandSpec{
			{Name: CommandTuningSet, Class: operator.ClassLive, Help: "Replace the global skin-shop overlay; it affects the next MID 2980 read and MID 2981 purchase.", Fields: TuningDocumentFields(), Handler: commands.setHandler},
			{Name: CommandTuningRestore, Class: operator.ClassLive, Help: "Write a past skin-shop revision as the next revision.", Fields: []operator.Field{
				operator.NewField("revision", operator.FieldInt, true, "history revision to restore").Bounded(1, maxTuningRevision),
			}, Handler: commands.restoreHandler},
			{Name: CommandTuningReset, Class: operator.ClassLive, Help: "Write the factory skin-shop document (stock rows only, no overrides) as the next revision.", Handler: commands.resetHandler},
		},
		Reads: []operator.Read{
			{Name: ReadTuningGet, Help: "The skin-shop overlay in force with the revision, command and time that wrote it."},
			{Name: ReadTuningStatus, Help: "Alias of tuning.skinshop.get for the GUI card."},
			{Name: ReadTuningRevisions, Help: "Append-only skin-shop history, newest first, for the GUI restore list.", Fields: []operator.Field{
				operator.NewField("limit", operator.FieldInt, false, "history revisions to read").Bounded(1, MaxTuningRevisionLimit).WithDefault(DefaultTuningRevisionLimit),
			}},
			{Name: ReadTuningCatalog, Help: "Every compiled skin-shop row with its stock price, the overlay in force at the read instant and the auto-rotate window."},
		},
	}
}
