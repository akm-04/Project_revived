package operatoragent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// DefaultTerminalIdleTimeout closes a terminal with no input and no stream
	// reader (G42).
	DefaultTerminalIdleTimeout = 15 * time.Minute
	// MaxTerminals bounds the operator terminals one agent process may run.
	MaxTerminals = 3

	terminalBacklogBytes   = 64 << 10
	terminalChunkBytes     = 32 << 10
	terminalSubscriberSize = 256

	// TerminalPrompt is the prompt the confined terminal prints before each
	// command.
	TerminalPrompt = "gxb-operator> "
	// TerminalRefusal is the answer to a line that is not a gxb-operator
	// command.
	TerminalRefusal = "Only gxb-operator commands run here. Try: help"

	terminalHistoryLimit = 100
	terminalClearScreen  = "\x1b[2J\x1b[H"
	terminalEraseRune    = "\b \b"
)

// secretEnvironmentPattern removes the agent's credentials from the confined
// terminal's environment: DSNs, password files, tokens, secrets and API/access
// keys.
var secretEnvironmentPattern = regexp.MustCompile("(?i)(DSN|PASSWORD|PASSWD|PGPASSFILE|PGSERVICEFILE|SECRET|TOKEN|PRIVATE_KEY|ACCESS_KEY|API_KEY)")

// environmentAssignment is a shell variable assignment such as PATH=/bin or
// GXB_DEBUG=1; the confined terminal refuses it instead of expanding it.
var environmentAssignment = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*=")

// operatorSubcommands is every first word gxb-operator dispatches, from
// cmd/gxb-operator/main.go except agent: a second agent started from the
// terminal would outlive nothing useful. The terminal accepts exactly these.
var operatorSubcommands = map[string]bool{
	"setup":          true,
	"login":          true,
	"logout":         true,
	"reset-password": true,
	"backend":        true,
	"cmd":            true,
	"read":           true,
	"ota":            true,
	"backup":         true,
	"op":             true,
	"modules":        true,
	"combat":         true,
	"log":            true,
	"paths":          true,
	"silent-patch":   true,
	"res":            true,
	"sdk-import":     true,
	"help":           true,
}

// terminalProcess is one confined terminal: it reads the output the page
// streams and accepts the keystrokes the page sends.
type terminalProcess interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Resize(columns, rows uint16) error
	Pid() int
	Kill() error
	Wait() error
	Close() error
}

// TerminalOpen is the open reply: the id the page uses for the other routes,
// and the prompt identity the header shows.
type TerminalOpen struct {
	TerminalID string `json:"terminal_id"`
	User       string `json:"user"`
	Host       string `json:"host"`
	PID        int    `json:"pid"`
}

// TerminalService runs the operator's confined terminals. One terminal belongs
// to one session token, at most MaxTerminals run at once, and the agent
// shutdown closes every one (G42/G45).
type TerminalService struct {
	// CommandPath is the gxb-operator binary; empty resolves gxb-operator from
	// the environment's PATH.
	CommandPath string
	// WorkingDirectory defaults to the agent user's home.
	WorkingDirectory string
	// Environment defaults to the agent's environment without secrets.
	Environment []string
	// IdleTimeout defaults to DefaultTerminalIdleTimeout.
	IdleTimeout time.Duration
	// Now defaults to time.Now.
	Now func() time.Time
	// ToolLog records open and close, never input or output.
	ToolLog *ToolLog

	mutex     sync.Mutex
	terminals map[string]*terminal
	bySession map[string]string
	closed    bool
	sweeping  bool
	stopSweep chan struct{}
}

type terminal struct {
	id        string
	session   string
	process   terminalProcess
	createdAt time.Time
	lastInput time.Time
	readers   int
	output    *terminalOutput
	closeOnce sync.Once
}

type terminalOutput struct {
	mutex      sync.Mutex
	subscriber *terminalSubscriber
	backlog    []byte
	exhausted  bool
}

type terminalSubscriber struct {
	chunks chan []byte
	done   chan struct{}
}

// TerminalAttachment is one live stream reader.
type TerminalAttachment struct {
	Chunks <-chan []byte

	service    *TerminalService
	item       *terminal
	subscriber *terminalSubscriber
	release    sync.Once
}

// Done closes when the terminal ends or another reader takes the stream.
func (attachment *TerminalAttachment) Done() <-chan struct{} {
	return attachment.subscriber.done
}

// Release unregisters the reader; it is safe to call twice.
func (attachment *TerminalAttachment) Release() {
	attachment.release.Do(func() {
		attachment.service.mutex.Lock()
		attachment.item.readers--
		attachment.service.mutex.Unlock()
		attachment.item.output.detach(attachment.subscriber)
	})
}

// NewTerminalService builds the service with the production defaults.
func NewTerminalService(toolLog *ToolLog, now func() time.Time) *TerminalService {
	return &TerminalService{ToolLog: toolLog, Now: now}
}

// ListenIsLoopback reports whether an agent listen address is a loopback one;
// the terminal is refused on any other configuration (G42).
func ListenIsLoopback(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Open starts one confined terminal for the session. A session may hold one
// terminal.
func (service *TerminalService) Open(sessionToken, listenAddress string) (TerminalOpen, error) {
	if !ListenIsLoopback(listenAddress) {
		return TerminalOpen{}, Refuse(CodeTerminalDisabled, "the terminal is available only when the agent listens on a loopback address")
	}
	if sessionToken == "" {
		return TerminalOpen{}, Refuse(CodeUnauthorized, "an agent session is required")
	}
	environment := service.environment()
	workingDirectory := service.workingDirectory()

	service.mutex.Lock()
	defer service.mutex.Unlock()
	if service.closed {
		return TerminalOpen{}, Refuse(CodeTerminalDisabled, "the agent is shutting down")
	}
	if _, exists := service.bySession[sessionToken]; exists {
		return TerminalOpen{}, Refuse(CodeTerminalExists, "this session already has an open terminal; close it first")
	}
	if len(service.terminals) >= MaxTerminals {
		return TerminalOpen{}, Refuse(CodeTerminalLimit, "at most three terminals may be open at once")
	}
	process := newConfinedProcess(context.Background(), service.CommandPath, workingDirectory, environment)
	id, err := NewToken()
	if err != nil {
		_ = process.Close()
		return TerminalOpen{}, err
	}
	now := service.now()
	item := &terminal{
		id:        id,
		session:   sessionToken,
		process:   process,
		createdAt: now,
		lastInput: now,
		output:    &terminalOutput{},
	}
	// The banner reaches the backlog before the pump copies the prompt, so the
	// page always sees it first.
	item.output.push([]byte(TerminalBanner() + "\r\n" + TerminalPrompt))
	if service.terminals == nil {
		service.terminals = map[string]*terminal{}
	}
	if service.bySession == nil {
		service.bySession = map[string]string{}
	}
	service.terminals[id] = item
	service.bySession[sessionToken] = id
	service.startSweeper()
	go service.pump(item)
	go func() {
		_ = item.process.Wait()
		item.output.exhaust()
		service.finalize(item, "exited")
	}()
	service.log("open", item, nil)
	user, host := terminalIdentity()
	return TerminalOpen{TerminalID: id, User: user, Host: host, PID: 0}, nil
}

// WriteInput sends bytes to the terminal and marks it active.
func (service *TerminalService) WriteInput(sessionToken, id string, data []byte) error {
	item, err := service.owned(sessionToken, id)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	service.mutex.Lock()
	item.lastInput = service.now()
	service.mutex.Unlock()
	if _, err := item.process.Write(data); err != nil {
		return Refuse(CodeTerminalUnknown, "the terminal has ended")
	}
	return nil
}

// Resize accepts the page's window size; the confined terminal needs none.
func (service *TerminalService) Resize(sessionToken, id string, columns, rows uint16) error {
	item, err := service.owned(sessionToken, id)
	if err != nil {
		return err
	}
	if err := item.process.Resize(columns, rows); err != nil {
		return Refuse(CodeTerminalUnknown, "the terminal has ended")
	}
	return nil
}

// Close ends the terminal and its command. Closing an unknown terminal
// succeeds, so a page may retry (G42).
func (service *TerminalService) Close(sessionToken, id string) error {
	item, err := service.owned(sessionToken, id)
	if err != nil {
		var refusal *Refusal
		if errors.As(err, &refusal) && refusal.Code == CodeTerminalUnknown {
			return nil
		}
		return err
	}
	service.mutex.Lock()
	if service.terminals[item.id] == item {
		delete(service.terminals, item.id)
	}
	if service.bySession[item.session] == item.id {
		delete(service.bySession, item.session)
	}
	service.mutex.Unlock()
	service.finalize(item, "closed")
	return nil
}

// CloseSession ends every terminal the session owns, so a logout cannot leave
// an attached terminal running.
func (service *TerminalService) CloseSession(sessionToken, reason string) {
	service.mutex.Lock()
	items := make([]*terminal, 0, 1)
	for _, item := range service.terminals {
		if item.session == sessionToken {
			items = append(items, item)
		}
	}
	service.mutex.Unlock()
	for _, item := range items {
		service.finalize(item, reason)
	}
}

// CloseAll ends every terminal; a password change or an offline reset revokes
// every session, so no terminal may outlive them.
func (service *TerminalService) CloseAll(reason string) {
	service.mutex.Lock()
	items := make([]*terminal, 0, len(service.terminals))
	for _, item := range service.terminals {
		items = append(items, item)
	}
	service.mutex.Unlock()
	for _, item := range items {
		service.finalize(item, reason)
	}
}

// Attach registers a stream reader. The reader keeps the terminal alive even
// without input; only one reader is served at a time.
func (service *TerminalService) Attach(sessionToken, id string) (*TerminalAttachment, error) {
	item, err := service.owned(sessionToken, id)
	if err != nil {
		return nil, err
	}
	service.mutex.Lock()
	item.readers++
	service.mutex.Unlock()
	subscriber := item.output.attach()
	if subscriber == nil {
		service.mutex.Lock()
		item.readers--
		service.mutex.Unlock()
		return nil, Refuse(CodeTerminalUnknown, "the terminal has ended")
	}
	return &TerminalAttachment{Chunks: subscriber.chunks, service: service, item: item, subscriber: subscriber}, nil
}

// Shutdown closes every terminal; the agent calls it when it stops.
func (service *TerminalService) Shutdown() {
	service.mutex.Lock()
	if service.closed {
		service.mutex.Unlock()
		return
	}
	service.closed = true
	items := make([]*terminal, 0, len(service.terminals))
	for _, item := range service.terminals {
		items = append(items, item)
	}
	if service.stopSweep != nil {
		close(service.stopSweep)
		service.stopSweep = nil
	}
	service.mutex.Unlock()
	for _, item := range items {
		service.finalize(item, "shutdown")
	}
}

// ActiveCount is the number of open terminals.
func (service *TerminalService) ActiveCount() int {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	return len(service.terminals)
}

func (service *TerminalService) owned(sessionToken, id string) (*terminal, error) {
	service.mutex.Lock()
	defer service.mutex.Unlock()
	item, found := service.terminals[id]
	if !found || item.session != sessionToken {
		return nil, Refuse(CodeTerminalUnknown, "no such terminal")
	}
	return item, nil
}

func (service *TerminalService) pump(item *terminal) {
	buffer := make([]byte, terminalChunkBytes)
	for {
		read, err := item.process.Read(buffer)
		if read > 0 {
			chunk := make([]byte, read)
			copy(chunk, buffer[:read])
			item.output.push(chunk)
		}
		if err != nil {
			return
		}
	}
}

func (service *TerminalService) finalize(item *terminal, reason string) {
	item.closeOnce.Do(func() {
		item.output.exhaust()
		_ = item.process.Kill()
		_ = item.process.Close()
		service.mutex.Lock()
		if service.terminals[item.id] == item {
			delete(service.terminals, item.id)
		}
		if service.bySession[item.session] == item.id {
			delete(service.bySession, item.session)
		}
		service.mutex.Unlock()
		service.log("close", item, map[string]any{"reason": reason})
	})
}

func (service *TerminalService) startSweeper() {
	if service.sweeping {
		return
	}
	service.sweeping = true
	service.stopSweep = make(chan struct{})
	stop := service.stopSweep
	go func() {
		ticker := time.NewTicker(service.sweepInterval())
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				service.sweepIdle()
			}
		}
	}()
}

func (service *TerminalService) sweepIdle() {
	now := service.now()
	idle := service.idleTimeout()
	var expired []*terminal
	service.mutex.Lock()
	for _, item := range service.terminals {
		if item.readers == 0 && now.Sub(item.lastInput) >= idle {
			expired = append(expired, item)
		}
	}
	service.mutex.Unlock()
	for _, item := range expired {
		service.finalize(item, "idle")
	}
}

func (service *TerminalService) idleTimeout() time.Duration {
	if service.IdleTimeout <= 0 {
		return DefaultTerminalIdleTimeout
	}
	return service.IdleTimeout
}

func (service *TerminalService) sweepInterval() time.Duration {
	interval := service.idleTimeout() / 4
	if interval < 50*time.Millisecond {
		return 50 * time.Millisecond
	}
	if interval > 30*time.Second {
		return 30 * time.Second
	}
	return interval
}

func (service *TerminalService) now() time.Time {
	if service.Now == nil {
		return time.Now()
	}
	return service.Now()
}

func (service *TerminalService) workingDirectory() string {
	if service.WorkingDirectory != "" {
		return service.WorkingDirectory
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return home
}

func (service *TerminalService) environment() []string {
	if service.Environment != nil {
		return service.Environment
	}
	return TerminalEnvironment(os.Environ())
}

// TerminalBanner is the text a new terminal receives before its prompt: the CLI
// hint and the same usage text the CLI prints.
func TerminalBanner() string {
	return CLIUsageBanner + "\r\n" + strings.ReplaceAll(CLIUsageText(), "\n", "\r\n")
}

// TerminalEnvironmentWithCLI makes the operator CLI reachable from the
// terminal: the running binary's folder is first on PATH and GXB_OPERATOR_ROOT
// names the agent root, so `gxb-operator <command>` works with no --root.
func TerminalEnvironmentWithCLI(source []string, binaryDirectory, root string) []string {
	environment := TerminalEnvironment(source)
	result := make([]string, 0, len(environment)+2)
	pathValue := ""
	for _, entry := range environment {
		name, value, found := strings.Cut(entry, "=")
		if found && strings.EqualFold(name, "PATH") {
			pathValue = value
			continue
		}
		result = append(result, entry)
	}
	if binaryDirectory != "" {
		pathValue = binaryDirectory + string(os.PathListSeparator) + pathValue
	}
	if pathValue != "" {
		result = append(result, "PATH="+pathValue)
	}
	if root != "" {
		result = append(result, "GXB_OPERATOR_ROOT="+root)
	}
	return result
}

// TerminalEnvironment removes the secrets the agent can name and makes the
// terminal a colour one.
func TerminalEnvironment(source []string) []string {
	environment := make([]string, 0, len(source)+1)
	for _, entry := range source {
		name, _, found := strings.Cut(entry, "=")
		if !found || secretEnvironmentPattern.MatchString(name) {
			continue
		}
		if name == "TERM" {
			continue
		}
		environment = append(environment, entry)
	}
	return append(environment, "TERM=xterm-256color")
}

func (service *TerminalService) log(step string, item *terminal, extra map[string]any) {
	if service.ToolLog == nil {
		return
	}
	detail := map[string]any{
		"terminal_id": item.id,
		"session":     terminalSessionLabel(item.session),
	}
	for key, value := range extra {
		detail[key] = value
	}
	service.ToolLog.Write("terminal", step, "ok", detail)
}

func terminalSessionLabel(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:6])
}

func terminalIdentity() (string, string) {
	user := os.Getenv("USER")
	if user == "" {
		user = os.Getenv("LOGNAME")
	}
	if user == "" {
		user = "operator"
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "agent"
	}
	return user, host
}

// ParseTerminalCommand splits one submitted line with shell-word rules (single
// quotes, double quotes and backslash) without expansion and returns the argv
// run as gxb-operator. It reports false for shell syntax, an environment
// assignment, an unclosed quote or a first word that is not gxb-operator or a
// gxb-operator subcommand.
func ParseTerminalCommand(line string) ([]string, bool) {
	if hasShellSyntax(line) {
		return nil, false
	}
	words, ok := splitShellWords(line)
	if !ok || len(words) == 0 {
		return nil, false
	}
	if environmentAssignment.MatchString(words[0]) {
		return nil, false
	}
	if words[0] == "gxb-operator" {
		return words[1:], true
	}
	if !operatorSubcommands[words[0]] {
		return nil, false
	}
	return words, true
}

// hasShellSyntax refuses shell control, redirection, expansion and glob
// characters outside quotes; quoted text is one literal argument because the
// confined terminal never expands anything. A dollar or backtick in double
// quotes is still refused so command substitution never looks supported.
func hasShellSyntax(line string) bool {
	const forbidden = "|&;<>`$*?[](){}!~"
	inSingle, inDouble, escaped := false, false, false
	for _, character := range line {
		if character < 0x20 && character != '\t' {
			return true
		}
		if escaped {
			escaped = false
			continue
		}
		switch {
		case inSingle:
			inSingle = character != '\''
		case inDouble:
			switch character {
			case '\\':
				escaped = true
			case '"':
				inDouble = false
			case '`', '$':
				return true
			}
		case character == '\'':
			inSingle = true
		case character == '"':
			inDouble = true
		case character == '\\':
			escaped = true
		case strings.ContainsRune(forbidden, character):
			return true
		}
	}
	return false
}

// splitShellWords applies quoting and backslash escapes without any other
// shell processing.
func splitShellWords(line string) ([]string, bool) {
	words := make([]string, 0, 4)
	current := strings.Builder{}
	started := false
	inSingle := false
	inDouble := false
	for index := 0; index < len(line); index++ {
		character := line[index]
		switch {
		case inSingle:
			if character == '\'' {
				inSingle = false
			} else {
				current.WriteByte(character)
			}
			started = true
		case inDouble:
			switch character {
			case '"':
				inDouble = false
			case '\\':
				if index+1 >= len(line) {
					return nil, false
				}
				index++
				current.WriteByte(line[index])
			default:
				current.WriteByte(character)
			}
			started = true
		case character == '\'':
			inSingle = true
			started = true
		case character == '"':
			inDouble = true
			started = true
		case character == '\\':
			if index+1 >= len(line) {
				return nil, false
			}
			index++
			current.WriteByte(line[index])
			started = true
		case character == ' ' || character == '\t':
			if started {
				words = append(words, current.String())
				current.Reset()
				started = false
			}
		default:
			current.WriteByte(character)
			started = true
		}
	}
	if inSingle || inDouble {
		return nil, false
	}
	if started {
		words = append(words, current.String())
	}
	return words, true
}

// confinedProcess is one terminal without any shell: it echoes the page's
// keystrokes, edits one line and runs gxb-operator with the parsed argv.
type confinedProcess struct {
	binaryPath  string
	directory   string
	environment []string

	reader *io.PipeReader
	writer *io.PipeWriter

	ctx         context.Context
	stopContext context.CancelFunc
	done        chan struct{}

	writeMutex sync.Mutex
	closeOnce  sync.Once

	mutex         sync.Mutex
	line          []byte
	history       []string
	running       bool
	escapeState   int
	cancelCommand context.CancelFunc
	closed        bool
}

func newConfinedProcess(ctx context.Context, binaryPath, directory string, environment []string) *confinedProcess {
	reader, writer := io.Pipe()
	processContext, stopContext := context.WithCancel(ctx)
	return &confinedProcess{
		binaryPath:  binaryPath,
		directory:   directory,
		environment: environment,
		reader:      reader,
		writer:      writer,
		ctx:         processContext,
		stopContext: stopContext,
		done:        make(chan struct{}),
	}
}

func (process *confinedProcess) Read(buffer []byte) (int, error) {
	return process.reader.Read(buffer)
}

// Write accepts the page's keystrokes: printable characters are echoed into the
// line buffer, Enter submits it, backspace edits it, Ctrl-C cancels the line or
// the running command, and Ctrl-L clears the screen.
func (process *confinedProcess) Write(data []byte) (int, error) {
	process.mutex.Lock()
	if process.closed {
		process.mutex.Unlock()
		return 0, io.ErrClosedPipe
	}
	echo := make([]byte, 0, len(data))
	submitted := make([]string, 0, 1)
	promptAfterInterrupt := false
	for _, character := range data {
		if process.escapeState == 1 {
			if character == '[' || character == 'O' {
				process.escapeState = 2
			} else {
				process.escapeState = 0
			}
			continue
		}
		if process.escapeState == 2 {
			if character >= 0x40 && character <= 0x7e {
				process.escapeState = 0
			}
			continue
		}
		if character == 0x1b {
			process.escapeState = 1
			continue
		}
		if process.running {
			if character == 0x03 {
				process.cancelCommandLocked()
				echo = append(echo, "^C\r\n"...)
			} else if character == '\r' || character == '\n' {
				echo = append(echo, '\a')
			}
			continue
		}
		switch character {
		case '\r', '\n':
			echo = append(echo, '\r', '\n')
			submitted = append(submitted, string(process.line))
			process.line = process.line[:0]
		case 0x03:
			process.line = process.line[:0]
			echo = append(echo, "^C\r\n"...)
			promptAfterInterrupt = true
		case 0x7f, 0x08:
			if len(process.line) > 0 {
				_, size := utf8.DecodeLastRune(process.line)
				process.line = process.line[:len(process.line)-size]
				echo = append(echo, terminalEraseRune...)
			}
		case 0x0c:
			echo = append(echo, terminalClearScreen+TerminalPrompt...)
		default:
			if character >= 0x20 {
				process.line = append(process.line, character)
				echo = append(echo, character)
			}
		}
	}
	process.mutex.Unlock()
	process.write(echo)
	if promptAfterInterrupt {
		process.write([]byte(TerminalPrompt))
	}
	for _, line := range submitted {
		process.submit(line)
	}
	return len(data), nil
}

func (process *confinedProcess) Resize(uint16, uint16) error {
	return nil
}

func (process *confinedProcess) Pid() int {
	return 0
}

func (process *confinedProcess) Kill() error {
	process.shutdown()
	return nil
}

func (process *confinedProcess) Wait() error {
	<-process.done
	return nil
}

func (process *confinedProcess) Close() error {
	process.shutdown()
	return process.reader.Close()
}

func (process *confinedProcess) shutdown() {
	process.closeOnce.Do(func() {
		process.mutex.Lock()
		process.closed = true
		process.cancelCommandLocked()
		process.mutex.Unlock()
		process.stopContext()
		_ = process.writer.Close()
		close(process.done)
	})
}

func (process *confinedProcess) cancelCommandLocked() {
	if process.cancelCommand != nil {
		process.cancelCommand()
		process.cancelCommand = nil
	}
}

func (process *confinedProcess) write(data []byte) {
	if len(data) == 0 {
		return
	}
	process.writeMutex.Lock()
	defer process.writeMutex.Unlock()
	_, _ = process.writer.Write(data)
}

func (process *confinedProcess) submit(line string) {
	commandLine := strings.TrimSpace(line)
	if commandLine == "" {
		process.write([]byte(TerminalPrompt))
		return
	}
	process.mutex.Lock()
	if process.closed {
		process.mutex.Unlock()
		return
	}
	if process.running {
		process.mutex.Unlock()
		process.write([]byte("\r\nA command is still running; wait for it to finish or press Ctrl-C.\r\n" + TerminalPrompt))
		return
	}
	process.history = append(process.history, commandLine)
	if len(process.history) > terminalHistoryLimit {
		process.history = process.history[len(process.history)-terminalHistoryLimit:]
	}
	process.mutex.Unlock()

	switch commandLine {
	case "clear":
		process.write([]byte(terminalClearScreen + TerminalPrompt))
		return
	case "history":
		process.writeHistory()
		process.write([]byte(TerminalPrompt))
		return
	}
	argv, ok := ParseTerminalCommand(commandLine)
	if !ok {
		process.write([]byte(TerminalRefusal + "\r\n" + TerminalPrompt))
		return
	}
	process.mutex.Lock()
	if process.closed {
		process.mutex.Unlock()
		return
	}
	if process.running {
		process.mutex.Unlock()
		process.write([]byte("\r\nA command is still running; wait for it to finish or press Ctrl-C.\r\n" + TerminalPrompt))
		return
	}
	commandContext, commandCancel := context.WithCancel(process.ctx)
	process.running = true
	process.cancelCommand = commandCancel
	process.mutex.Unlock()
	go func() {
		err := process.runCommand(commandContext, argv)
		process.mutex.Lock()
		process.cancelCommandLocked()
		process.running = false
		process.mutex.Unlock()
		if err != nil {
			process.writeFailure(err)
		}
		process.write([]byte(TerminalPrompt))
	}()
}

func (process *confinedProcess) writeHistory() {
	process.mutex.Lock()
	history := append([]string(nil), process.history...)
	process.mutex.Unlock()
	for index, line := range history {
		process.write([]byte(fmt.Sprintf("%4d  %s\r\n", index+1, line)))
	}
}

func (process *confinedProcess) runCommand(ctx context.Context, argv []string) error {
	binary := process.commandBinary()
	if binary == "" {
		return errors.New("gxb-operator is not installed beside the agent")
	}
	command := exec.CommandContext(ctx, binary, argv...)
	command.Dir = process.directory
	command.Env = process.environment
	command.Stdin = strings.NewReader("")
	command.Stdout = confinedCommandOutput{process: process}
	command.Stderr = confinedCommandOutput{process: process}
	return command.Run()
}

func (process *confinedProcess) commandBinary() string {
	if process.binaryPath != "" {
		return process.binaryPath
	}
	pathValue := ""
	for _, entry := range process.environment {
		name, value, found := strings.Cut(entry, "=")
		if found && strings.EqualFold(name, "PATH") {
			pathValue = value
			break
		}
	}
	for _, directory := range filepath.SplitList(pathValue) {
		if directory == "" {
			directory = "."
		}
		candidate := filepath.Join(directory, "gxb-operator")
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0 {
			return candidate
		}
	}
	return ""
}

func (process *confinedProcess) writeFailure(err error) {
	var exitError *exec.ExitError
	if errors.As(err, &exitError) || errors.Is(err, context.Canceled) {
		return
	}
	process.write([]byte("Could not run gxb-operator: " + err.Error() + "\r\n"))
}

// confinedCommandOutput normalises a command's line endings for the page's
// terminal.
type confinedCommandOutput struct {
	process *confinedProcess
}

func (writer confinedCommandOutput) Write(data []byte) (int, error) {
	normalised := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	normalised = bytes.ReplaceAll(normalised, []byte("\n"), []byte("\r\n"))
	writer.process.write(normalised)
	return len(data), nil
}

func (output *terminalOutput) push(chunk []byte) {
	output.mutex.Lock()
	subscriber := output.subscriber
	if subscriber == nil {
		output.backlog = append(output.backlog, chunk...)
		if len(output.backlog) > terminalBacklogBytes {
			output.backlog = output.backlog[len(output.backlog)-terminalBacklogBytes:]
		}
		output.mutex.Unlock()
		return
	}
	output.mutex.Unlock()
	select {
	case subscriber.chunks <- chunk:
	case <-subscriber.done:
	}
}

func (output *terminalOutput) attach() *terminalSubscriber {
	output.mutex.Lock()
	defer output.mutex.Unlock()
	if output.exhausted {
		return nil
	}
	subscriber := &terminalSubscriber{chunks: make(chan []byte, terminalSubscriberSize), done: make(chan struct{})}
	if len(output.backlog) > 0 {
		subscriber.chunks <- output.backlog
		output.backlog = nil
	}
	if output.subscriber != nil {
		close(output.subscriber.done)
	}
	output.subscriber = subscriber
	return subscriber
}

func (output *terminalOutput) detach(subscriber *terminalSubscriber) {
	output.mutex.Lock()
	if output.subscriber == subscriber {
		output.subscriber = nil
		close(subscriber.done)
	}
	output.mutex.Unlock()
}

func (output *terminalOutput) exhaust() {
	output.mutex.Lock()
	output.exhausted = true
	if output.subscriber != nil {
		close(output.subscriber.done)
		output.subscriber = nil
	}
	output.mutex.Unlock()
}
