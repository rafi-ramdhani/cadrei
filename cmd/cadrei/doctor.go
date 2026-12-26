//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/rafi-ramdhani/cadrei/internal/cadreis"
	"github.com/rafi-ramdhani/cadrei/internal/conf"
	"github.com/rafi-ramdhani/cadrei/internal/runtime"
	"github.com/rafi-ramdhani/cadrei/internal/session"
)

// keyNeeds is the cadrei.conf key that lists what a crew needs on a
// machine, for cadrei doctor to check: plugin:<name>, python:<module>,
// command:<name> and tailscale, split at commas. The value follows the
// file's one rule for every key: without quotes it holds no space and no
// # (conf.Parse leaves such a line out), so a list with spaces goes in
// quotes. A NEEDS line left out is never a silent "nothing needed": the
// doctor says it couldn't read it.
const keyNeeds = "NEEDS"

// shownWord is how much of a word from the crew the doctor prints.
const shownWord = 100

// shown is a word from the crew, safe to print and cut at shownWord.
func shown(word string) string {
	if r := []rune(word); len(r) > shownWord {
		word = string(r[:shownWord]) + "..."
	}
	return printable(word)
}

// Doctor's exit codes, which a script can rely on.
const (
	doctorFine    = 0 // every check ran and found nothing to fix
	doctorFound   = 1 // something to fix, or a check that couldn't run
	doctorStopped = 2 // the doctor itself couldn't run: it checked nothing
)

// doctorLimit is how long one of the doctor's programs may take.
var doctorLimit = 10 * time.Second

// A doctorLine is one line of the doctor's report: fine, or something to
// fix with how to fix it. A note is said and never counts.
type doctorLine struct {
	mark mark
	what string
	fix  []string
	note bool
}

// runDoctor is cadrei doctor: what's missing on this machine for cadrei
// and for the crew, each with the command that fixes it. It only looks:
// it writes no file, fixes nothing and asks nothing. See doctorFine and
// the others for what it returns.
func runDoctor(e *env) int {
	if len(e.args) > 0 {
		e.failWith("Use " + cmd("cadrei doctor") + ", with nothing after it.")
		return doctorStopped
	}
	if e.member("run cadrei doctor") {
		return doctorStopped
	}
	rt, err := runtime.Get(runtimeName())
	if err != nil {
		e.fail("%s", err)
		return doctorStopped
	}
	e.looking, e.checking = true, true

	found := 0
	section := func(title string, lines []doctorLine) {
		if len(lines) == 0 {
			return
		}
		styled := streamStyled(e.stdout)
		e.say("%s", title)
		for _, l := range lines {
			if !l.note && l.mark != markDone {
				found++
			}
			write(e.stdout, l.what, "  "+l.mark.text(styled)+" ", "    ")
			for _, f := range l.fix {
				if f != "" {
					write(e.stdout, f, "    ", "    ")
				}
			}
		}
	}

	var health []doctorLine
	for _, f := range e.findings(rt, true) {
		l := doctorLine{mark: markWarn, what: f.What, fix: strings.Split(f.Fix, "\n")}
		if f.Fatal || f.failed {
			l.mark = markFail
		}
		health = append(health, l)
	}
	if len(health) == 0 {
		health = []doctorLine{{mark: markDone, what: "Nothing to fix"}}
	}
	section("Cadrei and "+rt.Title(), health)

	if r, err := cadreis.Resolve(wdOrHome(), nil); err == nil {
		section("What "+printable(r.Name)+" needs ("+keyNeeds+" in cadrei.conf)", crewNeeds(rt, r.Path))
		section("Chrome", chromeNeed(rt, r.Path))
		section("Prompts", append(promptLines(rt.BuildDir(r.Path)), trustDoctor(r.Path, rt.BuildDir(r.Path))...))
	} else {
		section("Your crew", []doctorLine{{mark: markWarn, note: true, what: "No crew to check from this folder, so only this machine was checked."}})
	}

	e.say("")
	if found == 0 {
		e.note("", markDone, "Everything looks good. (cadrei "+version+")")
		return doctorFine
	}
	e.note("", markWarn, count(found, "thing")+" to look at. Nothing was changed.")
	return doctorFound
}

// crewNeeds checks each word of the crew's NEEDS, in its order. A crew
// with none gets no lines. A NEEDS line the reader left out (a space or a
// # outside quotes) gets a line of its own, so needs nobody checked never
// pass for none.
func crewNeeds(rt runtime.Runtime, crew string) []doctorLine {
	raw, _ := os.ReadFile(filepath.Join(crew, "cadrei.conf"))
	values, _ := conf.Parse(string(raw))
	var out []doctorLine
	for i, l := range strings.Split(string(raw), "\n") {
		// Also a line plainly meant as NEEDS that isn't one: needs=,
		// NEEDS =, export NEEDS=.
		if l = strings.TrimSpace(l); !meantAsNeeds.MatchString(l) {
			continue
		}
		one, _ := conf.Parse(l)
		if _, read := one[keyNeeds]; !read {
			out = append(out, doctorLine{mark: markWarn, what: fmt.Sprintf("Couldn't read %s in cadrei.conf (line %d), so what it names wasn't checked.", keyNeeds, i+1),
				fix: []string{"Write it as " + cmd(keyNeeds+"=command:jq,tailscale") + ": the key in capitals, no space around the =, and the list with commas and no spaces (or in quotes). A # note goes on a line of its own."}})
		}
	}
	for _, word := range session.Needs(values[keyNeeds]) {
		out = append(out, needLine(rt, word))
	}
	return out
}

// meantAsNeeds is a cadrei.conf line that sets NEEDS, or was plainly
// meant to.
var meantAsNeeds = regexp.MustCompile(`(?i)^(export\s+)?needs\s*=`)

// The names the doctor checks: nothing that could pass for an option, a
// path or code.
var (
	needName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+@-]{0,99}$`)
	moduleName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,99}$`)
)

// needLine checks one need.
func needLine(rt runtime.Runtime, word string) doctorLine {
	kind, name, _ := strings.Cut(word, ":")
	unknown := doctorLine{mark: markWarn, what: "Cadrei doesn't know how to check " + shown(word) + ".",
		fix: []string{"In " + keyNeeds + ", use plugin:<name>, python:<module>, command:<name> or tailscale."}}
	shown := shown(name)
	switch kind {
	case "plugin":
		ops := rt.Needs()
		if !needName.MatchString(name) || ops == nil {
			return unknown
		}
		installed, fix, err := ops.Plugin(name)
		switch {
		case err != nil:
			return doctorLine{mark: markWarn, what: "Couldn't check for the " + rt.Title() + " plugin " + shown + ": " + strings.TrimSuffix(err.Error(), ".") + ".",
				fix: []string{"If it's missing, install it with " + cmd(fix)}}
		case !installed:
			return doctorLine{mark: markWarn, what: "The " + rt.Title() + " plugin " + shown + " isn't installed.", fix: []string{"Install it with " + cmd(fix)}}
		}
		return doctorLine{mark: markDone, what: "The " + rt.Title() + " plugin " + shown + " is installed"}
	case "python":
		// A top-level module only: looking one up runs none of its code.
		if !moduleName.MatchString(name) {
			return unknown
		}
		install := "Install it, for example with " + cmd("python3 -m pip install "+name) + " (the package's name can differ from the module's)."
		if _, err := exec.LookPath("python3"); err != nil {
			return doctorLine{mark: markWarn, what: "Couldn't check for the Python module " + shown + ": python3 isn't on your PATH.", fix: []string{"Install Python 3 first. " + install}}
		}
		// -B: python writes no bytecode cache, so the doctor's look leaves
		// no file behind (Apple's python3 keeps its cache in ~/Library).
		switch err := runQuiet("python3", "-B", "-c", "import importlib.util, sys; sys.exit(0 if importlib.util.find_spec(sys.argv[1]) else 1)", name); {
		case err == nil:
			return doctorLine{mark: markDone, what: "The Python module " + shown + " is installed"}
		case exitCode(err) == 1:
			return doctorLine{mark: markWarn, what: "The Python module " + shown + " isn't installed.", fix: []string{install}}
		default:
			return doctorLine{mark: markWarn, what: "Couldn't check for the Python module " + shown + ": python3 " + whyNot(err) + ".", fix: []string{"If it's missing: " + install}}
		}
	case "command":
		if !needName.MatchString(name) {
			return unknown
		}
		if _, err := exec.LookPath(name); err != nil {
			return doctorLine{mark: markWarn, what: shown + " isn't on your PATH.", fix: []string{installHint(name) + ". The package's name can differ from the command's."}}
		}
		return doctorLine{mark: markDone, what: shown + " is on your PATH"}
	case "tailscale":
		if name != "" || strings.Contains(word, ":") {
			return unknown
		}
		if _, err := exec.LookPath("tailscale"); err != nil {
			return doctorLine{mark: markWarn, what: "Tailscale isn't installed (no tailscale command on your PATH).", fix: []string{"Install it from https://tailscale.com/download"}}
		}
		// What it prints names your machines, so none of it is shown.
		// It's read only for the two things Tailscale says when it's down.
		said, err := outputQuiet("tailscale", "status")
		down := strings.Contains(said, "tailscale is stopped") || strings.Contains(said, "logged out")
		switch {
		case err == nil:
			return doctorLine{mark: markDone, what: "Tailscale is connected"}
		case exitCode(err) > 0 && down:
			return doctorLine{mark: markWarn, what: "Tailscale is installed but not connected.", fix: []string{"Connect it with " + cmd("tailscale up")}}
		case errors.Is(err, context.DeadlineExceeded):
			return doctorLine{mark: markWarn, what: "Couldn't check Tailscale: " + cmd("tailscale status") + " " + whyNot(err) + ".", fix: []string{"Run it yourself to see why."}}
		default:
			return doctorLine{mark: markWarn, what: "Couldn't check Tailscale: " + cmd("tailscale status") + " failed without saying it's stopped or logged out.", fix: []string{"Run it yourself to see why. If it's only down, connect it with " + cmd("tailscale up")}}
		}
	}
	return unknown
}

// chromeNeed checks the runtime's browser extension when a member's file
// says needs: chrome, and names those members. No such member, no lines.
func chromeNeed(rt runtime.Runtime, crew string) []doctorLine {
	files, _ := filepath.Glob(filepath.Join(crew, "members", "*", "*.md"))
	var who []string
	var out []doctorLine
	for _, f := range files {
		member := printable(filepath.Base(filepath.Dir(f)) + "/" + strings.TrimSuffix(filepath.Base(f), ".md"))
		value, has := session.NeedsLine(f)
		words := session.Needs(value)
		// A needs key cadrei read nothing from (a list on the lines under
		// it), or a word it doesn't know, is said: never a silent skip.
		if has && len(words) == 0 {
			out = append(out, doctorLine{mark: markWarn, what: "Couldn't read the needs line in " + member + "'s file.",
				fix: []string{"Write it on one line, such as " + cmd("needs: chrome") + "."}})
		}
		for _, w := range words {
			if !strings.EqualFold(w, session.NeedChrome) {
				out = append(out, doctorLine{mark: markWarn, what: member + "'s file names a need cadrei doesn't know: " + shown(w) + ".",
					fix: []string{"A member's file can name " + cmd("needs: chrome") + " only."}})
			}
		}
		if session.NeedsChrome(words) {
			who = append(who, member)
		}
	}
	ops := rt.Needs()
	if len(who) == 0 || ops == nil {
		return out
	}
	needs := andList(who) + " needs it"
	if len(who) > 1 {
		needs = andList(who) + " need it"
	}
	what := rt.Title() + "'s Chrome extension"
	installed, fix, err := ops.Browser()
	switch {
	case err != nil:
		return append(out, doctorLine{mark: markWarn, what: "Couldn't check for " + what + " (" + needs + "): " + strings.TrimSuffix(err.Error(), ".") + ".", fix: []string{"If it's missing: " + fix}})
	case !installed:
		// Not a firm no: only Chrome's and Edge's own profile folders
		// are looked at.
		return append(out, doctorLine{mark: markWarn, what: what + " wasn't found in the usual places (Chrome's and Edge's own profile folders), and " + needs + ".",
			fix: []string{"If it's installed somewhere else (another Chrome channel, Chromium, a profile folder of your own), that's fine. If not: " + fix}})
	}
	run := "You run /chrome in its window."
	if len(who) > 1 {
		run = "You run /chrome in each one's own window."
	}
	return append(out, doctorLine{mark: markDone, what: what + " is installed (" + needs + "). " + run})
}

// promptLines sums up the crew's prompt log: how each prompt a member
// raised ended. One answered in the member's window didn't go through the
// orchestrator, which is the miss the log is kept for. It's history, so
// it's pointed out and never counts as something to fix.
func promptLines(build string) []doctorLine {
	path := session.PromptLogPath(build)
	if _, err := os.Lstat(path); err != nil {
		if _, err := os.Lstat(path + ".1"); err != nil {
			return []doctorLine{{mark: markDone, what: "No member has raised a prompt yet"}}
		}
	}
	c := session.CountPrompts(build)
	sum := fmt.Sprintf("%s so far: %d answered by code, %d in a member's window, %d cancelled", count(c.Opened, "prompt"), c.ByCode, c.InWindow, c.Cancelled)
	if open := c.Opened - c.ByCode - c.InWindow - c.Cancelled; open > 0 {
		sum += fmt.Sprintf(", %d still open", open)
	}
	if c.InWindow == 0 {
		return []doctorLine{{mark: markDone, what: sum}}
	}
	return []doctorLine{{mark: markWarn, note: true, what: sum + ".",
		fix: []string{"Answered in a member's window means it didn't go through your orchestrator. See which with " + cmd("grep in_window "+display(path))}}}
}

// runQuiet runs a program of the doctor's, in the root folder, with
// nothing to read and nothing shown, for doctorLimit at most.
func runQuiet(name string, args ...string) error {
	_, err := outputQuiet(name, args...)
	return err
}

// outputQuiet is runQuiet, with what the program said (in lower case, the
// first 4 KB), for the doctor to look for a word in: never to print.
func outputQuiet(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), doctorLimit)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...)
	c.Dir = "/"
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = time.Second
	out, err := c.CombinedOutput()
	if ctx.Err() != nil {
		return "", context.DeadlineExceeded
	}
	if len(out) > 4<<10 {
		out = out[:4<<10]
	}
	return strings.ToLower(string(out)), err
}

// exitCode is the code a program ended with, or -1.
func exitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}

// whyNot says why a program of the doctor's gave no answer.
func whyNot(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("didn't answer in %d seconds", int(doctorLimit.Seconds()))
	}
	return "didn't run"
}
