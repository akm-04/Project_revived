package operator

// PlayerModule is the player module (I11A_OPERATOR_COMMANDS_V1 N3): the two
// bounded player reads and the player rename command (G53).
func PlayerModule() Module {
	return Module{
		ID:         "player",
		Title:      "Players",
		Role:       RoleRoot,
		LogChannel: "player",
		Screen:     Screen{Tab: "Players", Columns: []string{"player_id", "name", "level", "logical_server_id", "last_login"}},
		Commands: []CommandSpec{
			{Name: "player.rename", Class: ClassLive, Help: "Rename one player with the game's name rules; no rename cost is charged. The audit keeps the old and new name.", Fields: []Field{
				NewField("player_id", FieldInt, true, "player id"),
				NewField("name", FieldString, true, "2 to 16 characters; banned words are refused"),
			}},
		},
		Reads: []Read{
			{Name: "player.find", Help: "Find players by uid or name prefix.", Fields: []Field{
				NewField("uid", FieldString, false, "exact account uid"),
				NewField("name_prefix", FieldString, false, "player name prefix"),
				NewField("server_id", FieldInt, false, "logical server id filter"),
				NewField("limit", FieldInt, false, "page size").Bounded(1, maxPlayerFindLimit),
			}, AnyOf: []string{"uid", "name_prefix"}},
			{Name: "player.summary", Help: "Identity and wallet facts of one player.", Fields: []Field{
				NewField("player_id", FieldInt, true, "player id"),
			}},
			{Name: "player.inventory", Help: "Bag stacks, scalar currencies and temporal resources of one player; stacks are capped at 2000.", Fields: []Field{
				NewField("player_id", FieldInt, true, "player id"),
			}},
		},
	}
}

// ServerModule is the backend's server module (OPERATOR_GUI_V2 design item 1,
// S5). Its process commands are the agent's, merged into this module by id.
func ServerModule() Module {
	return Module{
		ID:         ModServer,
		Title:      "Server",
		Role:       RoleRoot,
		LogChannel: "server",
		Screen:     Screen{Tab: "Server", Columns: []string{"server_id", "name", "open", "online_count", "time_zone"}},
		Commands: []CommandSpec{
			{Name: "server.rename", Class: ClassLive, Help: "Rename registered logical servers; the client server-select popup and server.list read the new names. Send either server_id+name or names.", Fields: []Field{
				NewField("server_id", FieldInt, false, "logical server id for the single form").Bounded(1, 999_999_999),
				NewField("name", FieldString, false, "single form: 1 to 16 display characters; a non-ASCII character counts as two"),
				NewField("names", FieldArray, false, "batch form: [{server_id, name}], one transaction, all or nothing"),
			}},
			{Name: "server.create", Class: ClassLive, Help: "Create the next logical server with the same bootstrap the seeded servers have. A visible server appears in the client server list (MID 18) at once; an invisible one stays provisioned. Its time zone is fixed at creation (GMT+8 05:00 today).", Fields: []Field{
				NewField("name", FieldString, true, "1 to 16 display characters; a non-ASCII character counts as two"),
				NewField("visible", FieldBool, true, "true lists the server in MID 18 and admits logins; false keeps it provisioned"),
			}},
			{Name: "server.retire", Class: ClassMaintenance, Help: "Retire a logical server: take a backup.snapshot first on the Backups page (kind pre-delete), then run this. It hides the server from MID 18, stops new logins to it and keeps every player row. Refused when it would leave fewer than 4 visible servers. Send server_id and confirm_name (the server's current name).", Fields: []Field{
				NewField("server_id", FieldInt, true, "logical server id").Bounded(1, 999_999_999),
				NewField("confirm_name", FieldString, true, "the server's current name, typed exactly"),
			}},
		},
		Reads: []Read{
			{Name: "server.list", Help: "Registered logical servers with their live session count."},
		},
	}
}

// OperatorModule is the operator module (audit and bulk progress). Its two
// reads are the only operator-tool state that comes from the bus itself.
func OperatorModule() Module {
	return Module{
		ID:         "operator",
		Title:      "Operator",
		Role:       RoleRoot,
		LogChannel: "operator",
		Screen:     Screen{Tab: "Audit", Columns: []string{"created_at", "module_command", "principal", "state", "semantic_key"}},
		Reads: []Read{
			{Name: "operator.audit.list", Help: "Newest first audit rows: the command bus (source=commands) or the admin and restore trail (source=admin).", Fields: []Field{
				NewField("source", FieldString, false, "commands (default) or admin").WithEnum("commands", "admin"),
				NewField("from", FieldString, false, "RFC3339 lower bound"),
				NewField("to", FieldString, false, "RFC3339 upper bound"),
				NewField("module", FieldString, false, "module or module.command filter"),
				NewField("principal", FieldString, false, "operator principal filter"),
				NewField("semantic_key", FieldString, false, "idempotency key filter"),
				NewField("limit", FieldInt, false, "page size").Bounded(1, maxAuditLimit),
				NewField("cursor", FieldString, false, "next_cursor of the previous page"),
			}},
			{Name: "operator.bulk.show", Help: "Progress of one frozen bulk target.", Fields: []Field{
				NewField("semantic_key", FieldString, true, "command key of the bulk command"),
			}},
		},
	}
}

// LogsModule is the backend half of the logs module (OPERATOR_BACKUPS_LOGS_DESIGN
// C1d, C2, C4): the redacted client journal timeline and live tail, plus the
// client clear command. The agent merges its file-source reads and command into
// the same module id.
func LogsModule() Module {
	return Module{
		ID:         "logs",
		Title:      "Logs",
		Role:       RoleRoot,
		LogChannel: "logs",
		Screen:     Screen{Tab: "Logs", Columns: []string{"received_at", "player_id", "mid", "outcome", "http_status"}},
		Reads: []Read{
			{Name: "logs.timeline", Help: "Redacted client log timeline by player, account, time, outcome or MID; newest first.", Fields: []Field{
				NewField("uid", FieldString, false, "account uid"),
				NewField("player_id", FieldInt, false, "player id"),
				NewField("from", FieldString, false, "RFC3339 lower bound"),
				NewField("to", FieldString, false, "RFC3339 upper bound"),
				NewField("outcome", FieldString, false, "journal outcome").WithEnum("OK", "CLIENT_ERROR", "SERVER_ERROR", "UNKNOWN_MID", "UNDECODABLE", "INACTIVE_MODE"),
				NewField("level", FieldString, false, "info, warn or error; ignored when outcome is set").WithEnum("info", "warn", "error"),
				NewField("mid", FieldInt, false, "stock MID"),
				NewField("limit", FieldInt, false, "page size").Bounded(1, 200).WithDefault(50),
				NewField("cursor", FieldString, false, "next_cursor of the previous page"),
			}},
			{Name: "logs.tail", Help: "Client journal rows newer than the cursor, oldest first for the live view.", Fields: []Field{
				NewField("after_cursor", FieldString, false, "cursor of the previous poll"),
				NewField("level", FieldString, false, "info, warn or error").WithEnum("info", "warn", "error"),
				NewField("limit", FieldInt, false, "page size").Bounded(1, 200).WithDefault(100),
			}},
		},
		Commands: []CommandSpec{
			{Name: "logs.clear", Class: ClassLive, Help: "Clear client journal logs by scope; the tool log is never cleared.", Fields: []Field{
				NewField("source", FieldString, true, "the client source").WithEnum("client"),
				NewField("scope", FieldString, true, "all, player or older_than").WithEnum("all", "player", "older_than"),
				NewField("uid", FieldString, false, "account uid for the player scope"),
				NewField("player_id", FieldInt, false, "player id for the player scope"),
				NewField("older_than", FieldString, false, "RFC3339 boundary for the older_than scope"),
			}},
			{Name: "logs.flush", Class: ClassLive, Help: "Write the queued client journal rows now; the agent runs it before a manual or scheduled snapshot."},
		},
	}
}

// PlannedModules are registered modules whose owner slot is not built yet
// (I11A_OPERATOR_COMMANDS_V1 ruling 4: an unbuilt owner is not registered).
// Their commands are declarations only and cannot be called.
func PlannedModules() []Module {
	later := "later leaf"
	return []Module{
		{ID: "apk", Title: "APK build", LogChannel: "apk", Planned: later, Commands: []CommandSpec{
			{Name: "apk.build", Class: ClassMaintenance, Help: "Build the Android client APK."},
		}},
	}
}

// GuildModule is the guild module (I11A-3 M6/M7, CONTROL_PLANE_OBLIGATIONS_V1
// CPO-29): the per-server guild list and the audited activity-points edit.
func GuildModule() Module {
	return Module{
		ID:         "guild",
		Title:      "Guilds",
		Role:       RoleRoot,
		LogChannel: "guild",
		Screen:     Screen{Tab: "Guilds", Columns: []string{"guild_id", "name", "level", "members", "leader", "activity_points"}},
		Reads: []Read{
			{Name: "guild.list", Help: "Guilds of one server with their join level, member count, leader and activity points; pages of 100.", Fields: []Field{
				NewField("server", FieldInt, true, "logical server id"),
				NewField("search", FieldString, false, "guild name contains"),
				NewField("page", FieldInt, false, "page number, starting at 1").Bounded(1, 1_000_000).WithDefault(1),
			}},
		},
		Commands: []CommandSpec{
			{Name: "guild.set_points", Class: ClassLive, Help: "Set a guild's activity points, the value the guild list and guild window show.", Fields: []Field{
				NewField("guild_id", FieldInt, true, "guild id").Bounded(1, 9_999_999_999),
				NewField("points", FieldInt, true, "activity points to set").Bounded(0, 280000),
			}},
		},
	}
}

// AdventureModule is the adventure module (I11A-3 M9, CPO-27): the debug
// trigger that forces one adventure event.
func AdventureModule() Module {
	return Module{
		ID:         "adventure",
		Title:      "Adventure",
		Role:       RoleRoot,
		LogChannel: "adventure",
		Screen:     Screen{Tab: "Adventure", Columns: []string{"player_id", "event_type", "occurred_at", "end_time"}},
		Commands: []CommandSpec{
			{Name: "adventure.trigger", Class: ClassLive, Help: "Debug: force the next Adventure event for a player. Pick the event id or let the server choose the next idle one.", Fields: []Field{
				NewField("player_id", FieldInt, true, "player id").Bounded(1, 9_999_999_999),
				NewField("adventure_id", FieldInt, false, "event id; leave out for the next idle event").Bounded(10001, 10006),
			}},
		},
	}
}

// WorldBossModule is the world boss module (I11A-3 M10, CPO-28): the current
// boss, the fixed cycle and the append-only cycle history (F4).
func WorldBossModule() Module {
	return Module{
		ID:         "worldboss",
		Title:      "World Boss",
		Role:       RoleRoot,
		LogChannel: "worldboss",
		Defaults:   &Defaults{Values: map[string]any{"all": true, "mode": "default"}, ResetCommand: CommandWorldBossSetCycle},
		Screen:     Screen{Tab: "World Boss", Columns: []string{"server_id", "mode", "boss_ids", "previous_boss", "current_boss"}},
		Commands: []CommandSpec{
			{Name: CommandWorldBossSetCycle, Class: ClassLive, Help: "Set the World Boss now, pin a fixed boss order, or restore the shipped order. Changing the current boss starts it fresh: the running boss loses its courage and progress. Every applied document is kept as the next history revision.", Fields: []Field{
				NewField("server", FieldInt, false, "logical server id").Bounded(1, 999_999_999),
				NewField("all", FieldBool, false, "every registered server instead of one"),
				NewField("mode", FieldString, true, "default restores the shipped order").WithEnum("default", "current_boss", "fixed_cycle"),
				NewField("boss_ids", FieldArray, false, "boss ids in cycle order, 10011..10015"),
			}},
			{Name: CommandWorldBossCycleRestore, Class: ClassLive, Help: "Apply a past worldboss cycle document and write it as the next history revision. mode=default through worldboss.set_cycle is the factory reset.", Fields: []Field{
				NewField("revision", FieldInt, true, "history revision to restore").Bounded(1, 1<<62),
			}},
		},
		Reads: []Read{
			{Name: ReadWorldBossCycleHistory, Help: "Append-only worldboss.set_cycle history, newest first; every row carries the document it applied.", Fields: []Field{
				NewField("limit", FieldInt, false, "history revisions to read").Bounded(1, 100).WithDefault(20),
			}},
		},
	}
}
