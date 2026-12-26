// Package runtime is the boundary between cadrei and the agent CLI its
// sessions run. Cadrei's own code (sessions, ls, allow, trust, health)
// talks to a Runtime; only an adapter, internal/runtime/claude, knows a
// CLI's flags, files, hooks and rule grammar. Claude Code is the only
// runtime, with no user-facing choice; the boundary keeps its specifics in
// one place, and lets tests run a fake.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

// MessagingKind is how a runtime's sessions send each other messages.
type MessagingKind int

const (
	NoMessaging MessagingKind = iota // cannot be a member or the orchestrator
	Native                           // the CLI's own cross-session messaging
)

// Capabilities say what a runtime supports, so a runtime that cannot run
// cadrei's sessions safely is refused instead of failing in odd ways.
type Capabilities struct {
	FixedDenies      bool          // it enforces cadrei's fixed denies; without it, members are refused
	PermissionModes  []string      // the PERMISSION_MODE values it understands
	Resume           bool          // resuming a conversation
	AssignSessionID  bool          // starting with a session id cadrei chose
	Trust            bool          // marking project folders as trusted
	Instructions     bool          // can hold the orchestrator's instructions
	OrchestratorHook bool          // can start sessions as the orchestrator
	Messaging        MessagingKind // how its sessions reach each other
}

// Role is what a session is for.
type Role int

const (
	Member Role = iota
	Orchestrator
)

// LaunchSpec is what cadrei knows about a session it starts.
type LaunchSpec struct {
	Role       Role
	Name       string // the session's name, its messaging address
	Cadrei     string // the cadrei's physical folder
	WorkDir    string
	Mode       string // cadrei's PERMISSION_MODE
	PromptFile string // instructions to add to the session's own
	Grants     string // the runtime's grants artifact (from Permissions().Prepare), or ""
	// Settings is a settings file of cadrei's own for a session with no
	// grants (the orchestrator's, with its snapshot hook), or "".
	Settings string
	// Allowed are commands the session runs without asking, each exactly
	// as written (the orchestrator's read-only cadrei commands).
	Allowed []string
	// Prompt is the session's first message, sent as the user's would be
	// (the orchestrator's seed), or "".
	Prompt string
	// Model and Effort are the session's model and effort level (7.11), or
	// "" for the runtime's own default.
	Model, Effort string
	// SessionID starts a new conversation with this id (cadrei chose it, to
	// resume it later); Resume continues the conversation with this id.
	// At most one is set, and only for a runtime with those capabilities.
	SessionID string
	Resume    string
}

// Command is what cadrei runs: in tmux for a member, or as a child process.
type Command struct {
	Argv []string
	Env  []string // KEY=value, added to cadrei's environment
	// Unset names variables of cadrei's environment the command starts
	// without: the marks of the session cadrei itself may run in.
	Unset []string
	Dir   string
}

// Install is a runtime found on this machine.
type Install struct {
	Path    string
	Version string
}

// Folder is a project folder: its name and its path as cadrei spells it.
type Folder struct {
	Name string
	Dir  string
}

// TrustResult is what happened to one folder's trust.
type TrustResult struct {
	Name   string
	State  string // "trusted", "already", "untrusted", "refused" or "skipped"
	Reason string
}

// Places are the physical folders a runtime's fixed denies must name:
// ~/.cadrei as resolved, and every known cadrei. Binary is the cadrei program
// a member's session hooks run (to keep its conversation id current).
type Places struct {
	Root    string
	Archive string // the archive folder's physical path (~/.cadrei-archive)
	Cadreis []string
	Binary  string
}

// Prepared is what Permissions().Prepare made for a start.
type Prepared struct {
	Grants   string   // the artifact for LaunchSpec.Grants, or "" when the member starts without
	Notes    []string // printed on stdout (a file was created)
	Warnings []string // printed on stderr
}

// Grant is one entry of a cadrei's grants, as cadrei allow list shows it.
type Grant struct {
	Kind  string // "rule", or "auto" for a plain-English allowance
	Entry string
	Once  bool      // a one-time grant, to be removed when its task is done
	Added time.Time // when a one-time grant was added
	Wide  bool      // the entry has a wildcard
}

// ErrGranted is returned when a grant is already there.
var ErrGranted = errors.New("already granted")

// ErrNoOnce is returned when there are no one-time grants to remove.
var ErrNoOnce = errors.New("there are no one-time grants")

// GrantStore is a cadrei's grants, opened for reading and changing.
type GrantStore interface {
	List() []Grant
	Stale() []string // one-time records whose grant is gone
	HasOnce() bool
	Add(kind, entry string, once bool) error
	// Remove takes out a grant by entry or number, or every one-time grant
	// for "--once". It returns what it removed and the stale records it
	// dropped.
	Remove(target string) (removed, stale []string, err error)
	Files() []string // the files to commit, inside the cadrei
}

// PermissionOps turn cadrei's grants into what the runtime enforces.
type PermissionOps interface {
	// Open reads the cadrei's grants, creating the file when create is set;
	// an error says why the file cannot be used.
	Open(cadrei string, create bool) (GrantStore, error)
	// Unchanged reports whether the grants file is as cadrei last wrote it,
	// recording it when it is what cadrei last committed.
	Unchanged(cadrei string) bool
	// Record remembers the grants file as cadrei wrote it.
	Record(cadrei string)
	// BuiltIn says what every member gets that cadrei allow list does not show.
	BuiltIn() string
	// Validate checks a grant before it is stored: a rule, or a
	// plain-English entry when auto is set. It returns a warning, or an
	// error saying why it is refused.
	Validate(cadrei string, known []string, rule string, auto bool) (warning string, err error)
	// Prepare makes sure the cadrei's grants file exists and writes what a
	// member starts with, with the fixed denies added.
	Prepare(cadrei string, places Places) Prepared
	// GrantsFile is where the cadrei's grants are stored.
	GrantsFile(cadrei string) string
}

// TrustOps mark project folders as trusted in the runtime.
type TrustOps interface {
	Mark(folders []Folder) (results []TrustResult, note string)
	Unmark(folders []Folder) (results []TrustResult, note string)
	// Protected lists folders the runtime loads code or settings from;
	// projects must never live inside them.
	Protected() []string
	// Loaded lists what in dir the runtime loads into a session started
	// there once dir is trusted (settings, hooks, commands, instructions),
	// as paths relative to dir, in a fixed order.
	Loaded(dir string) []string
	// Risky lists what can run commands or add tools for every member
	// once dir is trusted (settings with hooks, MCP servers, and skills,
	// agents or commands at any depth), as paths relative to dir: a
	// folder that has any is never trusted by a bare yes.
	Risky(dir string) []string
}

// Problem is one finding of the health check (M.4): what is wrong and the
// exact fix. A fatal problem stops plain cadrei before the runtime starts.
type Problem struct {
	What  string
	Fix   string
	Fatal bool
}

// InstructionOps put the orchestrator's instructions (cadrei's skill) where
// the runtime reads them: a link to the folder cadrei writes them to.
type InstructionOps interface {
	// Path is where the runtime looks for them.
	Path() string
	// Target is where Path links to. It returns an error wrapping
	// fs.ErrNotExist when there is nothing at Path, and ErrNotLink when
	// something other than a link is there.
	Target() (string, error)
	// Link makes Path a link to dir. It replaces a link, never anything else.
	Link(dir string) error
	// Unlink removes Path when it is a link to dir, and nothing else. It
	// reports whether it removed it.
	Unlink(dir string) (bool, error)
	// OldClone reports whether dir is a clone of cadre 0.1.x, which
	// installed itself as a git checkout holding its command, its skill and
	// its hook script.
	OldClone(dir string) bool
}

// ErrNotLink is returned for a path cadrei would link that holds something
// else.
var ErrNotLink = errors.New("not a link")

// HookOps manage the hook that makes every new session the orchestrator.
type HookOps interface {
	// File is the settings file that holds the hook.
	File() string
	// Find returns the program each orchestrator hook in File runs: a cadrei
	// binary, or a 0.1.x hook script.
	Find() ([]string, error)
	// Set makes `<binary> hook orchestrator` the only orchestrator hook,
	// replacing others. It returns false when it already was.
	Set(binary string) (bool, error)
	// Remove takes out the orchestrator hooks that run binary, and leaves
	// every other hook. It reports whether it removed any.
	Remove(binary string) (bool, error)
	// Outdated reports whether the hook for binary is written in an older
	// form, which Set rewrites.
	Outdated(binary string) (bool, error)
	// Output is what the hook prints to give a new session text.
	Output(text string) []byte
	// SnapshotSettings writes, in dir, the orchestrator's settings file:
	// a session start hook that runs `<binary> hook snapshot`, so the
	// orchestrator gets a fresh snapshot on startup and on resume, and
	// cadrei's other orchestrator hooks; with memory set, the folder its
	// own memory lives in. A "" binary leaves the hooks out. It returns
	// the file, for LaunchSpec.Settings, or "" with neither.
	SnapshotSettings(dir, binary, memory string) (string, error)
}

// MemoryOps is where the runtime keeps a session's own memory.
type MemoryOps interface {
	// Folders are the folders the runtime keeps the memory of sessions in
	// dir in, the one it writes to first: dir's real path and dir as
	// written can name two.
	Folders(dir string) []string
}

// NeedOps checks what a crew says it needs from the runtime. Every check
// only reads files: it runs nothing and changes nothing.
type NeedOps interface {
	// Plugin reports whether the runtime has the plugin name installed,
	// and the command that installs it. An error means it couldn't tell.
	Plugin(name string) (installed bool, fix string, err error)
	// Browser reports whether the runtime's browser extension is
	// installed (for a member with needs: chrome), and how to get it. An
	// error means it couldn't tell.
	Browser() (installed bool, fix string, err error)
}

// ContextUse is how full a session's context is, as its transcript says.
type ContextUse struct {
	// Tokens is the size of the request behind the session's last reply:
	// the context it has in use.
	Tokens int
	// Window is the model's context window, when it's certain, else 0.
	Window int
	// At is when that reply came.
	At time.Time
	// Compacted is when the conversation was compacted, when nothing was
	// said since: Tokens is then 0, the new size not known yet.
	Compacted time.Time
}

// Percent is how full the window is, or -1 when the window isn't known.
func (c ContextUse) Percent() int {
	if c.Window <= 0 || !c.Compacted.IsZero() {
		return -1
	}
	return c.Tokens * 100 / c.Window
}

// StateEvent is one of a member's hook events, as cadrei's member states
// read it.
type StateEvent struct {
	Name       string // one of the Ev names, or "" for an event that changes nothing
	Question   bool   // a permission request that is a question to the user
	Session    string // the conversation id
	Transcript string // the conversation's transcript
	// The runtime's own name for the event, the tool and the runtime's id
	// for the tool call, and a notification's type. Never what the tool
	// was given. Hook and Notice are one plain word (TraceWord); the tool
	// and the id are as the hook got them, for matching, and the trace
	// notes them only when they're one plain word too.
	Hook   string
	Tool   string
	ToolID string
	Notice string
	// NoPrompt: the member's own screen, read when an idle reminder comes
	// while a request is open, or a call ends that one may belong to,
	// shows no prompt.
	NoPrompt bool
	// InputKey is a digest of what the tool got, so a permission request,
	// which names no call, is matched to the call it belongs to.
	InputKey string
	// Request is what a permission request or a question asks the user,
	// as the runtime passed it to the hook: never the member's own
	// description of it. For EvPromptShown, cadrei reads it off the screen.
	Request *Request
	// For EvDenied: why the runtime's auto mode denied the call, in its
	// own words (one printable line, RequestText), and the folder the
	// member ran it in.
	Reason, Dir string
	// Mode is the session's permission mode as the hook's input names it
	// (one plain word, TraceWord), or "" when it doesn't say.
	Mode string
}

// Request is what a member asks the user: a tool it wants to run, or a
// question. Every text is one printable line (RequestText).
type Request struct {
	Tool    string // the tool, as the runtime names it
	Summary string // what it would run or touch: a command, a path, a URL
	// Full is Summary whole, when Summary had to be cut short (at most
	// FullLimit, cut again past that), so an answer can check it all.
	Full string
	// Altered: what it would run held characters Summary shows otherwise
	// (Altered), so Summary isn't the command itself.
	Altered  bool
	Question string   // a question's text, for a question
	Options  []string // a question's option labels, at most MaxOptions
	// Multi: a question that has no options, more options than recorded,
	// or more questions than recorded, so only its window can answer it.
	Multi bool
	// Parts are each of its questions, when it holds more than one, or
	// takes more than one pick (Question and Options are the first's).
	Parts []Part
	// For a question: its header, as the member wrote it, and each
	// option's description, one for each of Options ("" for none).
	Header       string
	Descriptions []string
	// Exact: a question cadrei holds whole and knows every part of. Its
	// input held one question with one pick and only the fields cadrei
	// knows, none twice, and no text of it was cut or changed when cadrei
	// made it one printable line (ExactText). Any doubt leaves it false.
	Exact bool
}

// Part is one question of a request that holds several, or takes more
// than one pick.
type Part struct {
	Question string
	Options  []string // at most MaxOptions
	Multi    bool     // it takes one or more picks
}

// StartScreen is a screen a runtime shows before its prompt that waits on
// the user to pick one of its options: a folder's trust, a login method.
// Every text is one printable line (RequestText).
type StartScreen struct {
	Kind    string   // what it asks: one of the Start kinds
	Title   string   // what it asks, in the runtime's words
	Options []string // its options' labels, top down
	At      int      // the option its pointer is at, from 0
	// Multi: only its window can answer it (it takes several picks, or not
	// all its options show).
	Multi bool
}

// Start screen kinds.
const (
	StartTrust   = "trust"      // trust the folder it runs in
	StartLogin   = "login"      // pick how to log in
	StartStyle   = "text-style" // pick a text style
	StartServer  = "mcp-server" // use an MCP server a project file names
	StartAPIKey  = "api-key"    // use an API key found in the environment
	StartBypass  = "bypass"     // accept running with no permission checks
	StartImports = "imports"    // allow instruction files from outside the folder
	StartOther   = "other"      // one the runtime doesn't know
)

// Limits on a request's text.
const (
	SummaryLimit = 300
	FullLimit    = 8000
	OptionLimit  = 80
	MaxOptions   = 6
	MaxParts     = 4
)

// traceRule is what a hook's own names and ids may be in a member's
// trace: one word, so the trace never holds anything else the hook got.
var traceRule = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// TraceWord is s when it fits traceRule, or "".
func TraceWord(s string) string {
	if !traceRule.MatchString(s) {
		return ""
	}
	return s
}

// Altered reports whether RequestText changes text other than by its line
// breaks and its length: it holds a tab, or a control or invisible
// character, so what cadrei shows isn't the text itself.
func Altered(text string) bool {
	return strings.ContainsFunc(strings.ReplaceAll(text, "\r\n", "\n"), func(r rune) bool {
		return r != '\n' && (r == '\t' || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Co, r) || r == ' ' || r == ' ' || r == '￼')
	})
}

// RequestText makes text one printable line of at most limit characters:
// a line break shows as ⏎, any other control or invisible character as ?,
// and what's past the limit is cut, with an ellipsis.
func RequestText(text string, limit int) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var b strings.Builder
	n := 0
	for _, r := range text {
		if n == limit {
			return strings.TrimRight(b.String(), " ") + "…"
		}
		switch {
		case r == '\n':
			r = '⏎'
		case r == '\t':
			r = ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.Is(unicode.Co, r), r == '\u2028', r == '\u2029', r == '\ufffc':
			r = '?'
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// ExactText reports whether text is shown exactly as it is, at most limit
// characters long: RequestText changes nothing in it and cuts nothing. A
// line break, a tab, a control or invisible character, and any space that
// isn't the plain one (a no-break space reads as one and isn't) each make
// it not exact.
//
// So do the characters that draw as nothing, or change how the one before
// them draws, without being a control or a format character: a variation
// selector, the combining grapheme joiner, a blank Hangul filler, the
// Braille blank, and more than two combining marks in a row (two is what
// writing systems that stack marks use).
func ExactText(text string, limit int) bool {
	marks := 0
	odd := strings.ContainsFunc(text, func(r rune) bool {
		if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) {
			marks++
		} else {
			marks = 0
		}
		return marks > 2 || r != ' ' && (unicode.IsSpace(r) || unicode.Is(unicode.Zs, r)) || unseen(r)
	})
	return RequestText(text, limit) == text && !Altered(text) && !odd && !strings.ContainsAny(text, "\n\r⏎")
}

// unseen reports whether r draws as nothing, or only changes how the
// character before it draws, though it's no control or format character.
func unseen(r rune) bool {
	switch {
	case r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF, r >= 0x180B && r <= 0x180F: // variation selectors
		return true
	case r == 0x034F, r == 0x115F, r == 0x1160, r == 0x3164, r == 0xFFA0, r == 0x2800, r == 0x17B4, r == 0x17B5:
		return true
	}
	return false
}

// State event names.
const (
	EvPrompt       = "prompt"        // a prompt arrived: working
	EvToolUse      = "tool"          // a tool call starts: working, unless a prompt is open
	EvToolDone     = "tool-done"     // a tool call ended, done or failed: its prompt is over
	EvPromptShown  = "prompt-shown"  // the runtime says a prompt is up: the catch-all
	EvPermission   = "permission"    // it asks the user: waiting
	EvStop         = "stop"          // its turn ended: idle
	EvStopFailure  = "stop-failure"  // its turn ended on an error: idle
	EvStart        = "start"         // its session started: idle
	EvIdleReminder = "idle-reminder" // the runtime reminds the user it is idle
	EvDenied       = "denied"        // its auto mode denied a tool call, which won't run
	EvEnd          = "end"           // its session ended
)

// SessionOps are a runtime's conversations, for resuming them.
type SessionOps interface {
	// NewID is a new conversation id, for LaunchSpec.SessionID.
	NewID() string
	// Exists reports whether the conversation with this id can still be
	// resumed in dir, the folder it ran in (its transcript is where the
	// runtime looks for that folder).
	Exists(id, dir string) bool
	// Transcript describes the conversation's transcript for dir: when it
	// was last written and its size, or ok false when there is none. A
	// resumed run that changed neither did not get going.
	Transcript(id, dir string) (mod time.Time, size int64, ok bool)
	// FromHook reads the conversation id from what a session start hook
	// receives, or "".
	FromHook(input io.Reader) string
	// StateEvent reads what a member's hook receives.
	StateEvent(input io.Reader) StateEvent
	// TranscriptFile is the conversation's transcript, or "".
	TranscriptFile(id, dir string) string
	// Context reads how full a session's context is from its transcript,
	// for a session started with model (cadrei's setting for it, or "").
	// It reports false with nothing to say: no transcript, or no reply
	// yet.
	Context(transcript, model string) (ContextUse, bool)
	// UnansweredPrompt reports whether the last prompt in a transcript is
	// text, with no reply after it.
	UnansweredPrompt(transcript, text string) bool
	// SafeguardStop reports whether the runtime's safeguards stopped the
	// last reply in a transcript, with no normal reply since, and when.
	// It reads only the end of the file; anything it can't read is no stop.
	SafeguardStop(transcript string) (at time.Time, stopped bool)
	// Ready reports whether a session's screen shows its prompt, waiting
	// for input: it got going.
	Ready(screen string) bool
	// Waiting reports whether a session's screen is one the runtime shows
	// before its prompt and waits on the user (a login, trust or first-run
	// screen): it got going. Only screens it knows count, so a command that
	// printed a line and is about to end isn't taken for one.
	Waiting(screen string) bool
	// StartScreen reads a screen the runtime shows before its prompt that
	// waits on the user to pick an option: what it asks, its options and
	// where its pointer is. ok is false when the screen shows none.
	StartScreen(screen string) (s StartScreen, ok bool)
	// ShellCall reads what the guard hook receives before a tool runs:
	// the command line when the tool runs one in a shell, and the
	// session's permission mode. An error says the input couldn't be read,
	// which the guard counts as a command it can't let run.
	ShellCall(input io.Reader) (ShellCall, error)
	// Ask is the guard's answer that has the runtime ask the user before
	// the call runs, with why as cadrei's text in its prompt.
	Ask(why string) []byte
	// Allow is the guard's answer that lets the call run with no prompt,
	// with why as cadrei's text. The guard gives it for one thing only: an
	// answer to a routine question, while the user has trust on.
	Allow(why string) []byte
	// AllowKnown reports whether the session that wrote transcript runs a
	// version of the runtime whose hook allow is known to skip the prompt
	// and nothing else. A version it can't learn is not known.
	AllowKnown(transcript string) bool
	// OwnTranscript is the transcript of the session this process runs
	// under, started in dir, or "" when it can't tell.
	OwnTranscript(dir string) string
	// SessionSettings reads a process's command line: whether it's one of
	// the runtime's sessions, and the settings file it was started with,
	// or "".
	SessionSettings(args string) (settings string, ok bool)
	// InSession reports whether this process's environment carries the
	// marks the runtime sets in what its sessions run.
	InSession() bool
	// Sent reads what the orchestrator's notify hook receives after a
	// message it sent: the message's target, whether it asked to hear when
	// that session goes idle, and whether a subagent sent it. ok is false
	// for input that isn't one sent message.
	Sent(input io.Reader) (s Sent, ok bool)
	// SentContext is the notify hook's answer: text added to the
	// orchestrator's context after the send.
	SentContext(text string) []byte
}

// ShellCall is a tool call the guard reads.
type ShellCall struct {
	Command string // the command line
	Shell   bool   // the tool runs Command in a shell; else it runs none
	// Mode is the session's permission mode as the runtime names it
	// (Claude Code: default, acceptEdits, auto, plan, dontAsk,
	// bypassPermissions), or "" when the input doesn't say.
	Mode string
	// Dir is the folder the session runs it in, or "" when the input
	// doesn't say.
	Dir string
	// Transcript is the session's transcript, as the input names it, or
	// "".
	Transcript string
	// Subagent: the call isn't the session's main conversation's own. A
	// subagent made it, or the input marks who made it in a way the
	// runtime's reader doesn't know. The guard never allows such a call.
	Subagent bool
}

// Sent is a message the orchestrator sent, as its notify hook reads it.
type Sent struct {
	To       string // the target as written, a name or an address
	Notify   bool   // it asked to hear when the target goes idle
	Subagent bool   // a subagent sent it, not the main conversation
}

// Probe is what the first run checks about the runtime.
type Probe struct {
	Installed bool   // its command is on PATH
	Runs      bool   // it answers --version
	Version   string // as it says it
	Login     string // "yes", "no", or "unknown" (too old to ask, or no answer in time)
	// Notice is something to tell the user about this version, or nil.
	Notice *Problem
}

// Problems are what a probe found wrong with the runtime, called title,
// each with its fix from help: the full health check's and the doctor's.
func (p Probe) Problems(title string, help InstallHelp) []Problem {
	var out []Problem
	switch {
	case !p.Runs:
		out = append(out, Problem{What: p.Says(title), Fatal: true, Fix: "Reinstall it with " + help.Reinstall})
	case p.Login == LoggedOut:
		out = append(out, Problem{What: p.Says(title), Fix: "Log in with " + help.Login + "."})
	case p.Login != LoggedIn:
		out = append(out, Problem{What: p.Says(title)})
	}
	if p.Notice != nil {
		out = append(out, *p.Notice)
	}
	return out
}

// Says is what the checks say about the runtime, called title: that it
// isn't installed, won't start, or how its login stands. The first run's
// screen and the full health check both say it this way.
func (p Probe) Says(title string) string {
	switch {
	case !p.Installed:
		return title + " isn't installed."
	case !p.Runs:
		return title + " is installed but won't start."
	case p.Login == LoggedIn:
		return title + " " + p.Version + ", logged in"
	case p.Login == LoggedOut:
		return title + " " + p.Version + ", not logged in yet"
	}
	return title + " " + p.Version + ". Couldn't check your login. If it asks, log in."
}

// InstallHelp is how to install the runtime: its Homebrew commands and its
// web page. Login is the command that logs the user in.
type InstallHelp struct{ Install, Reinstall, URL, Login string }

// Login states.
const (
	LoggedIn    = "yes"
	LoggedOut   = "no"
	LoginUnsure = "unknown"
)

// Runtime is an agent CLI cadrei can run sessions with.
type Runtime interface {
	Name() string
	Title() string // the product's name, for messages: "Claude Code"
	Model() string // the model's name, whose safeguards can stop a reply: "Claude"
	// ModelHint says what a model name looks like, for an error: "an alias
	// such as ..., or a full name such as ...".
	ModelHint() string
	// SessionVars are the variables the runtime sets about its own session
	// for the programs it runs. A session cadrei starts from inside one
	// (the orchestrator's cadrei up) must not take them as its own, and no
	// tmux server may keep them.
	SessionVars() []string
	// SetupVars are the variables that point the runtime at a setup of
	// its own, whatever HOME is (its config folder): a development build
	// refuses one outside a temporary folder.
	SetupVars() []string
	Caps() Capabilities
	Detect() (Install, error)
	// Health is the runtime's part of the health check: it is installed,
	// and, when full, it runs and is logged in; and nothing in the cadreis'
	// folders changes what their sessions load.
	Health(full bool, cadreis []string) []Problem
	// Probe runs the runtime to say whether it works, its version and
	// whether the user is logged in. Ending ctx stops what it runs.
	Probe(ctx context.Context) Probe
	// Help is how to install or reinstall it.
	Help() InstallHelp
	// Login builds the command that logs the user in, run in their own
	// terminal.
	Login() (Command, error)
	// Launch builds the command for a session; the caller runs it.
	Launch(LaunchSpec) (Command, error)
	// BuildDir is where cadrei writes a cadrei's generated prompts and
	// grants artifacts for this runtime.
	BuildDir(cadrei string) string
	Permissions() PermissionOps
	Trust() TrustOps
	Instructions() InstructionOps
	Hooks() HookOps
	Sessions() SessionOps
	Memory() MemoryOps
	Needs() NeedOps
}

var (
	registry    = map[string]Runtime{}
	defaultName string
)

// Register adds a runtime. Adapters call it from init.
func Register(r Runtime) { registry[r.Name()] = r }

// RegisterDefault adds the runtime used when nothing names one.
func RegisterDefault(r Runtime) {
	Register(r)
	defaultName = r.Name()
}

// Default is the name of the runtime used when nothing names one.
func Default() string { return defaultName }

// Supported lists the runtimes this build accepts, sorted.
func Supported() []string {
	var out []string
	for n := range registry {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Get returns a runtime by name, refusing one this build does not have.
func Get(name string) (Runtime, error) {
	if r, ok := registry[name]; ok {
		return r, nil
	}
	return nil, fmt.Errorf("runtime %s is not supported yet (supported: %s)", name, strings.Join(Supported(), ", "))
}

// CanOrchestrate refuses a runtime that cannot be the orchestrator:
// it needs a place for the orchestrator's instructions, a way to start a
// session as the orchestrator, and messaging to reach the members.
func CanOrchestrate(r Runtime) error {
	caps := r.Caps()
	if !caps.Instructions || !caps.OrchestratorHook || caps.Messaging == NoMessaging {
		return fmt.Errorf("runtime %s cannot be the orchestrator (it needs instructions, an orchestrator start and messaging)", r.Name())
	}
	return nil
}

// Usable refuses a runtime that cannot run a member safely or reach the
// orchestrator: one without the fixed denies, or without messaging.
func Usable(r Runtime, mode string) error {
	caps := r.Caps()
	if !caps.FixedDenies {
		return fmt.Errorf("runtime %s cannot enforce cadrei's fixed denies, so its members are refused", r.Name())
	}
	if caps.Messaging == NoMessaging {
		return fmt.Errorf("runtime %s has no way to message the orchestrator, so it cannot run members", r.Name())
	}
	for _, m := range caps.PermissionModes {
		if m == mode {
			return nil
		}
	}
	return fmt.Errorf("runtime %s has no permission mode %s (it has: %s)", r.Name(), mode, strings.Join(caps.PermissionModes, ", "))
}
