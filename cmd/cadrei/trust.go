//go:build !windows

package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/rafi-ramdhani/cadrei/internal/cadreis"
	"github.com/rafi-ramdhani/cadrei/internal/conf"
	"github.com/rafi-ramdhani/cadrei/internal/fsx"
	"github.com/rafi-ramdhani/cadrei/internal/runtime"
	"github.com/rafi-ramdhani/cadrei/internal/trust"
)

// cadrei trust: your standing approval for your orchestrator to answer
// your members' routine questions for you. It's off until you turn it on,
// it's kept on this machine only (never in the crew's git), and it stays
// on until you turn it off.
//
// Turning it on is yours alone: in your own terminal, with no Claude Code
// session above it, by typing a word there. A member can't run any of
// this, and your orchestrator can only look or turn it off.

// trustUsage is the line for a form cadrei trust doesn't have.
func trustUsage() string {
	return "Use " + cmd("cadrei trust") + " to see it, " + cmd("cadrei trust on") + " or " + cmd("cadrei trust off") + " to change it, or " + cmd("cadrei trust log") + " to see what was answered. To trust a project's folder, that's " + cmd("cadrei project trust") + "."
}

// runTrust is cadrei trust: whether it's on, since when, and how many
// answers went out under it.
func runTrust(e *env) int {
	if len(e.args) > 0 {
		return e.failWith(trustUsage())
	}
	if e.memberAnyway("look at or change cadrei trust") {
		return 1
	}
	rt, err := runtime.Get(runtimeName())
	if err != nil {
		return e.fail("%s", err)
	}
	r, ok := e.resolve()
	if !ok {
		return 1
	}
	build := rt.BuildDir(r.Path)
	entry, on, why := trust.Status(r.Path)
	switch {
	case on:
		e.note("", markDone, "Trust is on for "+printable(r.Name)+", since "+entry.Since.Local().Format("2006-01-02")+": your orchestrator answers your members' routine questions for you.")
	case why != "":
		e.note("", markWarn, "Trust is off for "+printable(r.Name)+": "+why+". Turn it on again with "+cmd("cadrei trust on")+", in your own terminal.")
	default:
		e.say("Trust is off for %s: you answer every question yourself.", printable(r.Name))
	}
	for _, l := range trustCountLines(r.Path, build, on) {
		e.note("", l.mark, l.what)
	}
	if note := modeNote(e.mode(e.conf(r))); on && note != "" {
		e.note("", markWarn, note)
	}
	if on {
		e.say("See the answers with %s. Turn it off with %s.", cmd("cadrei trust log"), cmd("cadrei trust off"))
	} else if why == "" {
		e.say("Turn it on with %s, in your own terminal.", cmd("cadrei trust on"))
	}
	return 0
}

// trustCountLines say what the counts and the log add up to: how many
// answers were your orchestrator's, counts that can't be read, and log
// lines that are missing or were added.
func trustCountLines(crew, build string, on bool) []doctorLine {
	c, ok := trust.ReadCounts(crew)
	if !ok {
		if on {
			return []doctorLine{{mark: markWarn, what: "The trust counts can't be read, so your orchestrator answers nothing for you until you run " + cmd("cadrei trust on") + " again, in your own terminal."}}
		}
		return nil
	}
	var out []doctorLine
	if c.Written > 0 || on {
		out = append(out, doctorLine{mark: markDone, what: fmt.Sprintf("%d of %s to routine questions %s your orchestrator's.", c.Pressed, count(c.Written, "answer"), wasWere(c.Pressed))})
	}
	switch missing, _ := trust.Missing(crew, build); {
	case missing > 0:
		out = append(out, doctorLine{mark: markWarn, what: count(missing, "log line") + " " + isAre(missing) + " missing from the trust log: cadrei wrote more than it holds, and didn't drop them itself."})
	case missing < 0:
		out = append(out, doctorLine{mark: markWarn, what: "The trust log holds " + count(-missing, "line") + " that cadrei didn't write."})
	}
	return append(out, trustUnread(build)...)
}

// trustUnread says how many lines of the trust log don't read as cadrei's
// own. The counts show a line removed or added, never one changed: a line
// written over still counts as a line, so it's said here.
func trustUnread(build string) []doctorLine {
	lines, held := trust.ReadLog(build, true)
	if bad := held - len(lines); bad > 0 {
		return []doctorLine{{mark: markWarn, what: count(bad, "line") + " in the trust log can't be read: something changed " + itOrThem(bad) + " after cadrei wrote " + itOrThem(bad) + ".",
			fix: []string{"Look at the log yourself, in " + unbroken(display(trust.LogPath(build))) + "."}}}
	}
	return nil
}

// modeNote says, for a crew whose members start in a mode trust doesn't
// cover, that nothing is covered for them, or "". It goes by the mode
// members start in: one switched in its own window is on its own record.
func modeNote(mode string) string {
	if trustModes[mode] {
		return ""
	}
	return "Your members run in " + printable(mode) + " mode, so nothing is covered for them: trust covers a member in default, accept-edits or auto mode only."
}

func wasWere(n int) string {
	if n == 1 {
		return "was"
	}
	return "were"
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// trustTerminal opens the terminal cadrei trust on reads the typed word
// from: the controlling terminal itself, so a pipe or a file can't stand
// in for it. Tests set their own.
var trustTerminal = func() (read func() (string, error), write func(string), done func(), ok bool) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, nil, false
	}
	if !term.IsTerminal(int(tty.Fd())) {
		tty.Close()
		return nil, nil, nil, false
	}
	in := bufio.NewReader(tty)
	return func() (string, error) { return in.ReadString('\n') }, func(s string) { fmt.Fprint(tty, s) }, func() { tty.Close() }, true
}

// sessionAbove reports whether one of the runtime's sessions is among
// this process's parents, by the process list. When the list can't be
// read, it says yes: no session above is something cadrei has to know.
var sessionAbove = func(rt runtime.Runtime) bool {
	out, err := exec.Command("ps", "-A", "-ww", "-o", "pid=,ppid=,args=").Output()
	if err != nil {
		return true
	}
	parent, args := map[int]int{}, map[int]string{}
	for _, line := range strings.Split(string(out), "\n") {
		var p, pp int
		if n, _ := fmt.Sscan(line, &p, &pp); n != 2 {
			continue
		}
		parent[p] = pp
		args[p] = strings.Join(strings.Fields(line)[2:], " ")
	}
	if _, known := parent[selfPID()]; !known {
		return true
	}
	for p, n := parent[selfPID()], 0; p > 1 && n < 256; p, n = parent[p], n+1 {
		if _, ok := rt.Sessions().SessionSettings(args[p]); ok {
			return true
		}
	}
	return false
}

// runTrustOn is cadrei trust on. It works only for the user: not in a
// member, not in a member's window, not under any of the runtime's
// sessions (the crew's own orchestrator included, by the process list and
// by the runtime's marks in the environment), and only with a terminal to
// read the typed word from. Nothing in a hook's input tells a line the
// user typed with ! from one the orchestrator's tools ran, so inside a
// session cadrei can't know who is turning it on.
func runTrustOn(e *env) int {
	if len(e.args) > 0 {
		return e.failWith(trustUsage())
	}
	if e.memberAnyway("turn cadrei trust on") {
		return 1
	}
	rt, err := runtime.Get(runtimeName())
	if err != nil {
		return e.fail("%s", err)
	}
	if rt.Sessions().InSession() || os.Getenv("CADREI_ORCHESTRATOR") != "" || sessionAbove(rt) {
		return e.failWith("Only you can turn this on, in your own terminal, outside "+rt.Title()+".",
			"Open a terminal and run "+cmd("cadrei trust on")+" there.")
	}
	r, ok := e.resolve()
	if !ok {
		return 1
	}
	read, write, done, ok := trustTerminal()
	if !ok {
		return e.failWith("cadrei trust on needs a terminal to read your answer from.", "Run "+cmd("cadrei trust on")+" in your own terminal.")
	}
	defer done()
	name := printable(r.Name)
	e.say("Turn trust on for %s?", name)
	e.say("")
	e.screen("Your orchestrator will answer your members' routine questions for you, with no press from you.")
	e.say("")
	e.screen(bold("What it covers"))
	e.bullet("A question a member marked routine: a pick between ways to do its task, or a go-ahead for a step its task names and that can be undone.")
	e.bullet("Only one question with one pick, short enough for cadrei to show whole, from a member in default, accept-edits or auto mode.")
	e.say("")
	e.screen(bold("What it never covers"))
	e.bullet("A permission prompt, a plan approval, a start-up screen, a guard stop, or anything that isn't a question.")
	e.bullet("A question a member didn't mark routine. That one may be asking for your own yes.")
	e.bullet("A question with several picks, with a preview, or with text that looks like a password or a key.")
	e.say("")
	e.screen("A routine answer is a go-ahead for that one step. It's never your own yes.")
	e.screen("Your orchestrator reads these questions in your place, and you see its answers afterwards, in the log. A member that was misled can mark a question routine that isn't.")
	e.screen("For a member in auto mode there's one more risk. If a misled member asks a routine question and your orchestrator answers yes, each such yes may help one action through that the member's auto mode would have stopped. Those are the serious ones: a push over a branch, a merge that deploys, a downloaded script run, files sent out. You'd see it in the log afterwards, and a log can't undo it.")
	if note := modeNote(e.mode(e.conf(r))); note != "" {
		e.say("")
		e.note("  ", markWarn, note)
	}
	e.screen("Cadrei writes down every one: " + cmd("cadrei trust log") + ". It stays on, on this machine, until you run " + cmd("cadrei trust off") + ".")
	e.say("")
	write("  Type on to turn it on, or anything else to leave it off: ")
	line, err := read()
	if err != nil || strings.TrimSpace(line) != "on" {
		e.say("")
		e.screen("Nothing was changed. Trust is still off.")
		return 1
	}
	build := rt.BuildDir(r.Path)
	// Counts that don't read start again at zero, and none of an old
	// log's lines would be counted: it moves aside first.
	var aside []string
	if _, readable := trust.ReadCounts(r.Path); !readable && trust.HasLog(build) {
		aside = trust.LogAside(build, time.Now())
	}
	kept, err := trust.TurnOn(r.Path, version, time.Now())
	if err != nil {
		return e.failWith("Couldn't turn trust on: " + strings.TrimSuffix(err.Error(), ".") + ".")
	}
	e.say("")
	e.note("", markDone, "Trust is on for "+name+". Your orchestrator answers routine questions for you.")
	if kept {
		if c, ok := trust.ReadCounts(r.Path); ok && c.Written > 0 {
			e.show("  ", fmt.Sprintf("The log goes on from before: %s so far.", count(c.Written, "answer")))
		}
	}
	for _, p := range aside {
		e.show("  ", "The old log couldn't be matched to its counts, so it's moved to "+unbroken(display(p))+".")
	}
	e.show("  ", "An orchestrator that's open now picks it up at its next answer. Turn it off with "+cmd("cadrei trust off")+".")
	return 0
}

// runTrustOff is cadrei trust off: the safe direction, so it runs
// anywhere but in a member.
func runTrustOff(e *env) int {
	if len(e.args) > 0 {
		return e.failWith(trustUsage())
	}
	if e.memberAnyway("turn cadrei trust off") {
		return 1
	}
	r, ok := e.resolve()
	if !ok {
		return 1
	}
	was, err := trust.TurnOff(r.Path)
	if err != nil {
		return e.failWith("Couldn't turn trust off: "+strings.TrimSuffix(err.Error(), ".")+".",
			"Delete "+unbroken(display(trust.EntryPath()))+" yourself to turn it off for every crew.")
	}
	if !was {
		e.say("Trust was already off for %s.", printable(r.Name))
		return 0
	}
	e.note("", markDone, "Trust is off for "+printable(r.Name)+". Every question comes to you again.")
	return 0
}

// trustLogShown is how many answers cadrei trust log shows without --all.
const trustLogShown = 20

// runTrustLog is cadrei trust log [--all]: the answers to covered
// questions while trust was on, newest first, whoever gave them.
func runTrustLog(e *env) int {
	all := len(e.args) == 1 && e.args[0] == "--all"
	if len(e.args) > 0 && !all {
		return e.failWith(trustUsage())
	}
	if e.memberAnyway("read the trust log") {
		return 1
	}
	rt, err := runtime.Get(runtimeName())
	if err != nil {
		return e.fail("%s", err)
	}
	r, ok := e.resolve()
	if !ok {
		return 1
	}
	build := rt.BuildDir(r.Path)
	// Without --all, the newer file's newest answers. With it, both files.
	lines, _ := trust.ReadLog(build, all)
	_, on, _ := trust.Status(r.Path)
	if len(lines) == 0 {
		e.say("No routine question was answered under trust yet.")
	}
	slices.Reverse(lines)
	shown := lines
	if !all && len(shown) > trustLogShown {
		shown = shown[:trustLogShown]
	}
	for _, l := range shown {
		who := "you"
		if l.By == trust.ByTrust {
			who = "your orchestrator"
		}
		e.say("%s", l.T.Local().Format("2006-01-02 15:04")+"  "+printable(l.Member)+" ("+printable(l.Code)+"), answered by "+who)
		e.say("%s", "    "+printable(l.Question))
		for i, o := range l.Options {
			pick := "  "
			if i+1 == l.Pick {
				pick = "> "
			}
			text := strconv.Itoa(i+1) + ". " + printable(o.Label)
			if o.Description != "" {
				text += " (" + printable(o.Description) + ")"
			}
			e.say("%s", "    "+pick+text)
		}
		e.say("%s", "    "+trustEnding(l.Ended))
		e.say("")
	}
	if more := len(lines) - len(shown); more > 0 {
		e.say("%s", count(more, "older answer")+" not shown. See them all with "+cmd("cadrei trust log --all")+".")
	}
	if c, ok := trust.ReadCounts(r.Path); ok && c.Dropped > 0 {
		e.say("%s", count(c.Dropped, "older line")+" "+wasWere(c.Dropped)+" dropped when the log moved aside by size.")
	}
	for _, l := range trustCountLines(r.Path, build, on) {
		if l.mark == markWarn {
			e.note("", l.mark, l.what)
		}
	}
	return 0
}

// trustEnding says how a logged answer ended.
func trustEnding(ended string) string {
	switch ended {
	case trust.Gone:
		return "Pressed, and the question went."
	case trust.StillUp:
		return "Pressed, but the question was still on the screen."
	case trust.Pending:
		return "Not known: cadrei was stopped before it could say."
	}
	return capital(printable(ended)) + "."
}

// trustOpenLine is what cadrei says at the terminal each time it opens
// the orchestrator while trust is on, or "".
func trustOpenLine(crew string) string {
	if !trust.On(crew) {
		return ""
	}
	c, ok := trust.ReadCounts(crew)
	if !ok {
		return "cadrei trust is on, but its counts can't be read, so your orchestrator answers nothing for you. Run " + cmd("cadrei trust on") + " again to start them."
	}
	return "Your orchestrator answers routine questions for you (" + cmd("cadrei trust") + " is on). " + strconv.Itoa(c.Pressed) + " answered so far. Turn it off with " + cmd("cadrei trust off") + "."
}

// trustSnapshot is the snapshot's Trust line.
func trustSnapshot(crew string) string {
	_, on, why := trust.Status(crew)
	note := trustConfNote(crew)
	switch {
	case on && trust.InEffect(crew, trust.RoutineQuestions):
		c, _ := trust.ReadCounts(crew)
		return "on (set by the user with cadrei trust on): you may answer a request cadrei marks " + trustMark + ", by the skill's Trust section. " + strconv.Itoa(c.Pressed) + " answered so far" + note
	case on:
		return "on, but its counts can't be read, so nothing is covered: the user runs cadrei trust on again, in their own terminal" + note
	case why != "":
		return "off (" + why + "): every answer is the user's" + note
	}
	return "off: every answer is the user's" + note
}

// keyTrust is a cadrei.conf key that does nothing: trust isn't kept in a
// file a pull, a restore or a member's commit could change.
const keyTrust = "TRUST"

// trustConf reports whether crew's cadrei.conf, or its local one, has a
// TRUST line.
func trustConf(crew string) bool {
	for _, f := range []string{filepath.Join(crew, "cadrei.conf"), filepath.Join(cadreis.LocalDir(crew), "cadrei.conf")} {
		raw, err := fsx.ReadOwn(f, 1<<20)
		if err != nil {
			continue
		}
		if kv, _ := conf.Parse(string(raw)); kv != nil {
			if _, ok := kv[keyTrust]; ok {
				return true
			}
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export ")); strings.HasPrefix(strings.ToUpper(t), keyTrust+"=") {
				return true
			}
		}
	}
	return false
}

func trustConfNote(crew string) string {
	if trustConf(crew) {
		return ". A TRUST line in cadrei.conf does nothing: only cadrei trust on, typed by the user, turns it on"
	}
	return ""
}

// trustDoctor is doctor's lines on trust, for its Prompts block.
func trustDoctor(crew, build string) []doctorLine {
	var out []doctorLine
	entry, on, why := trust.Status(crew)
	c, readable := trust.ReadCounts(crew)
	switch {
	case on && readable:
		out = append(out, doctorLine{mark: markDone, what: fmt.Sprintf("cadrei trust is on since %s: %d of %s %s your orchestrator's. See them with %s",
			entry.Since.Local().Format("2006-01-02"), c.Pressed, count(c.Written, "answer"), wasWere(c.Pressed), cmd("cadrei trust log"))})
	case on:
		out = append(out, doctorLine{mark: markWarn, what: "cadrei trust is on, but its counts can't be read, so your orchestrator answers nothing for you.",
			fix: []string{"Run " + cmd("cadrei trust on") + " again, in your own terminal."}})
	case why != "":
		out = append(out, doctorLine{mark: markWarn, what: "cadrei trust reads as off: " + why + ".",
			fix: []string{"Run " + cmd("cadrei trust on") + " in your own terminal to turn it on, or " + cmd("cadrei trust off") + " to clear it."}})
	case readable && c.Written > 0:
		out = append(out, doctorLine{mark: markDone, note: true, what: fmt.Sprintf("cadrei trust is off. While it was on, %d of %s %s your orchestrator's. See them with %s",
			c.Pressed, count(c.Written, "answer"), wasWere(c.Pressed), cmd("cadrei trust log"))})
	}
	if readable {
		switch missing, _ := trust.Missing(crew, build); {
		case missing > 0:
			out = append(out, doctorLine{mark: markWarn, what: count(missing, "log line") + " " + isAre(missing) + " missing from the trust log.",
				fix: []string{"Cadrei wrote more lines than the log holds, and didn't drop them itself. Look at " + cmd("cadrei trust log --all") + "."}})
		case missing < 0:
			out = append(out, doctorLine{mark: markWarn, what: "The trust log holds " + count(-missing, "line") + " that cadrei didn't write.",
				fix: []string{"Look at " + cmd("cadrei trust log --all") + "."}})
		}
	}
	out = append(out, trustUnread(build)...)
	if trustConf(crew) {
		out = append(out, doctorLine{mark: markWarn, what: "A TRUST line in cadrei.conf does nothing.",
			fix: []string{"Trust is kept on this machine only. Turn it on with " + cmd("cadrei trust on") + " in your own terminal, and take the line out."}})
	}
	return out
}

// The team status block lists each answer given under trust until the
// user's own next prompt, so one given while they were away is still
// there when they come back. trustSeen is the file that holds when that
// prompt came.
func trustSeenPath(build string) string { return filepath.Join(build, "state", "trust-seen") }

// notUsersPrompt reports whether a prompt isn't one the user typed, as far
// as cadrei can tell from its text: a message from another session, or one
// of the runtime's own notices. When in doubt it says so, and the answers
// stay listed one turn longer.
func notUsersPrompt(prompt string) bool {
	for _, mark := range []string{"<cross-session-message", "<agent-message", "<task-notification", "<system-reminder"} {
		if strings.Contains(prompt, mark) {
			return true
		}
	}
	return strings.TrimSpace(prompt) == ""
}

// trustSeen notes that the user's own prompt came at now.
func trustSeen(build string, now time.Time) {
	fsx.WriteFileNoSync(trustSeenPath(build), []byte(now.UTC().Format(time.RFC3339Nano)+"\n"), 0o600)
}

// trustListed is how many answers the team status block lists at most.
const trustListed = 10

// trustBlock is the team status block's part on trust: the answers given
// under it since the user's own last prompt, or "".
func trustBlock(crew, build string) string {
	if !trust.On(crew) {
		return ""
	}
	var since time.Time
	if raw, err := fsx.ReadOwn(trustSeenPath(build), 256); err == nil {
		since, _ = time.Parse(time.RFC3339Nano, strings.TrimSpace(string(raw)))
	}
	// Both files: a log that moved aside since the user's last own prompt
	// still holds answers they haven't been told.
	lines, _ := trust.ReadLog(build, true)
	var mine []trust.Line
	for _, l := range lines {
		if l.By == trust.ByTrust && l.T.After(since.Add(-time.Second)) {
			mine = append(mine, l)
		}
	}
	if len(mine) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Answered under trust since the user's last own message (from cadrei's log; tell the user each one, word for word, as \"I answered\", never as theirs):\n")
	// Never cut without a word: the user is told how many more there are,
	// and where all of them can be read.
	if earlier := len(mine) - trustListed; earlier > 0 {
		mine = mine[earlier:]
		b.WriteString("- " + count(earlier, "earlier answer") + " under trust " + isAre(earlier) + " not listed here. Tell the user how many, and that cadrei trust log --all shows every one.\n")
	}
	for _, l := range mine {
		label := ""
		if l.Pick >= 1 && l.Pick <= len(l.Options) {
			label = l.Options[l.Pick-1].Label
		}
		b.WriteString("- " + printable(l.Member) + " (" + printable(l.Code) + ") asked: " + printable(l.Question) + " You picked " + strconv.Itoa(l.Pick) + ". " + printable(label) + ". " + trustEnding(l.Ended) + "\n")
	}
	return b.String()
}
