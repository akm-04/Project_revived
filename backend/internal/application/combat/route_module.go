package combat

import (
	"gxb.local/backend/v2/internal/application/operator"
	d "gxb.local/backend/v2/internal/domain/combat"
)

// maxRouteRevision bounds the restore field; history revisions are small
// sequence numbers, so the bound only keeps the GUI numeric field finite.
const maxRouteRevision int64 = 1 << 62

// Module is the tuning module's combat route commands (I11A_OPERATOR_COMMANDS_V1
// ruling 10) and the shared route status read. Its handlers are combat's; the
// module only groups the overlay commands for the CLI and GUI.
func (commands RouteCommands) Module() operator.Module {
	return operator.Module{
		ID:         "tuning",
		Title:      "Tuning overlays",
		Role:       operator.RoleRoot,
		LogChannel: "tuning",
		Screen:     operator.Screen{Tab: "Tuning", Columns: []string{"revision", "mode", "configured", "effective"}},
		Defaults:   &operator.Defaults{Values: operator.DefaultValues(RouteTuningFields()), ResetCommand: CommandRouteReset},
		Commands: []operator.CommandSpec{
			{Name: CommandRouteSet, Class: operator.ClassLive, Help: "Replace the global combat route document; it affects only new issues.", Fields: RouteTuningFields(), Handler: commands.setHandler},
			{Name: CommandRouteRestore, Class: operator.ClassLive, Help: "Write a past combat route revision as the next revision.", Fields: []operator.Field{
				operator.NewField("revision", operator.FieldInt, true, "history revision to restore").Bounded(1, maxRouteRevision),
			}, Handler: commands.restoreHandler},
			{Name: CommandRouteReset, Class: operator.ClassLive, Help: "Write the factory combat route document as the next revision.", Handler: commands.resetHandler},
		},
		Reads: []operator.Read{
			{Name: ReadRouteStatus, Help: "Configured and effective battle route per mode with its registration source and bench policy, the global fallback, the entries the registry no longer recognises, process-local AUTO state and last admission refusals; within job retention the NONE failures and SERVER fallbacks with their last reasons appear when the job table exists."},
			{Name: ReadRouteRevisions, Help: "Append-only route tuning history, newest first, for the GUI restore list.", Fields: []operator.Field{
				operator.NewField("limit", operator.FieldInt, false, "history revisions to read").Bounded(1, MaxRouteRevisionLimit).WithDefault(DefaultRouteRevisionLimit),
			}},
		},
	}
}

// RouteTuningFields is the set payload and the GUI form: every ruling 4 field
// with its factory default and inclusive bounds.
func RouteTuningFields() []operator.Field {
	defaults := d.DefaultRouteTuning()
	return []operator.Field{
		operator.NewField("version", operator.FieldInt, false, "document version; only 1 is accepted").Bounded(d.RouteTuningVersion, d.RouteTuningVersion).WithDefault(d.RouteTuningVersion),
		operator.NewField("default", operator.FieldString, false, "route for a capable mode without an explicit entry").WithEnum(string(d.RouteServer), string(d.RouteClient), string(d.RouteAuto)).WithDefault(string(defaults.Default)),
		operator.NewField("fallback", operator.FieldString, false, "what a failed client battle does: NONE fails the fight visibly, SERVER re-runs it on the server").WithEnum(string(d.RouteFallbackNone), string(d.RouteFallbackServer)).WithDefault(string(defaults.Fallback)),
		operator.NewField("modes", operator.FieldObject, false, `explicit entries {MODE_KEY: "SERVER"|"CLIENT"|"AUTO"}; only CLIENT_CAPABLE modes are accepted`).WithDefault(defaults.Modes),
		operator.NewField("job_deadline_seconds", operator.FieldInt, false, "validity of a client battle job").Bounded(d.MinJobDeadlineSeconds, d.MaxJobDeadlineSeconds).WithDefault(defaults.JobDeadlineSeconds),
		operator.NewField("auto", operator.FieldObject, false, "AUTO thresholds").WithDefault(defaults.Auto),
		operator.NewField("verify", operator.FieldString, false, "optional verifier").WithEnum(string(d.VerifyOff), string(d.VerifySample), string(d.VerifyAll)).WithDefault(string(defaults.Verify)),
		operator.NewField("verify_permille", operator.FieldInt, false, "sample rate of the optional verifier").Bounded(d.MinVerifyPermille, d.MaxVerifyPermille).WithDefault(defaults.VerifyPermille),
	}
}
