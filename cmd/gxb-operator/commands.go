package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"gxb.local/backend/v2/internal/application/operatoragent"
)

func runClientCommand(root, command string, remaining []string) error {
	switch command {
	case "setup":
		return runSetup(root, remaining)
	case "login":
		return runLogin(root)
	case "logout":
		return runLogout(root)
	case "reset-password":
		return runResetPassword(root)
	case "backend":
		return runBackend(root, remaining)
	case "cmd":
		return runCommand(root, remaining)
	case "read":
		return runRead(root, remaining)
	case "ota":
		return runOTA(root, remaining)
	case "backup":
		return runBackup(root, remaining)
	case "op":
		return runOperation(root, remaining)
	case "modules":
		return runModules(root, remaining)
	case "combat":
		return runCombat(root, remaining)
	case "paths":
		return runPaths(root, remaining)
	case "silent-patch":
		return runSilentPatch(root, remaining)
	case "res":
		return runRes(root, remaining)
	default:
		return runLog(root, remaining)
	}
}

// runSetupStatus prints the P1/P2 readiness report the setup gate uses.
func runSetupStatus(root string) error {
	client, err := newAgentClient(root, true)
	if err != nil {
		return err
	}
	status, body, err := client.request(http.MethodGet, "/agent/v1/setup/status", nil)
	if err != nil {
		return err
	}
	return printResult(status, body)
}

func runSetup(root string, args []string) error {
	if len(args) == 1 && args[0] == "status" {
		return runSetupStatus(root)
	}
	if len(args) != 0 {
		return errors.New("usage: setup [status]")
	}
	password, err := readPassword("Root password: ")
	if err != nil {
		return err
	}
	confirmation, err := readPassword("Repeat password: ")
	if err != nil {
		return err
	}
	if password != confirmation {
		return errors.New("the passwords do not match")
	}
	client, err := newAgentClient(root, false)
	if err != nil {
		return err
	}
	status, body, err := client.request(http.MethodPost, "/agent/v1/setup", map[string]string{"password": password})
	if err != nil {
		return err
	}
	return printResult(status, body)
}

type loginReply struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

func runLogin(root string) error {
	password, err := readPassword("Password: ")
	if err != nil {
		return err
	}
	client, err := newAgentClient(root, false)
	if err != nil {
		return err
	}
	status, body, err := client.request(http.MethodPost, "/agent/v1/login", map[string]string{"password": password})
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return printResult(status, body)
	}
	var reply loginReply
	if err := json.Unmarshal(body, &reply); err != nil || reply.Token == "" {
		return errors.New("the agent login reply carried no token")
	}
	if err := os.WriteFile(filepath.Join(root, operatoragent.SessionFileName), []byte(reply.Token+"\n"), 0o600); err != nil {
		return err
	}
	fmt.Printf("logged in; the session expires at %s\n", reply.ExpiresAt.Format(time.RFC3339))
	return nil
}

// runResetPassword changes the root password by writing the root folder file
// directly: a forgotten password never needs the agent or a network path. The
// new generation ends every live agent session on its next request (design A.2).
func runResetPassword(root string) error {
	password, err := readPassword("New password: ")
	if err != nil {
		return err
	}
	confirmation, err := readPassword("Repeat password: ")
	if err != nil {
		return err
	}
	if password != confirmation {
		return errors.New("the passwords do not match")
	}
	if err := operatoragent.NewCredentials(root).ResetPassword(password); err != nil {
		return err
	}
	fmt.Println("the root password was reset; every agent session ends on its next request")
	return nil
}

func runLogout(root string) error {
	client, err := newAgentClient(root, true)
	if err != nil {
		return err
	}
	status, body, err := client.request(http.MethodPost, "/agent/v1/logout", nil)
	if err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(root, operatoragent.SessionFileName))
	return printResult(status, body)
}

func runBackend(root string, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: backend start [--closed] | restart [--closed] | stop | status | -s <folder> [--reason <text>]")
	}
	client, err := newAgentClient(root, true)
	if err != nil {
		return err
	}
	switch args[0] {
	case "-s":
		options, err := parseBackendFolderArguments(args)
		if err != nil {
			return err
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/backup/update-backend", map[string]string{"folder": options.Folder, "reason": options.Reason})
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "start":
		flags := flag.NewFlagSet("backend start", flag.ContinueOnError)
		flags.SetOutput(os.Stderr)
		closed := flags.Bool("closed", false, "do not bind the game listener")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/backend/start", map[string]bool{"closed": *closed})
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "restart":
		flags := flag.NewFlagSet("backend restart", flag.ContinueOnError)
		flags.SetOutput(os.Stderr)
		closed := flags.Bool("closed", false, "do not bind the game listener")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/backend/restart", map[string]bool{"closed": *closed})
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "stop":
		status, body, err := client.request(http.MethodPost, "/agent/v1/backend/stop", nil)
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "status":
		status, body, err := client.request(http.MethodGet, "/agent/v1/backend/status", nil)
		if err != nil {
			return err
		}
		return printResult(status, body)
	default:
		return fmt.Errorf("unknown backend command %q", args[0])
	}
}

func runCommand(root string, args []string) error {
	name, request, err := parseCommandArguments(args)
	if err != nil {
		return err
	}
	client, err := newAgentClient(root, true)
	if err != nil {
		return err
	}
	status, body, err := client.request(http.MethodPost, "/agent/v1/commands/"+name, request)
	if err != nil {
		return err
	}
	return printResult(status, body)
}

func parseCommandArguments(args []string) (string, map[string]any, error) {
	if len(args) == 0 {
		return "", nil, errors.New("usage: cmd <module.command> --reason <text> [--key <key>] [--revision <n>] [json payload]")
	}
	name := args[0]
	flags := flag.NewFlagSet("cmd", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	reason := flags.String("reason", "", "why the operator runs the command")
	semanticKey := flags.String("key", "", "idempotency key; a new one is chosen when omitted")
	revision := flags.Int64("revision", 0, "expected revision of the record the command changes (events end_now/cancel/extend)")
	if err := flags.Parse(args[1:]); err != nil {
		return "", nil, err
	}
	if *reason == "" {
		return "", nil, errors.New("--reason is required")
	}
	if err := defaultSemanticKey(semanticKey); err != nil {
		return "", nil, err
	}
	payload := "{}"
	if flags.NArg() > 0 {
		payload = flags.Arg(0)
	}
	if !json.Valid([]byte(payload)) {
		return "", nil, errors.New("the payload is not JSON")
	}
	request := map[string]any{"reason": *reason, "semantic_key": *semanticKey, "payload": json.RawMessage(payload)}
	flags.Visit(func(set *flag.Flag) {
		if set.Name == "revision" {
			request["expected_revision"] = *revision
		}
	})
	return name, request, nil
}

func runBackup(root string, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: backup snapshot|list|prune|pin|unpin|delete|path|schedule|keep|restore|restore-player|recover")
	}
	client, err := newAgentClient(root, true)
	if err != nil {
		return err
	}
	switch args[0] {
	case "-s":
		if len(args) != 2 {
			return errors.New("usage: backup -s <dir>")
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/backup/path", map[string]string{"path": args[1]})
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "snapshot":
		request, err := parseBackupSnapshotArguments(args[1:])
		if err != nil {
			return err
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/backup/snapshot", request)
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "list":
		status, body, err := client.request(http.MethodGet, "/agent/v1/backup/list", nil)
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "prune":
		reason, err := backupReasonFlag(args[1:])
		if err != nil {
			return err
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/backup/prune", map[string]string{"reason": reason})
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "pin":
		if len(args) < 2 {
			return errors.New("usage: backup pin <id> --name <text>")
		}
		name, err := backupNameFlag(args[2:])
		if err != nil {
			return err
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/backup/pin", map[string]string{"id": args[1], "name": name})
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "unpin":
		if len(args) < 2 {
			return errors.New("usage: backup unpin <id>")
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/backup/unpin", map[string]string{"id": args[1]})
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "delete":
		ids, reason, err := backupDeleteArguments(args[1:])
		if err != nil {
			return err
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/backup/delete", map[string]any{"ids": ids, "reason": reason})
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "schedule":
		if len(args) > 2 {
			return errors.New("usage: backup schedule [1d|7d|15d|30d|off]")
		}
		if len(args) == 1 {
			status, body, err := client.request(http.MethodGet, "/agent/v1/backup/schedule", nil)
			if err != nil {
				return err
			}
			return printResult(status, body)
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/backup/schedule", map[string]string{"schedule": args[1]})
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "keep":
		if len(args) > 2 {
			return errors.New("usage: backup keep [5|10|15|30]")
		}
		if len(args) == 1 {
			status, body, err := client.request(http.MethodGet, "/agent/v1/backup/keep", nil)
			if err != nil {
				return err
			}
			return printResult(status, body)
		}
		value, err := strconv.Atoi(args[1])
		if err != nil {
			return errors.New("the keep value must be 5, 10, 15 or 30")
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/backup/keep", map[string]int{"keep": value})
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "path":
		if len(args) > 2 {
			return errors.New("usage: backup path [<dir>]")
		}
		if len(args) == 1 {
			status, body, err := client.request(http.MethodGet, "/agent/v1/backup/path", nil)
			if err != nil {
				return err
			}
			return printResult(status, body)
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/backup/path", map[string]string{"path": args[1]})
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "restore":
		return runBackupRestore(client, args[1:])
	case "restore-player":
		return runBackupRestorePlayer(client, args[1:])
	case "recover":
		if len(args) != 1 {
			return errors.New("usage: backup recover")
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/backup/recover", nil)
		if err != nil {
			return err
		}
		return printResult(status, body)
	default:
		return fmt.Errorf("unknown backup command %q", args[0])
	}
}

// parseBackupSnapshotArguments reads backup snapshot's flags. The CLI takes the
// kinds an operator takes by hand; the automatic kinds belong to the agent.
func parseBackupSnapshotArguments(args []string) (map[string]any, error) {
	flags := flag.NewFlagSet("backup snapshot", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	kind := flags.String("kind", operatoragent.BackupKindManual, "manual or pre-update")
	reason := flags.String("reason", "", "why the snapshot is taken")
	name := flags.String("name", "", "snapshot name, 1-80 printable characters")
	pin := flags.Bool("pin", false, "keep this snapshot: pinned snapshots are never pruned")
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	if *kind != operatoragent.BackupKindManual && *kind != operatoragent.BackupKindPreUpdate {
		return nil, errors.New("--kind must be manual or pre-update")
	}
	if *reason == "" {
		return nil, errors.New("--reason is required")
	}
	return map[string]any{"kind": *kind, "reason": *reason, "name": *name, "pin": *pin}, nil
}

func backupNameFlag(args []string) (string, error) {
	flags := flag.NewFlagSet("backup name", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	name := flags.String("name", "", "snapshot name, 1-80 printable characters")
	if err := flags.Parse(args); err != nil {
		return "", err
	}
	if *name == "" {
		return "", errors.New("--name is required")
	}
	return *name, nil
}

// backupDeleteArguments reads the ids before --reason, because the flag package
// stops at the first positional argument.
func backupDeleteArguments(args []string) ([]string, string, error) {
	ids := []string{}
	reason := ""
	for index := 0; index < len(args); index++ {
		argument := args[index]
		if argument == "--reason" {
			if index+1 >= len(args) {
				return nil, "", errors.New("--reason needs a value")
			}
			reason = args[index+1]
			index++
			continue
		}
		if value, found := strings.CutPrefix(argument, "--reason="); found {
			reason = value
			continue
		}
		if strings.HasPrefix(argument, "-") {
			return nil, "", fmt.Errorf("unknown backup delete flag %q", argument)
		}
		ids = append(ids, argument)
	}
	if len(ids) == 0 || reason == "" {
		return nil, "", errors.New("usage: backup delete <id>... --reason <text>")
	}
	return ids, reason, nil
}

// runBackupRestore prints the snapshot preview and needs --yes before it
// replaces the database (S2.2).
func runBackupRestore(client *agentClient, args []string) error {
	if len(args) < 1 {
		return errors.New("usage: backup restore <id> --reason <text> [--yes]")
	}
	id := args[0]
	reason, yes, err := backupRestoreFlags(args[1:])
	if err != nil {
		return err
	}
	status, body, err := client.request(http.MethodGet, "/agent/v1/backup/restore-preview?name="+url.QueryEscape(id), nil)
	if err != nil {
		return err
	}
	if err := printResult(status, body); err != nil {
		return err
	}
	if !yes {
		return errors.New("nothing was restored: review the preview, then add --yes")
	}
	status, body, err = client.request(http.MethodPost, "/agent/v1/backup/restore", map[string]string{"id": id, "reason": reason})
	if err != nil {
		return err
	}
	return printResult(status, body)
}

func backupRestoreFlags(args []string) (string, bool, error) {
	flags := flag.NewFlagSet("backup restore", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	reason := flags.String("reason", "", "why the operator restores the snapshot")
	yes := flags.Bool("yes", false, "confirm the restore after reading the preview")
	if err := flags.Parse(args); err != nil {
		return "", false, err
	}
	if *reason == "" {
		return "", false, errors.New("--reason is required")
	}
	return *reason, *yes, nil
}

// runBackupRestorePlayer restores one player from a snapshot while the backend
// keeps running; the live player's data is exported first as the safety file.
func runBackupRestorePlayer(client *agentClient, args []string) error {
	if len(args) < 2 {
		return errors.New("usage: backup restore-player <snapshot id> <player id> --reason <text>")
	}
	playerID, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || playerID <= 0 {
		return errors.New("the player id must be a positive whole number")
	}
	reason, err := backupReasonFlag(args[2:])
	if err != nil {
		return err
	}
	status, body, err := client.request(http.MethodPost, "/agent/v1/backup/restore-player", map[string]any{"id": args[0], "player_id": playerID, "reason": reason})
	if err != nil {
		return err
	}
	return printResult(status, body)
}

func backupReasonFlag(args []string) (string, error) {
	flags := flag.NewFlagSet("backup reason", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	reason := flags.String("reason", "", "why the operator runs the backup command")
	if err := flags.Parse(args); err != nil {
		return "", err
	}
	if *reason == "" {
		return "", errors.New("--reason is required")
	}
	return *reason, nil
}

// combatReadName maps the contract's `gxb-operator combat route status` to the
// shared route read (CLIENT_BATTLE_ROUTE_V3 ruling 12).
func combatReadName(args []string) (string, bool) {
	if len(args) == 2 && args[0] == "route" && args[1] == "status" {
		return "tuning.combat_route.status", true
	}
	return "", false
}

func runCombat(root string, args []string) error {
	if len(args) > 0 && args[0] == "bench" {
		return runCombatBench(root, args[1:])
	}
	name, found := combatReadName(args)
	if !found {
		return errors.New("usage: combat route status | combat bench start (--account <uuid> | --player <id> --server <id>) [--battles N] [--modes A,B] --reason <text> | combat bench status <bench_id> | combat bench evidence <bench_id> [job] | combat bench delete <bench_id> --reason <text>")
	}
	return runRead(root, []string{name})
}

// runCombatBench starts one phone-vs-server bench run or reads its status. The
// start command needs a reason like every operator command; the run id it
// returns is the status read's only parameter.
func runCombatBench(root string, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: combat bench start (--account <uuid> | --player <id> --server <id>) [--battles N] [--modes A,B] --reason <text> | combat bench status <bench_id> | combat bench evidence <bench_id> [job] | combat bench delete <bench_id> --reason <text>")
	}
	switch args[0] {
	case "status":
		if len(args) != 2 || args[1] == "" {
			return errors.New("usage: combat bench status <bench_id>")
		}
		return runRead(root, []string{ReadClientBenchStatusName, "bench_id=" + args[1]})
	case "evidence":
		if len(args) < 2 || len(args) > 3 || args[1] == "" {
			return errors.New("usage: combat bench evidence <bench_id> [job]")
		}
		query := []string{ReadClientBenchEvidenceName, "bench_id=" + args[1]}
		if len(args) == 3 {
			query = append(query, "job="+args[2])
		}
		return runRead(root, query)
	case "start":
		request, err := parseBenchStartArguments(args[1:])
		if err != nil {
			return err
		}
		client, err := newAgentClient(root, true)
		if err != nil {
			return err
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/commands/"+CommandClientBenchStartName, request)
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "cleanup":
		if len(args) != 2 || args[1] == "" {
			return errors.New("usage: combat bench cleanup <bench_id>")
		}
		client, err := newAgentClient(root, true)
		if err != nil {
			return err
		}
		payload, err := json.Marshal(map[string]any{"bench_id": args[1]})
		if err != nil {
			return err
		}
		request := map[string]any{"reason": "cleanup delivery bench", "semantic_key": "bench-cleanup-" + args[1], "payload": json.RawMessage(payload)}
		status, body, err := client.request(http.MethodPost, "/agent/v1/commands/"+CommandClientBenchCleanupName, request)
		if err != nil {
			return err
		}
		return printResult(status, body)
	case "delete":
		request, err := parseBenchDeleteArguments(args[1:])
		if err != nil {
			return err
		}
		client, err := newAgentClient(root, true)
		if err != nil {
			return err
		}
		status, body, err := client.request(http.MethodPost, "/agent/v1/commands/"+CommandClientBenchDeleteName, request)
		if err != nil {
			return err
		}
		return printResult(status, body)
	default:
		return fmt.Errorf("unknown combat bench command %q", args[0])
	}
}

// ReadClientBenchStatusName and CommandClientBenchStartName are the harness
// surface's ids; the agent forwards them unchanged.
const (
	ReadClientBenchStatusName     = "combat.client_bench.status"
	ReadClientBenchEvidenceName   = "combat.client_bench.evidence"
	CommandClientBenchStartName   = "combat.client_bench.start"
	CommandClientBenchCleanupName = "combat.client_bench.cleanup"
	CommandClientBenchDeleteName  = "combat.client_bench.delete"
)

const (
	benchDefaultBattles = 20
	benchMaxBattles     = 100
)

// parseBenchDeleteArguments builds the delete body: one bench id and the
// reason and idempotency key every operator command carries.
func parseBenchDeleteArguments(args []string) (map[string]any, error) {
	if len(args) == 0 || args[0] == "" {
		return nil, errors.New("usage: combat bench delete <bench_id> --reason <text> [--key <id>]")
	}
	flags := flag.NewFlagSet("combat bench delete", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	reason := flags.String("reason", "", "why the operator deletes this bench run")
	semanticKey := flags.String("key", "", "idempotency key; a new one is chosen when omitted")
	if err := flags.Parse(args[1:]); err != nil {
		return nil, err
	}
	if *reason == "" {
		return nil, errors.New("--reason is required")
	}
	if err := defaultSemanticKey(semanticKey); err != nil {
		return nil, err
	}
	return map[string]any{
		"reason": *reason, "semantic_key": *semanticKey,
		"payload": map[string]any{"bench_id": args[0]},
	}, nil
}

// parseBenchStartArguments builds the CLIENT_BENCH_V2 start body: one player
// (id plus logical server) or an account id, a battle count and the modes to
// cycle. The old per_mode/kind/jobs shape is gone; the server refuses it.
func parseBenchStartArguments(args []string) (map[string]any, error) {
	flags := flag.NewFlagSet("combat bench start", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	account := flags.String("account", "", "account UUID whose live client receives the bench")
	player := flags.Int64("player", 0, "player id from the shared picker; use --server with it")
	server := flags.Int64("server", 0, "the player's logical server; required with --player")
	battles := flags.Int("battles", benchDefaultBattles, "battles to run, 1..100")
	modes := flags.String("modes", "", "comma-separated mode keys; default is every server-resolved benchable mode")
	faults := flags.String("faults", "", "harness faults as a JSON object: {drop_reply_every, partial_ack_every, retryable_error_every}")
	reason := flags.String("reason", "", "why the operator runs the benchmark")
	semanticKey := flags.String("key", "", "idempotency key; a new one is chosen when omitted")
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	if *reason == "" {
		return nil, errors.New("--reason is required")
	}
	if *battles < 1 || *battles > benchMaxBattles {
		return nil, errors.New("--battles must be between 1 and 100")
	}
	if *account != "" && (*player != 0 || *server != 0) {
		return nil, errors.New("--account and --player are alternatives")
	}
	if *account == "" {
		if *player <= 0 || *server <= 0 {
			return nil, errors.New("--account, or --player with --server, and --reason are required")
		}
	}
	if err := defaultSemanticKey(semanticKey); err != nil {
		return nil, err
	}
	payload := map[string]any{"battles": *battles}
	if *account != "" {
		payload["account_id"] = *account
	} else {
		payload["player_id"] = *player
		payload["server_id"] = *server
	}
	if *faults != "" {
		var parsed map[string]any
		if err := json.Unmarshal([]byte(*faults), &parsed); err != nil {
			return nil, errors.New("--faults must be a JSON object")
		}
		payload["faults"] = parsed
	}
	if *modes != "" {
		selected := []string{}
		for _, mode := range strings.Split(*modes, ",") {
			if trimmed := strings.TrimSpace(mode); trimmed != "" {
				selected = append(selected, trimmed)
			}
		}
		payload["modes"] = selected
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return map[string]any{"reason": *reason, "semantic_key": *semanticKey, "payload": json.RawMessage(encoded)}, nil
}

func runRead(root string, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: read <module.read> [k=v ...]")
	}
	values := url.Values{}
	for _, argument := range args[1:] {
		key, value, found := strings.Cut(argument, "=")
		if !found {
			return fmt.Errorf("read parameters are k=v, got %q", argument)
		}
		values.Add(key, value)
	}
	path := "/agent/v1/reads/" + args[0]
	if encoded := values.Encode(); encoded != "" {
		path += "?" + encoded
	}
	client, err := newAgentClient(root, true)
	if err != nil {
		return err
	}
	status, body, err := client.request(http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	return printResult(status, body)
}

func runOTA(root string, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: ota build|publish|withdraw <version> --reason <text> [--key <key>]")
	}
	switch args[0] {
	case "build":
		return runOTABuild(root, args[1:])
	case "publish", "withdraw":
		return runOTAMaintenance(root, args[0], args[1:])
	default:
		return fmt.Errorf("unknown ota command %q", args[0])
	}
}

func runOTAMaintenance(root, action string, args []string) error {
	if len(args) < 1 {
		return errors.New("usage: ota publish|withdraw <version> --reason <text> [--key <key>]")
	}
	version := args[0]
	flags := flag.NewFlagSet("ota "+action, flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	reason := flags.String("reason", "", "why the operator runs the maintenance window")
	semanticKey := flags.String("key", "", "idempotency key; a new one is chosen when omitted")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if *reason == "" {
		return errors.New("--reason is required")
	}
	if err := defaultSemanticKey(semanticKey); err != nil {
		return err
	}
	client, err := newAgentClient(root, true)
	if err != nil {
		return err
	}
	status, body, err := client.request(http.MethodPost, "/agent/v1/ota/"+action, map[string]string{
		"version": version, "reason": *reason, "semantic_key": *semanticKey,
	})
	if err != nil {
		return err
	}
	return printResult(status, body)
}

// runOTABuild starts the long operation and, unless --no-wait, polls op status
// until it finishes (I11A_1_PLAN "L4c decisions").
func runOTABuild(root string, args []string) error {
	flags := flag.NewFlagSet("ota build", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	lane := flags.String("lane", "", "code, assets or catalog")
	version := flags.String("version", "", "release number")
	rollback := flags.Bool("rollback", false, "allow a number below the lane's active release")
	lazyRefresh := flags.Bool("lazy-refresh", false, "rewrite lazyFile.json from the active assets release (code lane)")
	noWait := flags.Bool("no-wait", false, "return as soon as the operation starts")
	timeout := flags.Duration("timeout", defaultBuildPollTimeout, "how long to poll the operation")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *lane == "" || *version == "" {
		return errors.New("--lane and --version are required")
	}
	client, err := newAgentClient(root, true)
	if err != nil {
		return err
	}
	status, body, err := client.request(http.MethodPost, "/agent/v1/ota/build", map[string]any{
		"lane": *lane, "version": *version, "rollback": *rollback, "lazy_refresh": *lazyRefresh,
	})
	if err != nil {
		return err
	}
	if status != http.StatusAccepted {
		return printResult(status, body)
	}
	var started struct {
		OperationID string `json:"operation_id"`
	}
	if err := json.Unmarshal(body, &started); err != nil || started.OperationID == "" {
		return errors.New("the agent reply carried no operation id")
	}
	fmt.Println(strings.TrimRight(string(body), "\n"))
	if *noWait {
		return nil
	}
	_, err = waitForOperation(client, started.OperationID, *timeout)
	return err
}

const (
	defaultBuildPollTimeout  = 3 * time.Hour
	operationPollInterval    = 500 * time.Millisecond
	operationNotFoundRetries = 5
)

// waitForOperation polls until the operation finishes, giving a bounded time and
// retrying a not-found answer a few times (L4f fixes 5 and 6).
func waitForOperation(client *agentClient, id string, timeout time.Duration) (operatoragent.Operation, error) {
	deadline := time.Now().Add(timeout)
	notFound := 0
	for {
		if time.Now().After(deadline) {
			return operatoragent.Operation{}, fmt.Errorf("operation %s did not finish within %s", id, timeout)
		}
		status, body, err := client.request(http.MethodGet, "/agent/v1/ops/"+id, nil)
		if err != nil {
			return operatoragent.Operation{}, err
		}
		if status == http.StatusNotFound && notFound < operationNotFoundRetries {
			notFound++
			time.Sleep(operationPollInterval)
			continue
		}
		notFound = 0
		if status != http.StatusOK {
			return operatoragent.Operation{}, printResult(status, body)
		}
		var operation operatoragent.Operation
		if err := json.Unmarshal(body, &operation); err != nil {
			return operatoragent.Operation{}, err
		}
		switch operation.State {
		case operatoragent.OperationDone:
			fmt.Println(strings.TrimRight(string(body), "\n"))
			return operation, nil
		case operatoragent.OperationFailed:
			fmt.Println(strings.TrimRight(string(body), "\n"))
			if operation.FailedStep != "" {
				return operation, fmt.Errorf("ota build failed at %s: %s", operation.FailedStep, operation.Error)
			}
			return operation, errors.New("ota build failed")
		}
		time.Sleep(operationPollInterval)
	}
}

func runOperation(root string, args []string) error {
	if len(args) != 2 || args[0] != "status" {
		return errors.New("usage: op status <id>")
	}
	client, err := newAgentClient(root, true)
	if err != nil {
		return err
	}
	status, body, err := client.request(http.MethodGet, "/agent/v1/ops/"+args[1], nil)
	if err != nil {
		return err
	}
	return printResult(status, body)
}

// runModules prints the merged registry the GUI builds its tabs from: table by
// default, the raw agent reply with --json.
func runModules(root string, args []string) error {
	flags := flag.NewFlagSet("modules", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	asJSON := flags.Bool("json", false, "print the raw agent reply")
	if err := flags.Parse(args); err != nil {
		return err
	}
	client, err := newAgentClient(root, true)
	if err != nil {
		return err
	}
	status, body, err := client.request(http.MethodGet, "/agent/v1/modules", nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return printResult(status, body)
	}
	if *asJSON {
		fmt.Println(strings.TrimRight(string(body), "\n"))
		return nil
	}
	var reply operatoragent.AgentModules
	if err := json.Unmarshal(body, &reply); err != nil {
		return err
	}
	printModuleTable(os.Stdout, reply)
	if reply.BackendError != "" {
		fmt.Fprintln(os.Stderr, reply.BackendError)
	}
	return nil
}

func printModuleTable(output io.Writer, reply operatoragent.AgentModules) {
	writer := tabwriter.NewWriter(output, 0, 0, 2, ' ', 0)
	fmt.Fprintln(writer, "MODULE\tKIND\tNAME\tCLASS\tROUTE\tHELP")
	for _, module := range reply.Modules {
		kind := "command"
		if module.Planned != "" {
			kind = "planned"
		}
		if len(module.Commands) == 0 && len(module.Reads) == 0 {
			fmt.Fprintf(writer, "%s\t%s\t-\t-\t-\t%s (%s)\n", module.ID, kind, module.Title, module.Planned)
			continue
		}
		for _, command := range module.Commands {
			route := command.Route
			if route == "" {
				route = "backend"
			}
			fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\t%s\n", module.ID, kind, command.Name, command.Class, route, command.Help)
		}
		for _, read := range module.Reads {
			fmt.Fprintf(writer, "%s\t%s\t%s\t-\tbackend\t%s\n", module.ID, kind, read.Name, read.Help)
		}
	}
	writer.Flush()
}

func runLog(root string, args []string) error {
	if len(args) == 0 || args[0] != "tail" {
		return errors.New("usage: log tail [-n N]")
	}
	flags := flag.NewFlagSet("log tail", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	count := flags.Int("n", 50, "number of lines")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	client, err := newAgentClient(root, true)
	if err != nil {
		return err
	}
	status, body, err := client.request(http.MethodGet, fmt.Sprintf("/agent/v1/log/tail?n=%d", *count), nil)
	if err != nil {
		return err
	}
	return printResult(status, body)
}

// defaultSemanticKey prints the key so the operator can resend the same
// command (I11A_1_PLAN "Agent decisions").
func defaultSemanticKey(key *string) error {
	if *key != "" {
		return nil
	}
	generated, err := operatoragent.NewToken()
	if err != nil {
		return err
	}
	*key = generated
	fmt.Fprintf(os.Stderr, "semantic_key=%s\n", generated)
	return nil
}
