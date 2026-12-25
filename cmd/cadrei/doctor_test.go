//go:build !windows

package main

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/rafi-ramdhani/cadrei/internal/runtime"
	"github.com/rafi-ramdhani/cadrei/internal/session"
)

// doctorCrew is a crew "work" on a machine with nothing to fix, and the
// folder its stub programs go in, first on PATH.
func doctorCrew(t *testing.T) (home, c string) {
	t.Helper()
	home = sandbox(t)
	withTmux(t, home)
	stubClaude(t, home)
	must(t, "init", "work")
	t.Setenv("PATH", home+"/bin"+string(os.PathListSeparator)+os.Getenv("PATH"))
	return home, home + "/.cadrei/work"
}

// needs sets the crew's NEEDS.
func needs(t *testing.T, c, list string) {
	t.Helper()
	f, err := os.OpenFile(c+"/cadrei.conf", os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fmt.Fprintf(f, "NEEDS=%s\n", list)
}

// tree is every file under dir with what it holds, to show nothing changed.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		state := info.Mode().String()
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			to, _ := os.Readlink(p)
			state += " -> " + to
		case info.Mode().IsRegular():
			raw, _ := os.ReadFile(p)
			state += fmt.Sprintf(" %x %s", sha256.Sum256(raw), info.ModTime())
		}
		out[p] = state
		return nil
	})
	return out
}

// 0.2.3 item 4: on a machine with nothing missing, the doctor says so,
// prints no block for needs the crew doesn't have, and exits 0.
func TestDoctorFindsNothingOnACleanMachine(t *testing.T) {
	_, c := doctorCrew(t)
	code, out, errOut := call("doctor")
	if code != doctorFine || errOut != "" {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	for _, want := range []string{"Cadrei and Claude Code", "+ Nothing to fix", "Prompts", "+ No member has raised a prompt yet", "+ Everything looks good. (cadrei " + version + ")"} {
		if !strings.Contains(flat(out), want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	for _, not := range []string{"needs (NEEDS", "Chrome"} {
		if strings.Contains(out, not) {
			t.Errorf("%q in:\n%s", not, out)
		}
	}
	// NEEDS is a key cadrei knows.
	needs(t, c, "tailscale")
	if _, _, errOut := call("--check"); strings.Contains(errOut, "NEEDS") {
		t.Errorf("--check takes NEEDS for a key it doesn't know:\n%s", errOut)
	}
}

// The doctor changes nothing: not a file in the home folder, the crew
// included, whatever it finds.
func TestDoctorChangesNothing(t *testing.T) {
	home, c := doctorCrew(t)
	needs(t, c, "plugin:gone,python:nosuchmodule,command:nosuchtool,tailscale,what:ever")
	// What the full health check would put back or record: the doctor
	// only says so.
	os.Remove(c + "/.git/hooks/pre-push")
	os.MkdirAll(c+"/.claude", 0o755)
	os.WriteFile(c+"/.claude/member-settings.json", []byte("{}\n"), 0o644)
	os.Remove(home + "/orch-ran")
	before := tree(t, home)
	code, out, _ := call("doctor")
	if code != doctorFound {
		t.Errorf("exit %d\n%s", code, out)
	}
	if !strings.Contains(flat(out), "work has no check for passwords and keys before a backup.") || !strings.Contains(flat(out), "Nothing was changed.") {
		t.Errorf("the missing push check isn't named:\n%s", out)
	}
	after := tree(t, home)
	for p, was := range before {
		if after[p] != was {
			t.Errorf("%s changed: %q, now %q", p, was, after[p])
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("%s is new", p)
		}
	}
}

// Each need is checked by its kind, a missing one comes with its fix, and
// one that can't be checked says so without stopping the rest.
func TestDoctorChecksWhatTheCrewNeeds(t *testing.T) {
	home, c := doctorCrew(t)
	needs(t, c, "plugin:impeccable,plugin:gone,python:openpyxl,python:nosuchmodule,python:os.path,command:sh,command:nosuchtool,tailscale,chrome,command:-rf")
	os.MkdirAll(home+"/.claude/plugins", 0o755)
	os.WriteFile(home+"/.claude/plugins/installed_plugins.json", []byte(`{"version":2,"plugins":{"impeccable@impeccable":[{"scope":"user"}]}}`), 0o644)
	// python3 finds openpyxl only, and tailscale is installed but down.
	writeStub(t, home+"/bin/python3", "#!/bin/sh\nfor a; do last=$a; done\n[ \"$last\" = openpyxl ]\n")
	writeStub(t, home+"/bin/tailscale", "#!/bin/sh\necho 'machine-name 100.64.0.1'\necho 'Tailscale is stopped.'\nexit 1\n")
	code, out, _ := call("doctor")
	if code != doctorFound {
		t.Errorf("exit %d", code)
	}
	got := flat(out)
	for _, want := range []string{
		"What work needs (NEEDS in cadrei.conf)",
		"+ The Claude Code plugin impeccable is installed",
		"! The Claude Code plugin gone isn't installed. Install it with claude plugin install gone",
		"+ The Python module openpyxl is installed",
		"! The Python module nosuchmodule isn't installed. Install it, for example with python3 -m pip install nosuchmodule",
		"! Cadrei doesn't know how to check python:os.path.",
		"+ sh is on your PATH",
		"! nosuchtool isn't on your PATH. Install ",
		// How to install it depends on the machine (brew, apt).
		"nosuchtool",
		". The package's name can differ from the command's.",
		"! Tailscale is installed but not connected. Connect it with tailscale up",
		"! Cadrei doesn't know how to check chrome. In NEEDS, use plugin:<name>, python:<module>, command:<name> or tailscale.",
		"! Cadrei doesn't know how to check command:-rf.",
		"7 things to look at. Nothing was changed.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	// What a checked program prints is never shown.
	if strings.Contains(out, "machine-name") || strings.Contains(out, "100.64") {
		t.Errorf("tailscale's own output is shown:\n%s", out)
	}
	// Tailscale up, and a list of plugins cadrei can't read.
	writeStub(t, home+"/bin/tailscale", "#!/bin/sh\nexit 0\n")
	os.WriteFile(home+"/.claude/plugins/installed_plugins.json", []byte("not json"), 0o644)
	_, out, _ = call("doctor")
	for _, want := range []string{"+ Tailscale is connected", "! Couldn't check for the Claude Code plugin impeccable: Claude Code's list of plugins isn't one cadrei can read. If it's missing, install it with claude plugin install impeccable", "+ The Python module openpyxl is installed"} {
		if !strings.Contains(flat(out), want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	// A failure that doesn't say it's stopped or logged out isn't taken
	// for "not connected".
	writeStub(t, home+"/bin/tailscale", "#!/bin/sh\necho 'failed to connect to local tailscaled'\nexit 1\n")
	if _, out, _ = call("doctor"); !strings.Contains(flat(out), "! Couldn't check Tailscale: tailscale status failed without saying it's stopped or logged out.") || strings.Contains(out, "tailscaled") {
		t.Errorf("another tailscale failure:\n%s", out)
	}
	// A program that hangs is a check that couldn't run.
	writeStub(t, home+"/bin/tailscale", "#!/bin/sh\nsleep 30\n")
	old := doctorLimit
	doctorLimit = 300 * 1e6
	defer func() { doctorLimit = old }()
	if _, out, _ = call("doctor"); !strings.Contains(flat(out), "! Couldn't check Tailscale: tailscale status didn't answer in 0 seconds.") {
		t.Errorf("a hung tailscale:\n%s", out)
	}
}

// Review M1: a NEEDS line the config reader leaves out (a space or a #
// outside quotes) is never a silent "nothing needed": the doctor says it
// couldn't read it, with the rule, and exits 1. In quotes, spaces work.
func TestDoctorSaysWhenItCantReadNeeds(t *testing.T) {
	_, c := doctorCrew(t)
	conf := readFile(t, c+"/cadrei.conf")
	for _, line := range []string{"NEEDS=command:sh, tailscale", "NEEDS=command:sh python:json", "NEEDS=command:sh # for the scripts",
		// Re-check R2: plainly meant as NEEDS, and not read as it.
		"NEEDS =command:sh", "needs=command:nosuchtool", "export NEEDS=command:sh", "Needs = command:sh"} {
		os.WriteFile(c+"/cadrei.conf", []byte(conf+line+"\n"), 0o644)
		code, out, _ := call("doctor")
		n := strings.Count(conf, "\n") + 1
		want := fmt.Sprintf("! Couldn't read NEEDS in cadrei.conf (line %d), so what it names wasn't checked. Write it as NEEDS=command:jq,tailscale: the key in capitals, no space around the =, and the list with commas and no spaces (or in quotes). A # note goes on a line of its own.", n)
		if code != doctorFound || !strings.Contains(flat(out), want) || strings.Contains(out, "Everything looks good") {
			t.Errorf("%s: exit %d\n%s", line, code, out)
		}
	}
	os.WriteFile(c+"/cadrei.conf", []byte(conf+"NEEDS='command:sh, command:nosuchtool'\n"), 0o644)
	if code, out, _ := call("doctor"); code != doctorFound || !strings.Contains(flat(out), "+ sh is on your PATH") || !strings.Contains(flat(out), "! nosuchtool isn't on your PATH.") || strings.Contains(out, "Couldn't read") {
		t.Errorf("in quotes: exit %d\n%s", code, out)
	}
	// A long word is cut where it's printed.
	os.WriteFile(c+"/cadrei.conf", []byte(conf+"NEEDS="+strings.Repeat("x", 5000)+"\n"), 0o644)
	if _, out, _ := call("doctor"); !strings.Contains(flat(out), "Cadrei doesn't know how to check "+strings.Repeat("x", 100)+"....") || strings.Contains(out, strings.Repeat("x", 101)) {
		t.Errorf("a long word:\n%.400s", out)
	}
}

// Re-check R1: the hint for a missing command reads well in every form
// installHint has, whatever package manager this machine has: with
// Homebrew, and without it on macOS and on Linux.
func TestTheHintForAMissingCommandInEveryForm(t *testing.T) {
	home, _ := doctorCrew(t)
	rt, _ := runtime.Get(runtimeName())
	note := ". The package's name can differ from the command's."
	hint := func() string {
		t.Helper()
		l := needLine(rt, "command:nosuchtool")
		if l.mark != markWarn || len(l.fix) != 1 {
			t.Fatalf("%+v", l)
		}
		return strings.ReplaceAll(render(l.fix[0], false), string(keep), " ")
	}
	// A PATH with nothing but a stand-in brew, then one with nothing.
	brew := home + "/brew-bin"
	os.MkdirAll(brew, 0o755)
	writeStub(t, brew+"/brew", "#!/bin/sh\nexit 0\n")
	if _, err := os.Stat(brew + "/brew"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", brew)
	if got := hint(); got != "Install it with brew install nosuchtool"+note {
		t.Errorf("with Homebrew: %q", got)
	}
	t.Setenv("PATH", home+"/empty-bin")
	want := "Install it with your package manager (for example sudo apt install nosuchtool)" + note
	if goruntime.GOOS == "darwin" {
		want = "Install Homebrew from https://brew.sh, then run brew install nosuchtool" + note
	}
	if got := hint(); got != want {
		t.Errorf("without Homebrew: %q", got)
	}
	// Each of the three reads as two sentences, with no bracket or
	// period doubled where they meet.
	for _, form := range []string{"Install it with brew install x", "Install Homebrew from https://brew.sh, then run brew install x", "Install it with your package manager (for example sudo apt install x)"} {
		if joined := form + note; strings.Contains(joined, ") (") || strings.Contains(joined, "..") {
			t.Errorf("reads badly: %q", joined)
		}
	}
}

// Review L2: the one-line forms of a member's needs are all read, in any
// case of the key; a list on the lines under it, and a word cadrei
// doesn't know, are said by the doctor.
func TestTheFormsOfAMembersNeeds(t *testing.T) {
	home, c := doctorCrew(t)
	file := c + "/members/dev/engineer.md"
	body := readFile(t, file)
	for _, front := range []string{"needs: chrome", "needs: [chrome]", "Needs: chrome", `needs: ["chrome", other]`, "needs: 'chrome' # the browser", "NEEDS: Chrome, other"} {
		os.WriteFile(file, []byte("---\n"+front+"\n---\n"+body), 0o644)
		if !session.NeedsChrome(session.MemberNeeds(file)) {
			t.Errorf("%s isn't read as Chrome: %v", front, session.MemberNeeds(file))
		}
	}
	// Re-check R3: a note after the needs is not a need.
	os.MkdirAll(home+"/.config/google-chrome/Default/Extensions/fcoeoabgfenejglbffodgkkbkcdhcgfn", 0o755)
	for _, front := range []string{"needs: chrome # browser", "needs: [chrome] # browser", `needs: "chrome" # browser`, "needs: chrome\t# browser, for the forms"} {
		os.WriteFile(file, []byte("---\n"+front+"\n---\n"+body), 0o644)
		if code, out, _ := call("doctor"); code != doctorFine || strings.Contains(out, "doesn't know") || !strings.Contains(flat(out), "(dev/engineer needs it). You run /chrome in its window.") {
			t.Errorf("%s: exit %d\n%s", front, code, out)
		}
	}
	os.RemoveAll(home + "/.config")
	os.WriteFile(file, []byte("---\nNEEDS: Chrome, other\n---\n"+body), 0o644)
	code, out, _ := call("doctor")
	if code != doctorFound || !strings.Contains(flat(out), "! dev/engineer's file names a need cadrei doesn't know: other. A member's file can name needs: chrome only.") {
		t.Errorf("an unknown need: exit %d\n%s", code, out)
	}
	os.WriteFile(file, []byte("---\nneeds:\n  - chrome\n---\n"+body), 0o644)
	if session.NeedsChrome(session.MemberNeeds(file)) {
		t.Error("the dash list is read after all: say so in the docs")
	}
	code, out, _ = call("doctor")
	if code != doctorFound || !strings.Contains(flat(out), "Chrome ! Couldn't read the needs line in dev/engineer's file. Write it on one line, such as needs: chrome.") {
		t.Errorf("a dash list: exit %d\n%s", code, out)
	}
}

// 0.2.3 item 8: a member whose file says needs: chrome is told to run
// /chrome in its window when it starts, and the doctor checks that the
// extension is installed.
func TestAMemberThatNeedsChrome(t *testing.T) {
	home, c := doctorCrew(t)
	file := c + "/members/dev/engineer.md"
	os.WriteFile(file, []byte("---\nneeds: Chrome\n---\n"+readFile(t, file)), 0o644)
	if got := session.MemberNeeds(file); !session.NeedsChrome(got) {
		t.Fatalf("needs: %v", got)
	}
	// No browser folder: it can't tell, and says so.
	code, out, _ := call("doctor")
	if code != doctorFound || !strings.Contains(flat(out), "! Couldn't check for Claude Code's Chrome extension (dev/engineer needs it): no Chrome or Edge profile folder was found on this machine.") {
		t.Errorf("exit %d\n%s", code, out)
	}
	profile := home + "/.config/google-chrome/Default"
	os.MkdirAll(profile, 0o755)
	if _, out, _ = call("doctor"); !strings.Contains(flat(out), "! Claude Code's Chrome extension wasn't found in the usual places (Chrome's and Edge's own profile folders), and dev/engineer needs it. If it's installed somewhere else (another Chrome channel, Chromium, a profile folder of your own), that's fine. If not: Add the Claude in Chrome extension to Chrome: https://code.claude.com/docs/en/chrome") {
		t.Errorf("no extension:\n%s", out)
	}
	rt, _ := runtime.Get(runtimeName())
	os.MkdirAll(profile+"/Extensions", 0o755)
	if installed, _, err := rt.Needs().Browser(); installed || err != nil {
		t.Errorf("another extension's folder: %v %v", installed, err)
	}
	os.MkdirAll(profile+"/Extensions/fcoeoabgfenejglbffodgkkbkcdhcgfn/1.0.36_0", 0o755)
	code, out, _ = call("doctor")
	if code != doctorFine || !strings.Contains(flat(out), "+ Claude Code's Chrome extension is installed (dev/engineer needs it). You run /chrome in its window.") {
		t.Errorf("exit %d\n%s", code, out)
	}
	// Its start says so, fresh or picked up again; another member's doesn't.
	for range 2 {
		if out := must(t, "up", "dev/engineer"); !strings.Contains(flat(out), "It works in Chrome: you run /chrome in its window before it needs the browser. Your orchestrator can't do that for you.") {
			t.Errorf("up:\n%s", out)
		}
		must(t, "stop", "dev/engineer")
	}
	if out := must(t, "up", "dev/reviewer"); strings.Contains(out, "/chrome") {
		t.Errorf("the reviewer's start:\n%s", out)
	}
}

// The prompt log's sum, with the prompts answered in a member's window
// pointed out. It's history: it never makes the doctor's exit code 1.
func TestDoctorSumsUpThePromptLog(t *testing.T) {
	_, c := doctorCrew(t)
	rt, _ := runtime.Get(runtimeName())
	path := session.PromptLogPath(rt.BuildDir(c))
	os.MkdirAll(filepath.Dir(path), 0o700)
	line := func(code, event, ended string) string {
		return fmt.Sprintf(`{"t":"2026-12-24T10:00:00Z","member":"work-dev-engineer","code":%q,"kind":"permission","event":%q,"ended":%q}`+"\n", code, event, ended)
	}
	os.WriteFile(path, []byte(line("a1", "opened", "")+line("a1", "ended", "by_code")+line("b2", "opened", "")+line("b2", "ended", "cancelled")+line("c3", "opened", "")), 0o600)
	code, out, _ := call("doctor")
	if code != doctorFine || !strings.Contains(flat(out), "+ 3 prompts so far: 1 answered by code, 0 in a member's window, 1 cancelled, 1 still open") {
		t.Errorf("exit %d\n%s", code, out)
	}
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(line("c3", "ended", "in_window"))
	f.Close()
	code, out, _ = call("doctor")
	if code != doctorFine || !strings.Contains(flat(out), "! 3 prompts so far: 1 answered by code, 1 in a member's window, 1 cancelled. Answered in a member's window means it didn't go through your orchestrator. See which with grep in_window ~/.cadrei/work/.claude/build/state/prompts.log") {
		t.Errorf("exit %d\n%s", code, out)
	}
}

// Who may run it, and how: not a member, nothing after it, and pre-allowed
// for the orchestrator in exactly its plain form.
func TestWhoRunsTheDoctor(t *testing.T) {
	doctorCrew(t)
	if code, out, errOut := call("doctor", "--fix"); code != doctorStopped || out != "" || !strings.Contains(flat(errOut), "se cadrei doctor, with nothing after it.") {
		t.Errorf("with an argument: exit %d\n%s%s", code, out, errOut)
	}
	t.Setenv("CADREI_MEMBER", "work-dev-engineer")
	if code, out, errOut := call("doctor"); code != doctorStopped || out != "" || !strings.Contains(flat(errOut), "eam members can't run cadrei doctor.") {
		t.Errorf("in a member: exit %d\n%s%s", code, out, errOut)
	}
	n := 0
	for _, p := range preAllowed {
		if strings.HasPrefix(p, "cadrei doctor") {
			n++
			if p != "cadrei doctor" {
				t.Errorf("pre-allowed: %q", p)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d pre-allowed forms of the doctor", n)
	}
}
