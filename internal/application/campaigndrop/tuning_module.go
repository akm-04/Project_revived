package campaigndrop

import (
	"gxb.local/backend/v2/internal/application/operator"
)

// Reads of the campaign drop overlay the CLI and GUI share.
const (
	ReadTuningGet       = "tuning.campaigndrop.get"
	ReadTuningStatus    = "tuning.campaigndrop.status"
	ReadTuningRevisions = "tuning.campaigndrop.revisions"
)

// TuningDocumentFields is the set payload and the GUI form.
func TuningDocumentFields() []operator.Field {
	defaults := FactoryDocument()
	return []operator.Field{
		operator.NewField("version", operator.FieldInt, false, "document version; only 1 is accepted").Bounded(1, 1).WithDefault(defaults.Version),
		operator.NewField("rows", operator.FieldArray, false, "campaign drop rows {scope: normal|elite, item_kinds: [positive item type ids], multiplier: 1..100}; empty item_kinds multiplies every kind").WithDefault(defaults.Rows),
	}
}

// Module is the campaign drop part of the tuning module
// (I11A_OPERATOR_COMMANDS_V1 ruling 10). It is merged onto combat's tuning
// module at composition, so the shared tuning card carries every overlay.
func (commands TuningCommands) Module() operator.Module {
	return operator.Module{
		ID:         "tuning",
		Title:      "Tuning overlays",
		Role:       operator.RoleRoot,
		LogChannel: "tuning",
		Commands: []operator.CommandSpec{
			{Name: CommandTuningSet, Class: operator.ClassLive, Help: "Replace the global campaign drop multiplier overlay; it affects the next fresh Normal or Elite drop roll.", Fields: TuningDocumentFields(), Handler: commands.setHandler},
			{Name: CommandTuningRestore, Class: operator.ClassLive, Help: "Write a past campaign drop revision as the next revision.", Fields: []operator.Field{
				operator.NewField("revision", operator.FieldInt, true, "history revision to restore").Bounded(1, maxTuningRevision),
			}, Handler: commands.restoreHandler},
			{Name: CommandTuningReset, Class: operator.ClassLive, Help: "Write the factory campaign drop document (no rows) as the next revision.", Handler: commands.resetHandler},
		},
		Reads: []operator.Read{
			{Name: ReadTuningGet, Help: "The campaign drop multiplier document in force with the revision, command and time that wrote it."},
			{Name: ReadTuningStatus, Help: "Alias of tuning.campaigndrop.get for the GUI card."},
			{Name: ReadTuningRevisions, Help: "Append-only campaign drop history, newest first, for the GUI restore list.", Fields: []operator.Field{
				operator.NewField("limit", operator.FieldInt, false, "history revisions to read").Bounded(1, MaxTuningRevisionLimit).WithDefault(DefaultTuningRevisionLimit),
			}},
		},
	}
}
