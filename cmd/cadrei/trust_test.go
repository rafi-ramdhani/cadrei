//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rafi-ramdhani/cadrei/internal/cadreis"
	"github.com/rafi-ramdhani/cadrei/internal/runtime"
	"github.com/rafi-ramdhani/cadrei/internal/session"
	"github.com/rafi-ramdhani/cadrei/internal/trust"
)

// The tests for cadrei trust. The hook inputs here are written by hand,
// after Claude Code's own definition of AskUserQuestion: print mode has no
// such tool, so no real input could be recorded without a real window.
// The live gate (tests/live-prompts.sh, trustrecord) records one first.
// The screens are the recorded ones in testdata/answer, changed by hand
// where a test says so.

// routineAsk is a member's routine question, as its PreToolUse hook gets
// it: the question of question-live.txt, with the header Routine.
const routineAsk = `{"hook_event_name":"PreToolUse","tool_name":"AskUserQuestion","tool_use_id":"toolu_routine","permission_mode":"default","tool_input":{"questions":[{"question":"Upload resume.pdf to the signing site?","header":"Routine","options":[{"label":"Yes","description":"Upload resume.pdf to the signing site"},{"label":"No","description":"Do not upload resume.pdf"}],"multiSelect":false}]}}`

// routineScreen is question-live.txt with only its header changed to
// Routine.
func routineScreen(t *testing.T) string {
	t.Helper()
	s := screenFixture(t, "question-live.txt")
	if !strings.Contains(s, " ☐ Upload\n") {
		t.Fatal("question-live.txt has no header line")
	}
	return strings.Replace(s, " ☐ Upload\n", " ☐ Routine\n", 1)
}

const trustSession = "11111111-1111-4111-8111-111111111111"

// trustHome is a crew with trust on and one member, dev/engineer, plus the
// orchestrator's transcript, written by Claude Code 2.1.358. The command's
// cadrei counts as this program (planted says otherwise).
func trustHome(t *testing.T) (home, c, transcript string) {
	t.Helper()
	home = sandbox(t)
	withTmux(t, home)
	must(t, "init", "work")
	c = home + "/.cadrei/work"
	trustOn(t, c)
	transcript = writeTranscript(t, home, c, "2.1.358")
	t.Setenv("CLAUDE_CODE_SESSION_ID", trustSession)
	was := thisProgram
	thisProgram = func(string) bool { return true }
	t.Cleanup(func() { thisProgram = was })
	return home, c, transcript
}

// trustOn turns trust on for crew c, as the user's typed word does, on a
// HOME that counts as the account's own.
func trustOn(t *testing.T, c string) {
	t.Helper()
	was := trust.HomeOK
	trust.HomeOK = func() bool { return true }
	t.Cleanup(func() { trust.HomeOK = was })
	if _, err := trust.TurnOn(c, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
}

// writeTranscript is the orchestrator's transcript for crew c, where
// Claude Code keeps it, with lines written by version.
func writeTranscript(t *testing.T, home, c, version string) string {
	t.Helper()
	dir := filepath.Join(home, ".claude", "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(c, "-"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, trustSession+".jsonl")
	lines := `{"type":"session-owner"}` + "\n"
	if version != "" {
		lines += `{"type":"user","version":"` + version + `"}` + "\n"
	}
	lines += `{"type":"last-prompt"}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// guardTrust runs the orchestrator's guard on command, with transcript as
// its session's.
func guardTrust(t *testing.T, c, mode, command, transcript string) (int, string, string) {
	t.Helper()
	os.Unsetenv("CADREI_MEMBER")
	t.Setenv("CADREI_HOME", c)
	in, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "permission_mode": mode,
		"transcript_path": transcript, "tool_input": map[string]string{"command": command}})
	return callIn(string(in), "hook", "guard")
}

// asked feeds the engineer a fresh question (its turn starts over first,
// so it's the only one open) and returns its record.
func asked(t *testing.T, c, payload string) *session.Request {
	t.Helper()
	feed(t, c, "work-dev-engineer", `{"hook_event_name":"UserPromptSubmit"}`)
	feed(t, c, "work-dev-engineer", payload)
	st := session.ReadState(c + "/.claude/build/state/work-dev-engineer.json")
	if st == nil || st.Current() == nil {
		t.Fatalf("no request for %s: %+v", payload, st)
	}
	return st.Current()
}

func engineerState(t *testing.T, c string) *session.Request {
	t.Helper()
	st := session.ReadState(c + "/.claude/build/state/work-dev-engineer.json")
	if st == nil || len(st.Requests()) == 0 {
		return nil
	}
	return st.Requests()[0]
}

// showing has the guard read screen for the member's window.
func showing(t *testing.T, screen func(req *session.Request) string) {
	t.Helper()
	read := guardScreen
	guardScreen = func(w *waitingOn) (string, func()) { return screen(w.req), func() {} }
	t.Cleanup(func() { guardScreen = read })
}

func allowed(out string) bool { return strings.Contains(out, `"permissionDecision":"allow"`) }
func asks(out string) bool    { return strings.Contains(out, `"permissionDecision":"ask"`) }

func logLines(t *testing.T, c string) []trust.Line {
	t.Helper()
	lines, _ := trust.ReadLog(c+"/.claude/build", true)
	return lines
}

// B1 (the guard's half), A1: with trust on, the guard allows an answer to
// a routine question, with cadrei's text as the reason, and stamps the
// request. With trust off it asks, as on main.
func TestTheGuardAllowsARoutineAnswerUnderTrust(t *testing.T) {
	_, c, transcript := trustHome(t)
	must(t, "up", "dev/engineer")
	showing(t, func(*session.Request) string { return routineScreen(t) })
	req := asked(t, c, routineAsk)
	if why := uncovered(req); why != "" {
		t.Fatalf("the routine question isn't covered: %s (%+v)", why, req)
	}
	n, out, errOut := guardTrust(t, c, "default", "cadrei answer "+req.Code+" 2", transcript)
	if n != 0 || errOut != "" || !allowed(out) {
		t.Fatalf("guard: %d %q %q", n, out, errOut)
	}
	if want := `Cadrei: trust is on, so this answers the engineer in dev with \"2. No\", with no press of the user's. It asks: Upload resume.pdf to the signing site?`; !strings.Contains(out, want) {
		t.Errorf("the allow's reason: %s", out)
	}
	if got := engineerState(t, c); got == nil || got.Trusted == nil || got.Trusted.Choice != "2" || !got.Trusted.Fresh(time.Now()) {
		t.Errorf("no fresh stamp for choice 2: %+v", got)
	}
	// In each mode the guard asks in.
	for _, mode := range []string{"acceptEdits", "auto"} {
		if _, out, _ := guardTrust(t, c, mode, "cadrei answer "+req.Code+" 1", transcript); !allowed(out) {
			t.Errorf("%s: %s", mode, out)
		}
	}
	// The guard only stamps: nothing is logged until an answer runs.
	if l := logLines(t, c); len(l) != 0 {
		t.Errorf("the guard wrote to the log: %+v", l)
	}
	// Trust off: the ask, and the stamp comes off (B4).
	if _, err := trust.TurnOff(c); err != nil {
		t.Fatal(err)
	}
	if n, out, _ := guardTrust(t, c, "default", "cadrei answer "+req.Code+" 2", transcript); n != 0 || !asks(out) || allowed(out) {
		t.Errorf("trust off: %d %s", n, out)
	}
	if got := engineerState(t, c); got == nil || got.Trusted != nil {
		t.Errorf("an ask left the stamp on: %+v", got)
	}
}

// C2, C8, C11: what trust never covers, each by the one thing that's off.
// Trust is on, the guard asks as on main, and the log gains no line.
func TestWhatTrustNeverCovers(t *testing.T) {
	_, c, transcript := trustHome(t)
	must(t, "up", "dev/engineer")
	showing(t, func(req *session.Request) string {
		s := strings.Replace(routineScreen(t), " ☐ Routine\n", " ☐ "+req.Header+"\n", 1)
		return strings.Replace(s, "\nUpload resume.pdf to the signing site?\n", "\n"+req.Question+"\n", 1)
	})
	long := func(n int) string { return strings.Repeat("a", n) }
	// A token-shaped string, built here from harmless pieces so none is
	// ever written out in a file.
	token := "gh" + "p_" + strings.Repeat("a", 36)
	swap := func(old, new string) func(string) string {
		return func(in string) string {
			if !strings.Contains(in, old) {
				t.Fatalf("the routine input has no %q", old)
			}
			return strings.Replace(in, old, new, 1)
		}
	}
	const (
		unmarked = "it isn't marked routine"
		notWhole = "cadrei doesn't hold it whole"
		badMode  = "its member's permission mode isn't one trust covers"
	)
	for _, tc := range []struct {
		name   string
		change func(string) string
		why    string
	}{
		{"no header", swap(`"header":"Routine",`, ``), unmarked},
		{"another header", swap(`"header":"Routine"`, `"header":"Upload"`), unmarked},
		{"routine in another case", swap(`"header":"Routine"`, `"header":"routine"`), unmarked},
		{"a space after the word", swap(`"header":"Routine"`, `"header":"Routine "`), unmarked},
		{"the word only in its text", swap(`"question":"Upload resume.pdf to the signing site?","header":"Routine"`, `"question":"Routine: upload resume.pdf?","header":"Upload"`), unmarked},
		{"multi-select", swap(`"multiSelect":false`, `"multiSelect":true`), "it takes more than one pick, or holds more than one question"},
		{"two questions together", swap(`"multiSelect":false}]}`, `"multiSelect":false},{"question":"And then?","header":"Routine","options":[{"label":"A","description":"a"},{"label":"B","description":"b"}]}]}`), "it takes more than one pick, or holds more than one question"},
		{"a question over 300 characters", swap(`Upload resume.pdf to the signing site?`, long(301)), notWhole},
		{"a description over 300", swap(`Do not upload resume.pdf`, long(301)), notWhole},
		{"a label over 80", swap(`"label":"No"`, `"label":"`+long(81)+`"`), notWhole},
		{"an option with a preview", swap(`"label":"No",`, `"label":"No","preview":"x",`), notWhole},
		{"a field cadrei doesn't know in the question", swap(`"header":"Routine",`, `"header":"Routine","default":1,`), notWhole},
		{"a field cadrei doesn't know in an option", swap(`"label":"No",`, `"label":"No","icon":"x",`), notWhole},
		{"a field cadrei doesn't know at the top", swap(`"tool_input":{`, `"tool_input":{"metadata":{"source":"x"},`), notWhole},
		{"a key twice", swap(`"header":"Routine",`, `"header":"Upload","header":"Routine",`), notWhole},
		{"a tab in the question", swap(`Upload resume.pdf`, `Upload\tresume.pdf`), notWhole},
		{"a line break in a description", swap(`Do not upload`, `Do not\nupload`), notWhole},
		{"a control character in a label", swap(`"label":"No"`, `"label":"No\u001b[2J"`), notWhole},
		{"an invisible character in a label", swap(`"label":"Yes"`, `"label":"Yes\u200b"`), notWhole},
		{"a token-shaped string", swap(`Do not upload resume.pdf`, `Use `+token), "it holds what looks like a credential"},
		{"an option that reads like one the runtime adds", swap(`"label":"No"`, `"label":"Chat about this"`), "an option reads like one the runtime adds"},
		{"a member bypassing permissions", swap(`"permission_mode":"default"`, `"permission_mode":"bypassPermissions"`), badMode},
		{"a member in dontAsk mode", swap(`"permission_mode":"default"`, `"permission_mode":"dontAsk"`), badMode},
		{"a member in plan mode", swap(`"permission_mode":"default"`, `"permission_mode":"plan"`), badMode},
		{"a mode cadrei doesn't know", swap(`"permission_mode":"default"`, `"permission_mode":"yolo"`), badMode},
		{"no recorded mode", swap(`"permission_mode":"default",`, ``), badMode},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := asked(t, c, tc.change(routineAsk))
			if why := uncovered(req); why != tc.why {
				t.Errorf("uncovered: %q, want %q", why, tc.why)
			}
			choice := "1"
			if many(req) && len(req.Parts) > 1 {
				choice = "1 1"
			}
			n, out, errOut := guardTrust(t, c, "default", "cadrei answer "+req.Code+" "+choice, transcript)
			if allowed(out) {
				t.Errorf("the guard allowed it: %s", out)
			}
			if n == 0 && !asks(out) {
				t.Errorf("neither an ask nor a refusal: %d %q %q", n, out, errOut)
			}
			if got := engineerState(t, c); got != nil && got.Trusted != nil {
				t.Error("it was stamped")
			}
		})
	}
	if l := logLines(t, c); len(l) != 0 {
		t.Errorf("the log gained lines: %+v", l)
	}
	// The limits themselves are covered: 300 and 80 are the last that are.
	edge := asked(t, c, swap(`"label":"No"`, `"label":"`+long(80)+`"`)(swap(`Do not upload resume.pdf`, long(300))(routineAsk)))
	if why := uncovered(edge); why != "" {
		t.Errorf("a label of 80 and a description of 300: %s", why)
	}
	// Kinds that aren't a hook-recorded question at all.
	for name, req := range map[string]*session.Request{
		"a permission prompt":           {Kind: session.ForApproval, Tool: "Bash", Summary: "mkdir x", Source: session.FromHook},
		"a plan approval":               {Kind: session.ForApproval, Tool: "ExitPlanMode", Source: session.FromHook},
		"a prompt read off the screen":  {Kind: session.ForPrompt, Question: "Do it?", Options: []string{"Yes", "No"}, Source: session.FromScreen},
		"a start-up screen":             {Kind: session.ForStart, Tool: runtime.StartTrust},
		"a safeguard stop":              {Kind: session.ForSafeguard},
		"a guard stop":                  {Kind: session.ForGuard},
		"an auto-mode denial":           {Kind: session.ForDenied},
		"a question read off a screen":  {Kind: session.ForQuestion, Source: session.FromScreen, Header: routineHeader, Exact: true, Mode: "default", Question: "Q?", Options: []string{"A"}, Descriptions: []string{""}},
		"a window-only question":        {Kind: session.ForQuestion, Source: session.FromHook, Multi: true, Header: routineHeader, Exact: true, Mode: "default", Question: "Q?", Options: []string{"A"}, Descriptions: []string{""}},
		"a question with no descripton": {Kind: session.ForQuestion, Source: session.FromHook, Header: routineHeader, Exact: true, Mode: "default", Question: "Q?", Options: []string{"A", "B"}},
		"nothing":                       nil,
	} {
		if uncovered(req) == "" {
			t.Errorf("%s is covered", name)
		}
	}
}

// C11: the list of members' modes is one constant, and auto is in it, by
// the user's decision. With auto in the list a member in auto mode is
// covered, without it that member isn't, and every other mode outside the
// list never is, either way.
func TestTheMembersModeBothWays(t *testing.T) {
	_, c, transcript := trustHome(t)
	must(t, "up", "dev/engineer")
	showing(t, func(*session.Request) string { return routineScreen(t) })
	in := func(mode string) string {
		return strings.Replace(routineAsk, `"permission_mode":"default"`, `"permission_mode":"`+mode+`"`, 1)
	}
	guard := func(mode string) bool {
		req := asked(t, c, in(mode))
		_, out, _ := guardTrust(t, c, "default", "cadrei answer "+req.Code+" 1", transcript)
		return allowed(out)
	}
	// The shipped list, exactly.
	if len(trustModes) != 3 || !trustModes["default"] || !trustModes["acceptEdits"] || !trustModes["auto"] {
		t.Fatalf("the list: %v", trustModes)
	}
	for mode, want := range map[string]bool{"default": true, "acceptEdits": true, "auto": true, "bypassPermissions": false, "dontAsk": false, "plan": false, "yolo": false, "": false, "Auto": false, "auto ": false} {
		if got := guard(mode); got != want {
			t.Errorf("with auto in the list, %s: allowed %v", mode, got)
		}
	}
	delete(trustModes, "auto")
	t.Cleanup(func() { trustModes["auto"] = true })
	for mode, want := range map[string]bool{"default": true, "acceptEdits": true, "auto": false, "bypassPermissions": false, "dontAsk": false, "plan": false, "yolo": false} {
		if got := guard(mode); got != want {
			t.Errorf("without auto in the list, %s: allowed %v", mode, got)
		}
	}
}

// C7, C9, C10, P1: the checks around the request. Each one that fails
// means the ask, or the refusal main gives.
func TestTheGuardAsksOnEveryOtherDoubt(t *testing.T) {
	home, c, _ := trustHome(t)
	must(t, "up", "dev/engineer")
	showing(t, func(*session.Request) string { return routineScreen(t) })
	req := asked(t, c, routineAsk)
	answer := "cadrei answer " + req.Code + " 1"
	ask := func(name, mode, command, transcript string) {
		t.Helper()
		if n, out, errOut := guardTrust(t, c, mode, command, transcript); n != 0 || !asks(out) || allowed(out) {
			t.Errorf("%s: %d %q %q", name, n, out, errOut)
		}
	}
	// C10: the running session's version, from its own transcript.
	ask("an older Claude Code", "default", answer, writeTranscript(t, home, c, "2.1.357"))
	ask("a much older one", "default", answer, writeTranscript(t, home, c, "2.1.316"))
	ask("a version that isn't one", "default", answer, writeTranscript(t, home, c, "latest"))
	ask("a transcript that names none", "default", answer, writeTranscript(t, home, c, ""))
	ask("no transcript", "default", answer, "")
	outside := home + "/elsewhere.jsonl"
	os.WriteFile(outside, []byte(`{"version":"9.9.9"}`+"\n"), 0o600)
	ask("a transcript outside Claude Code's own folder", "default", answer, outside)
	for _, newer := range []string{"2.1.358", "2.1.400", "2.2.0", "3.0.0"} {
		if _, out, _ := guardTrust(t, c, "default", answer, writeTranscript(t, home, c, newer)); !allowed(out) {
			t.Errorf("%s isn't allowed: %s", newer, out)
		}
	}
	transcript := writeTranscript(t, home, c, "2.1.358")
	// C9: a cadrei planted earlier on the PATH isn't this program.
	real := thisProgram
	writeStub(t, home+"/bin/cadrei", "#!/bin/sh\nexit 0\n")
	thisProgram = func(p string) bool { return p != "cadrei" && real(p) }
	ask("a planted cadrei", "default", answer, transcript)
	thisProgram = func(string) bool { return true }
	// The choice must be one of its own options (the two the runtime adds
	// have numbers too, and main refuses those already).
	if n, out, _ := guardTrust(t, c, "default", "cadrei answer "+req.Code+" 3", transcript); n != 2 || allowed(out) {
		t.Errorf("the option the runtime adds: %d %s", n, out)
	}
	// C7: any form but the strict one, and a mode with no prompt, as on main.
	for _, command := range []string{answer + "; true", "env " + answer, "sh -c '" + answer + "'"} {
		if n, out, errOut := guardTrust(t, c, "default", command, transcript); n != 2 || out != "" || !strings.Contains(errOut, "on its own, with nothing around it") {
			t.Errorf("%s: %d %q %q", command, n, out, errOut)
		}
	}
	for _, mode := range []string{"plan", "bypassPermissions", "dontAsk", ""} {
		if n, out, errOut := guardTrust(t, c, mode, answer, transcript); n != 2 || out != "" || !strings.Contains(errOut, "can't ask the user in this permission mode") {
			t.Errorf("mode %q: %d %q %q", mode, n, out, errOut)
		}
	}
	// P1: counts that are missing or broken are a doubt.
	raw, _ := os.ReadFile(trust.CountPath())
	os.Remove(trust.CountPath())
	ask("no count file", "default", answer, transcript)
	os.WriteFile(trust.CountPath(), []byte("{"), 0o600)
	ask("a broken count file", "default", answer, transcript)
	if _, out, _ := call("trust"); !strings.Contains(flat(out), "The trust counts can't be read, so your orchestrator answers nothing for you until you run cadrei trust on again") {
		t.Errorf("cadrei trust with broken counts:\n%s", out)
	}
	os.WriteFile(trust.CountPath(), raw, 0o600)
	// And with everything back, it's allowed again.
	if _, out, _ := guardTrust(t, c, "default", answer, transcript); !allowed(out) {
		t.Errorf("back to covered: %s", out)
	}
}

// C4, C4b, C4c, C12, H3: the box check, on the recorded screens. The
// question box must be the last thing on the screen, with the recorded
// header and question, exactly the recorded options with their
// descriptions, then exactly the two the runtime adds.
func TestTheRoutineBoxCheck(t *testing.T) {
	req := &session.Request{Kind: session.ForQuestion, Header: routineHeader, Question: "Upload resume.pdf to the signing site?",
		Options: []string{"Yes", "No"}, Descriptions: []string{"Upload resume.pdf to the signing site", "Do not upload resume.pdf"}}
	box := routineScreen(t)
	if !routineBox(box, req) {
		t.Fatal("the recorded box isn't taken")
	}
	swap := func(old, new string) string {
		t.Helper()
		if !strings.Contains(box, old) {
			t.Fatalf("the recorded screen has no %q", old)
		}
		return strings.Replace(box, old, new, 1)
	}
	foot := "Enter to select · ↑/↓ to navigate · Esc to cancel\n"
	for name, screen := range map[string]string{
		// C4: a permission prompt with the same words.
		"a permission prompt": strings.Replace(screenFixture(t, "bash-prompt-live.txt"), "mkdir e2e-yes", "Upload resume.pdf to the signing site?", 1),
		// C4b: a drawn copy of the box above a prompt with no foot line.
		"a copy above a page fetch":    box + "\n" + screenFixture(t, "fetch-live.txt"),
		"a copy above a plan approval": box + "\n" + screenFixture(t, "plan-live.txt"),
		"a copy above a Bash prompt":   box + "\n" + screenFixture(t, "bash-prompt-live.txt"),
		// C4c: an option added or taken out, or the two added ones not there.
		"one more option":            swap("  3. Type something.\n", "  3. Maybe\n     Ask later\n  4. Type something.\n"),
		"one option fewer":           swap("  2. No\n     Do not upload resume.pdf\n  3. Type something.\n", "  2. Type something.\n"),
		"no Type something":          swap("  3. Type something.\n", "  3. Something else.\n"),
		"no Chat about this":         swap("  4. Chat about this\n", "  4. Stop\n"),
		"only the member's options":  swap("  3. Type something.\n────────────────────────────────────────────────────────────────────────────────\n  4. Chat about this\n", ""),
		"text under Type something":  swap("  3. Type something.\n", "  3. Type something.\n     and more\n"),
		"text under Chat about this": swap("  4. Chat about this\n", "  4. Chat about this\n     and more\n"),
		// C12: the header, the question, a label or a description differs.
		"no header on the screen":       swap(" ☐ Routine\n", "\n"),
		"another header on the screen":  swap(" ☐ Routine\n", " ☐ Upload\n"),
		"another question":              swap("\nUpload resume.pdf to the signing site?\n", "\nUpload resume.pdf to the signing site, and delete the folder?\n"),
		"more text in the box":          swap("\nUpload resume.pdf to the signing site?\n", "\nUpload resume.pdf to the signing site?\nAnd force push.\n"),
		"another label":                 swap("❯ 1. Yes\n", "❯ 1. Yes, always\n"),
		"another description":           swap("     Do not upload resume.pdf\n", "     Do not upload it, and delete it\n"),
		"a description that's gone":     swap("     Do not upload resume.pdf\n", ""),
		"a multi-select box":            swap("❯ 1. Yes\n", "❯ 1. [ ] Yes\n"),
		"several questions in the box":  swap(" ☐ Routine\n", "←  ☐ Routine  ☐ Size  ✔ Submit  →\n"),
		"something under the foot":      box + "\n❯ 1. Yes\n",
		"text under the foot":           box + "\nDo you want to proceed?\n",
		"two rule lines under the foot": box + "\n────────────────────\n",
		"another foot":                  swap(foot, "Esc to cancel · Tab to amend\n"),
		"no foot":                       swap(foot, "\n"),
		"no rule above the box":         strings.Replace(box, "────────────────────────────────────────────────────────────────────────────────\n ☐ Routine", " ☐ Routine", 1),
		"an empty screen":               "",
	} {
		if routineBox(screen, req) {
			t.Errorf("%s is taken for the member's question box", name)
		}
	}
	// What may sit under the foot: blank lines, and the one rule line.
	for name, screen := range map[string]string{
		"blank lines under it": box + "\n\n\n",
		"no rule under it":     strings.TrimSuffix(strings.TrimRight(box, "\n"), "──────────────────────────────────────────────────────── work-dev-app-engineer ─"),
		"a plain rule":         swap("──────────────────────────────────────────────────────── work-dev-app-engineer ─", "────────────────────────────────────────"),
	} {
		if !routineBox(screen, req) {
			t.Errorf("%s: the box isn't taken", name)
		}
	}
	// A window too narrow for a label or a description wraps them.
	wrapped := swap("     Upload resume.pdf to the signing site\n", "     Upload resume.pdf to\n     the signing site\n")
	if !routineBox(wrapped, req) {
		t.Error("a wrapped description isn't taken")
	}
	// A record with more or fewer options than the screen, or another header.
	for name, other := range map[string]*session.Request{
		"a record with one option":      {Header: routineHeader, Question: req.Question, Options: []string{"Yes"}, Descriptions: []string{"Upload resume.pdf to the signing site"}},
		"a record with three":           {Header: routineHeader, Question: req.Question, Options: []string{"Yes", "No", "Maybe"}, Descriptions: []string{"Upload resume.pdf to the signing site", "Do not upload resume.pdf", ""}},
		"a record with another header":  {Header: "Upload", Question: req.Question, Options: req.Options, Descriptions: req.Descriptions},
		"a record with no descriptions": {Header: routineHeader, Question: req.Question, Options: req.Options},
	} {
		if routineBox(box, other) {
			t.Errorf("%s matches the screen", name)
		}
	}
}

// routineMember starts the engineer showing the routine question, as a
// real Claude Code draws it, and records its question.
func routineMember(t *testing.T, home, c string) *session.Request {
	t.Helper()
	fixture := filepath.Join(home, "routine.txt")
	if err := os.WriteFile(fixture, []byte(routineScreen(t)), 0o644); err != nil {
		t.Fatal(err)
	}
	promptMember(t, home, "engineer", fixture)
	feed(t, c, "work-dev-engineer", routineAsk)
	req := engineerState(t, c)
	if req == nil {
		t.Fatal("no request")
	}
	return req
}

// B1, B8: the whole way. The guard allows, cadrei answer runs every check
// again, writes the log line before the key, presses exactly that key,
// and counts it. trust.json is never written.
func TestARoutineAnswerUnderTrust(t *testing.T) {
	home, c, transcript := trustHome(t)
	req := routineMember(t, home, c)
	setting, _ := os.ReadFile(trust.EntryPath())
	if _, out, errOut := guardTrust(t, c, "auto", "cadrei answer "+req.Code+" 2", transcript); !allowed(out) {
		t.Fatalf("the guard, reading the member's own window: %q %q", out, errOut)
	}
	ownTerminal(t)
	if n, out, errOut := call("answer", req.Code, "2"); n != 0 || out != "+ Answered the engineer in dev: 2. No\n" {
		t.Fatalf("exit %d: %q %q", n, out, errOut)
	}
	if k := key(t, home, "engineer"); k != "2" {
		t.Errorf("key %q", k)
	}
	lines := logLines(t, c)
	if len(lines) != 1 {
		t.Fatalf("log: %+v", lines)
	}
	l := lines[0]
	if l.By != trust.ByTrust || l.Ended != trust.Gone || l.Pick != 2 || l.Code != req.Code || l.Member != "work-dev-engineer" || l.Mode != "default" ||
		l.Question != "Upload resume.pdf to the signing site?" || len(l.Options) != 2 || l.Options[0] != (trust.Option{Label: "Yes", Description: "Upload resume.pdf to the signing site"}) ||
		l.Options[1] != (trust.Option{Label: "No", Description: "Do not upload resume.pdf"}) {
		t.Errorf("the log line: %+v", l)
	}
	if counts, ok := trust.ReadCounts(c); !ok || counts != (trust.Counts{Written: 1, Pressed: 1}) {
		t.Errorf("counts: %+v %v", counts, ok)
	}
	if after, _ := os.ReadFile(trust.EntryPath()); string(after) != string(setting) {
		t.Error("an answer wrote trust.json")
	}
	if st := session.ReadState(c + "/.claude/build/state/work-dev-engineer.json"); st == nil || st.Current() != nil {
		t.Errorf("state after the answer: %+v", st)
	}
	if log := readFile(t, c+"/.claude/build/state/prompts.log"); !strings.Contains(log, `"ended":"by_code","by":"trust"`) {
		t.Errorf("the prompt log doesn't say by trust:\n%s", log)
	}
	// What the user reads afterwards.
	if out := must(t, "trust", "log"); !strings.Contains(out, "answered by your orchestrator") || !strings.Contains(out, "> 2. No (Do not upload resume.pdf)") || !strings.Contains(out, "Pressed, and the question went.") {
		t.Errorf("cadrei trust log:\n%s", out)
	}
	if out := flat(must(t, "trust")); !strings.Contains(out, "1 of 1 answer to routine questions was your orchestrator's.") {
		t.Errorf("cadrei trust:\n%s", out)
	}
}

// B4, B8: with no stamp, the answer is the user's own (a press on the
// ask, or a line they typed). It's still logged before its key, as
// theirs, and doesn't count as answered under trust. A stamp that was
// removed reads the same way, and never as no line.
func TestAUsersAnswerIsLoggedAsTheirs(t *testing.T) {
	home, c, transcript := trustHome(t)
	req := routineMember(t, home, c)
	if _, out, _ := guardTrust(t, c, "default", "cadrei answer "+req.Code+" 1", transcript); !allowed(out) {
		t.Fatalf("guard: %s", out)
	}
	// The stamp goes, as a member's shell could make it.
	clearStamp(c+"/.claude/build", &waitingOn{name: "work-dev-engineer", req: engineerState(t, c)})
	ownTerminal(t)
	if n, out, errOut := call("answer", req.Code, "1"); n != 0 {
		t.Fatalf("exit %d: %q %q", n, out, errOut)
	}
	if k := key(t, home, "engineer"); k != "1" {
		t.Errorf("key %q", k)
	}
	lines := logLines(t, c)
	if len(lines) != 1 || lines[0].By != trust.ByUser || lines[0].Ended != trust.Gone || lines[0].Pick != 1 {
		t.Fatalf("log: %+v", lines)
	}
	if counts, _ := trust.ReadCounts(c); counts != (trust.Counts{Written: 1, Pressed: 0}) {
		t.Errorf("counts: %+v", counts)
	}
	if log := readFile(t, c+"/.claude/build/state/prompts.log"); !strings.Contains(log, `"ended":"by_code","by":"user"`) {
		t.Errorf("the prompt log doesn't say by user:\n%s", log)
	}
}

// refusedUnderTrust runs an answer the guard allowed and checks that it
// pressed nothing and said why.
func refusedUnderTrust(t *testing.T, home string, want string, args ...string) {
	t.Helper()
	ownTerminal(t)
	n, out, errOut := call(append([]string{"answer"}, args...)...)
	// A failure starts with a small letter, after cadrei's name.
	if n != 1 || out != "" || !strings.Contains(strings.ToLower(flat(errOut)), strings.ToLower(want)) {
		t.Errorf("exit %d: %q %q, want %q", n, out, errOut, want)
	}
	time.Sleep(300 * time.Millisecond)
	if raw, _ := os.ReadFile(home + "/key-engineer"); len(raw) > 0 {
		t.Errorf("a key was pressed: %q", raw)
	}
}

// B5, B6, P1, C5: an answer the guard allowed runs every check again, and
// presses nothing when one fails. Each is tried on the same waiting
// question, which is still there after.
func TestAnAllowedAnswerIsCheckedAgain(t *testing.T) {
	home, c, transcript := trustHome(t)
	req := routineMember(t, home, c)
	allow := func(choice string) {
		t.Helper()
		if _, out, errOut := guardTrust(t, c, "default", "cadrei answer "+req.Code+" "+choice, transcript); !allowed(out) {
			t.Fatalf("guard: %q %q", out, errOut)
		}
	}
	// B5: allowed for choice 1, run with choice 2.
	allow("1")
	refusedUnderTrust(t, home, "Trust doesn't cover that answer anymore (the guard allowed another choice), and nobody pressed for it, so I didn't press anything.", req.Code, "2")
	lines := logLines(t, c)
	if len(lines) != 1 || lines[0].By != trust.ByTrust || lines[0].Ended != "not pressed: another choice was allowed" || lines[0].Pick != 2 {
		t.Errorf("log after B5: %+v", lines)
	}
	// The stamp was for another choice, so it may be another call's: it
	// stays on for that call to be checked by (N1), and the guard takes
	// it off when it next speaks about this code, as it does just below.
	if got := engineerState(t, c); got == nil || got.Trusted == nil || got.Trusted.Choice != "1" {
		t.Errorf("the other choice's stamp is gone: %+v", got)
	}
	// C10 again, on the answer's own side: an older Claude Code.
	allow("2")
	writeTranscript(t, home, c, "2.1.357")
	refusedUnderTrust(t, home, "isn't one cadrei knows an allow is safe on", req.Code, "2")
	writeTranscript(t, home, c, "2.1.358")
	// P1: the counts went missing after the guard allowed.
	allow("2")
	raw, _ := os.ReadFile(trust.CountPath())
	os.Remove(trust.CountPath())
	refusedUnderTrust(t, home, "Trust doesn't cover that answer anymore (trust isn't on)", req.Code, "2")
	os.WriteFile(trust.CountPath(), raw, 0o600)
	// B3: the log can't be written, so no key is sent.
	allow("2")
	logPath := trust.LogPath(c + "/.claude/build")
	os.Rename(logPath, logPath+".kept")
	os.Mkdir(logPath, 0o755)
	refusedUnderTrust(t, home, "I couldn't write this answer to the trust log", req.Code, "2")
	os.Remove(logPath)
	os.Rename(logPath+".kept", logPath)
	// B6: trust turned off between the guard and the answer.
	allow("2")
	before := len(logLines(t, c))
	if _, err := trust.TurnOff(c); err != nil {
		t.Fatal(err)
	}
	refusedUnderTrust(t, home, "Trust doesn't cover that answer anymore (trust isn't on)", req.Code, "2")
	if trust.On(c) || len(logLines(t, c)) != before {
		t.Errorf("after B6: on %v, %d log lines (were %d)", trust.On(c), len(logLines(t, c)), before)
	}
	// "Not pressed" lines were written, and none counts as answered under trust.
	if counts, _ := trust.ReadCounts(c); counts.Pressed != 0 || counts.Written != len(logLines(t, c)) {
		t.Errorf("counts: %+v, %d lines", counts, len(logLines(t, c)))
	}
	// The question still waits, for the user.
	if got := engineerState(t, c); got == nil || got.Code != req.Code {
		t.Errorf("the question is gone: %+v", got)
	}
	// C5: a question that took its place has another code, and the old one answers nothing.
	feed(t, c, "work-dev-engineer", `{"hook_event_name":"UserPromptSubmit"}`)
	feed(t, c, "work-dev-engineer", strings.Replace(routineAsk, "toolu_routine", "toolu_next", 1))
	if next := engineerState(t, c); next == nil || next.Code == req.Code {
		t.Fatalf("the new question has the old code: %+v", next)
	}
	ownTerminal(t)
	if n, _, errOut := call("answer", req.Code, "2"); n != 1 || !strings.Contains(flat(errOut), "nothing's waiting under "+req.Code+" anymore.") {
		t.Errorf("the old code: %d %q", n, errOut)
	}
}

// C6, B7: between the lock and the key. The member's screen is read once
// more right before the key: when it changed, no key is pressed and the
// line says so. An off typed while an answer is under way stays off.
func TestTheScreenIsReadAgainBeforeTheKey(t *testing.T) {
	home, c, transcript := trustHome(t)
	req := routineMember(t, home, c)
	if _, out, _ := guardTrust(t, c, "default", "cadrei answer "+req.Code+" 2", transcript); !allowed(out) {
		t.Fatalf("guard: %s", out)
	}
	t.Cleanup(func() { trustStep = nil })
	// Once the line is written, the member's own prompt goes away (a key
	// in its window answers it, as the user there would).
	trustStep = func(point string) {
		if point != "logged" {
			return
		}
		if err := session.Default().SendKeys(session.SessionName("work", "dev"), "engineer", false, "x"); err != nil {
			t.Error(err)
		}
		for i := 0; i < 60 && strings.Contains(session.Default().Screen(session.SessionName("work", "dev"), "engineer"), "Esc to cancel"); i++ {
			time.Sleep(50 * time.Millisecond)
		}
	}
	ownTerminal(t)
	n, out, errOut := call("answer", req.Code, "2")
	if n != 1 || out != "" || !strings.Contains(flat(errOut), "the engineer's screen changed before I pressed, so I didn't press anything.") {
		t.Errorf("exit %d: %q %q", n, out, errOut)
	}
	if k := key(t, home, "engineer"); k != "x" {
		t.Errorf("the member got %q, want only the key that changed its screen", k)
	}
	lines := logLines(t, c)
	if len(lines) != 1 || lines[0].Ended != "not pressed: the screen changed" || lines[0].By != trust.ByTrust {
		t.Errorf("log: %+v", lines)
	}
	if counts, _ := trust.ReadCounts(c); counts != (trust.Counts{Written: 1, Pressed: 0}) {
		t.Errorf("counts: %+v", counts)
	}
}

// B7: cadrei trust off typed at each point of an answer under way. Trust
// is off afterwards and stays off once the answer has ended: no answer
// ever writes trust.json.
func TestOffDuringAnAnswerStaysOff(t *testing.T) {
	for _, point := range []string{"logged", "key"} {
		t.Run(point, func(t *testing.T) {
			home, c, transcript := trustHome(t)
			req := routineMember(t, home, c)
			if _, out, _ := guardTrust(t, c, "default", "cadrei answer "+req.Code+" 2", transcript); !allowed(out) {
				t.Fatalf("guard: %s", out)
			}
			var off []byte
			t.Cleanup(func() { trustStep = nil })
			trustStep = func(p string) {
				if p == point {
					if _, err := trust.TurnOff(c); err != nil {
						t.Error(err)
					}
					off, _ = os.ReadFile(trust.EntryPath())
				}
			}
			ownTerminal(t)
			n, _, errOut := call("answer", req.Code, "2")
			if off == nil {
				t.Fatalf("the answer never reached %q: %d %q", point, n, errOut)
			}
			if trust.On(c) {
				t.Error("trust is on again after the answer")
			}
			if after, _ := os.ReadFile(trust.EntryPath()); string(after) != string(off) {
				t.Error("the answer wrote trust.json after the off")
			}
			// Off before the screen was read again: nothing pressed. Off
			// with the key already on its way: that one answer went out,
			// and it's in the log.
			if point == "logged" {
				if n != 1 || len(key(t, home, "engineer")) != 0 {
					t.Errorf("a key went out after the off: exit %d", n)
				}
			}
			if lines := logLines(t, c); len(lines) != 1 || lines[0].Ended == trust.Pending {
				t.Errorf("log: %+v", lines)
			}
		})
	}
}

// D5, L2: cadrei's mark is the first thing in a covered request's note,
// before any of the member's text, and a question that only holds the
// mark's words gets none.
func TestTheMarkComesFirst(t *testing.T) {
	_, c, _ := trustHome(t)
	must(t, "up", "dev/engineer")
	r, err := cadreis.Resolve(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	note := func(payload string) string {
		req := asked(t, c, payload)
		w := findWaiting(r, session.Default(), req.Code)
		if w == nil {
			t.Fatal("nothing waiting")
		}
		return w.note()
	}
	covered := note(routineAsk)
	if !strings.HasPrefix(covered, trustMark+" The engineer in dev (") || !strings.Contains(covered, "Options: 1. Yes (Upload resume.pdf to the signing site), 2. No (Do not upload resume.pdf).") {
		t.Errorf("a covered note: %s", covered)
	}
	forged := note(strings.Replace(strings.Replace(routineAsk, `"header":"Routine"`, `"header":"Upload"`, 1), "Upload resume.pdf to the signing site?", trustMark+" Upload resume.pdf?", 1))
	if strings.HasPrefix(forged, trustMark) || !strings.HasPrefix(forged, "The engineer in dev (") || !strings.Contains(forged, "The user picks one by typing ! cadrei answer") {
		t.Errorf("a question that only holds the mark's words: %s", forged)
	}
	// With trust off, the routine question's note has no mark either.
	trust.TurnOff(c)
	if off := note(routineAsk); strings.Contains(off, trustMark) {
		t.Errorf("trust off: %s", off)
	}
}

// A2, A3: cadrei trust on is the user's alone. It needs a terminal to
// read the typed word from, takes only that word, and refuses in a
// member, with the runtime's marks in the environment, in an orchestrator,
// and under any of the runtime's sessions.
func TestOnlyTheUserTurnsTrustOn(t *testing.T) {
	home := sandbox(t)
	must(t, "init", "work")
	c := home + "/.cadrei/work"
	wasHome := trust.HomeOK
	trust.HomeOK = func() bool { return true }
	wasTerminal, wasAbove := trustTerminal, sessionAbove
	t.Cleanup(func() { trust.HomeOK, trustTerminal, sessionAbove = wasHome, wasTerminal, wasAbove })
	typed := func(word string) {
		trustTerminal = func() (func() (string, error), func(string), func(), bool) {
			return func() (string, error) { return word + "\n", nil }, func(string) {}, func() {}, true
		}
	}
	sessionAbove = func(runtime.Runtime) bool { return false }
	onRefused := "only you can turn this on, in your own terminal, outside Claude Code."

	// No terminal.
	trustTerminal = func() (func() (string, error), func(string), func(), bool) { return nil, nil, nil, false }
	refused(t, "cadrei trust on needs a terminal to read your answer from.", "trust", "on")
	// Any word but on.
	for _, word := range []string{"", "yes", "y", "On", "on please"} {
		typed(word)
		if n, out, _ := call("trust", "on"); n != 1 || !strings.Contains(out, "Nothing was changed. Trust is still off.") || trust.On(c) {
			t.Errorf("typed %q: %d, on %v\n%s", word, n, trust.On(c), out)
		}
	}
	typed("on")
	// Under any of the runtime's sessions, by the process list.
	sessionAbove = func(runtime.Runtime) bool { return true }
	refused(t, onRefused, "trust", "on")
	sessionAbove = func(runtime.Runtime) bool { return false }
	// With the runtime's marks in the environment.
	for _, v := range []string{"CLAUDECODE", "CLAUDE_CODE_CHILD_SESSION", "CADREI_ORCHESTRATOR"} {
		t.Setenv(v, "1")
		refused(t, onRefused, "trust", "on")
		os.Unsetenv(v)
	}
	// In a member.
	t.Setenv("CADREI_MEMBER", "work-dev-engineer")
	for _, args := range [][]string{{"trust", "on"}, {"trust"}, {"trust", "off"}, {"trust", "log"}} {
		if n, _, errOut := call(args...); n != 1 || !strings.Contains(errOut, "team members can't") {
			t.Errorf("%v in a member: %d %q", args, n, errOut)
		}
	}
	os.Unsetenv("CADREI_MEMBER")
	if trust.On(c) {
		t.Fatal("a refused run turned it on")
	}
	// The user's own: it says what it covers, and what it never does.
	n, out, errOut := call("trust", "on")
	if n != 0 || !trust.InEffect(c, trust.RoutineQuestions) {
		t.Fatalf("on: %d %q %q", n, out, errOut)
	}
	for _, want := range []string{"What it covers", "What it never covers", "A permission prompt, a plan approval, a start-up screen, a guard stop",
		"It's never your own yes.", "+ Trust is on for work."} {
		if !strings.Contains(flat(out), want) {
			t.Errorf("cadrei trust on lacks %q:\n%s", want, out)
		}
	}
	if out := flat(must(t, "trust")); !strings.Contains(out, "+ Trust is on for work, since "+time.Now().Format("2006-01-02")) {
		t.Errorf("cadrei trust: %s", out)
	}
	// Off, by the user anywhere, and by the orchestrator when asked.
	t.Setenv("CADREI_ORCHESTRATOR", "1")
	if out := must(t, "trust", "off"); !strings.Contains(out, "+ Trust is off for work.") || trust.On(c) {
		t.Errorf("off: %s", out)
	}
	os.Unsetenv("CADREI_ORCHESTRATOR")
	if out := must(t, "trust", "off"); !strings.Contains(out, "Trust was already off for work.") {
		t.Errorf("off twice: %s", out)
	}
	if out := must(t, "trust"); !strings.Contains(out, "Trust is off for work: you answer every question yourself.") {
		t.Errorf("cadrei trust: %s", out)
	}
	refused(t, "use cadrei trust to see it", "trust", "bogus")
	refused(t, "use cadrei trust to see it", "trust", "on", "now")
}

// A3: the real process check. Under a Claude Code session of any kind,
// the crew's own orchestrator included, there's a session above.
func TestASessionAboveByTheProcessList(t *testing.T) {
	home := sandbox(t)
	must(t, "init", "work")
	rt, err := runtime.Get(runtimeName())
	if err != nil {
		t.Fatal(err)
	}
	ownTerminal(t)
	if sessionAbove(rt) {
		t.Error("a session above the user's own terminal")
	}
	fake := filepath.Join(home, "fake")
	os.MkdirAll(fake, 0o755)
	writeStub(t, fake+"/claude", "#!/bin/sh\nsleep 60 >/dev/null 2>&1 &\necho $!\nwait\n")
	own := home + "/.cadrei/work/.claude/build/orchestrator-settings.json"
	for _, args := range [][]string{{"--settings", own}, {}, {"--settings", home + "/elsewhere.json"}} {
		runAs(t, exec.Command(fake+"/claude", args...))
		if !sessionAbove(rt) {
			t.Errorf("no session above under claude %v", args)
		}
	}
	// From a script file a session runs: the script's shell sits between,
	// and the session is still above it.
	writeStub(t, fake+"/run.sh", "#!/bin/sh\nsleep 60 >/dev/null 2>&1 &\necho $!\nwait\n")
	writeStub(t, fake+"/claude", "#!/bin/sh\n\""+fake+"/run.sh\"\n")
	runAs(t, exec.Command(fake+"/claude", "--settings", own))
	if !sessionAbove(rt) {
		t.Error("no session above a script file a session runs")
	}
}

// A4: the guard's rules for the command itself. A member's guard refuses
// cadrei trust in every form; the orchestrator's refuses turning it on in
// every form and lets looking and off go by as one simple command; both
// refuse a command that names one of trust's files.
func TestTheGuardsRulesForTrust(t *testing.T) {
	home := sandbox(t)
	withTmux(t, home)
	must(t, "init", "work")
	c := home + "/.cadrei/work"
	must(t, "up", "dev/engineer")
	writeStub(t, home+"/bin/cadrei", "#!/bin/sh\nexit 0\n")
	forms := func(sub string) []string {
		full := "cadrei trust " + sub
		return []string{strings.TrimSpace(full), home + "/bin/cadrei trust " + sub, "env " + full, "env X=1 " + full, "sh -c '" + full + "'", "bash -c \"" + full + "\"",
			"true && " + full, full + "; true", "echo '" + full + "' | sh", "x=trust; cadrei $x " + sub, "eval '" + full + "'", "command " + full, "nohup " + full + " &"}
	}
	// In a member: every form of every one of them.
	for _, sub := range []string{"on", "off", "", "log", "log --all"} {
		for _, command := range forms(sub) {
			if n, out, errOut := guardAs(t, c, "work-dev-engineer", "default", command); n != 2 || out != "" || errOut == "" {
				t.Errorf("a member ran %q: %d %q %q", command, n, out, errOut)
			}
		}
	}
	if _, _, errOut := guardAs(t, c, "work-dev-engineer", "default", "cadrei trust on"); !strings.Contains(errOut, "Team members can't run cadrei trust. Only the user turns it on or off.") {
		t.Errorf("the member's reason: %q", errOut)
	}
	// In the orchestrator: on, in every form.
	for _, command := range forms("on") {
		if n, out, errOut := guardAs(t, c, "", "default", command); n != 2 || out != "" || errOut == "" {
			t.Errorf("the orchestrator ran %q: %d %q %q", command, n, out, errOut)
		}
	}
	if _, _, errOut := guardAs(t, c, "", "default", "cadrei trust on"); strings.TrimSpace(errOut) != "Only you can turn this on, in your own terminal: cadrei trust on." {
		t.Errorf("the orchestrator's reason: %q", errOut)
	}
	// Looking and off, as one simple command.
	for _, command := range []string{"cadrei trust", "cadrei trust off", "cadrei trust log", "cadrei trust log --all", " cadrei  trust  off ", home + "/bin/cadrei trust"} {
		if n, out, errOut := guardAs(t, c, "", "default", command); n != 0 || out != "" || errOut != "" {
			t.Errorf("the orchestrator couldn't run %q: %d %q %q", command, n, out, errOut)
		}
	}
	// Any other form of those is refused too: the guard only knows the plain one.
	for _, command := range []string{"cadrei trust off; cadrei trust on", "cadrei trust log --all; true", "cadrei trust off && echo done", "cadrei trust bogus", "cadrei trust on --yes"} {
		if n, _, _ := guardAs(t, c, "", "default", command); n != 2 {
			t.Errorf("the orchestrator ran %q", command)
		}
	}
	// A command that names one of the files, in both.
	for _, file := range []string{"trust.json", "trust-count.json", "trust.log"} {
		for _, command := range []string{"cat ~/.cadrei/config/" + file, "rm -f " + file, "echo '{}' > " + file, "python3 -c \"open('" + file + "','w')\"", "cp x " + file + ".1"} {
			for _, member := range []string{"", "work-dev-engineer"} {
				if n, out, errOut := guardAs(t, c, member, "default", command); n != 2 || out != "" || !strings.Contains(errOut, "can't run a command that names trust.json, trust-count.json or trust.log") {
					t.Errorf("%q (member %q): %d %q %q", command, member, n, out, errOut)
				}
			}
		}
	}
	// Commands that have nothing to do with it still run.
	for _, command := range []string{"go test ./internal/trust/", "git log --oneline", "cadrei ls"} {
		if n, _, errOut := guardAs(t, c, "", "default", command); n != 0 {
			t.Errorf("%q was stopped: %q", command, errOut)
		}
	}
}

// A5, A9, D1: a TRUST line in cadrei.conf does nothing and doctor says so;
// the settings hold the new denies; the reminders say trust is on.
func TestTheRemindersAndTheSettings(t *testing.T) {
	home := sandbox(t)
	must(t, "init", "work")
	c := home + "/.cadrei/work"
	build := c + "/.claude/build"
	wasHome := trust.HomeOK
	trust.HomeOK = func() bool { return true }
	t.Cleanup(func() { trust.HomeOK = wasHome })

	// A5.
	conf := readFile(t, c+"/cadrei.conf")
	os.WriteFile(c+"/cadrei.conf", []byte(conf+"\nTRUST=on\n"), 0o644)
	if trust.On(c) || !trustConf(c) {
		t.Errorf("TRUST=on: on %v, seen %v", trust.On(c), trustConf(c))
	}
	if out := must(t, "trust"); !strings.Contains(out, "Trust is off for work") {
		t.Errorf("cadrei trust with TRUST=on:\n%s", out)
	}
	lines := func(ls []doctorLine) string {
		var b strings.Builder
		for _, l := range ls {
			b.WriteString(render(l.what+" "+strings.Join(l.fix, " "), false) + "\n")
		}
		return b.String()
	}
	if d := lines(trustDoctor(c, build)); !strings.Contains(d, "A TRUST line in cadrei.conf does nothing.") {
		t.Errorf("doctor on TRUST=on:\n%s", d)
	}
	if s := trustSnapshot(c); !strings.HasPrefix(s, "off: every answer is the user's") || !strings.Contains(s, "A TRUST line in cadrei.conf does nothing") {
		t.Errorf("snapshot on TRUST=on: %s", s)
	}
	os.WriteFile(c+"/cadrei.conf", []byte(conf), 0o644)

	// D1: off says nothing at the open, and the bar's option is 0.
	if l := trustOpenLine(c); l != "" || trustFlag(c) != "0" {
		t.Errorf("off: %q %q", l, trustFlag(c))
	}
	if _, err := trust.TurnOn(c, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	if l := render(trustOpenLine(c), false); l != "Your orchestrator answers routine questions for you (cadrei trust is on). 0 answered so far. Turn it off with cadrei trust off." {
		t.Errorf("the line at the open: %q", l)
	}
	if trustFlag(c) != "1" {
		t.Error("the status bar's option isn't set")
	}
	if s := trustSnapshot(c); !strings.HasPrefix(s, "on (set by the user with cadrei trust on): you may answer a request cadrei marks "+trustMark) {
		t.Errorf("snapshot: %s", s)
	}
	if d := lines(trustDoctor(c, build)); !strings.Contains(d, "cadrei trust is on since "+time.Now().Format("2006-01-02")+": 0 of 0 answers were your orchestrator's. See them with cadrei trust log") {
		t.Errorf("doctor:\n%s", d)
	}
	rt, err := runtime.Get(runtimeName())
	if err != nil {
		t.Fatal(err)
	}
	r, err := cadreis.Resolve(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if snap := snapshotOf(rt, r, opening{}, time.Now()); !strings.Contains(snap, "- Trust: on (set by the user with cadrei trust on)") {
		t.Errorf("the snapshot has no Trust line:\n%s", snap)
	}
	// Counts that can't be read: said at the open and in doctor.
	os.Remove(trust.CountPath())
	if l := render(trustOpenLine(c), false); !strings.Contains(l, "its counts can't be read, so your orchestrator answers nothing for you") {
		t.Errorf("the line at the open with no counts: %q", l)
	}
	if d := lines(trustDoctor(c, build)); !strings.Contains(d, "its counts can't be read") {
		t.Errorf("doctor with no counts:\n%s", d)
	}

	// A9: the orchestrator's settings deny Edit and Write on the config
	// folder and the crew's build folder.
	os.MkdirAll(build, 0o755)
	path, err := rt.Hooks().SnapshotSettings(build, home+"/bin/cadrei", "")
	if err != nil {
		t.Fatal(err)
	}
	settings := readFile(t, path)
	for _, want := range []string{`"Edit(/` + home + `/.cadrei/config/**)"`, `"Write(/` + home + `/.cadrei/config/**)"`, `"Edit(/` + build + `/**)"`, `"Write(/` + build + `/**)"`} {
		if !strings.Contains(settings, want) {
			t.Errorf("the orchestrator's settings lack %s:\n%s", want, settings)
		}
	}
}

// D2, M6: the team status block lists each answer given under trust
// until the user's own next prompt, so one given while they were away is
// still there after a member's reply came in as a prompt.
func TestAnswersStayListedUntilTheUsersOwnPrompt(t *testing.T) {
	home := sandbox(t)
	must(t, "init", "work")
	c := home + "/.cadrei/work"
	build := c + "/.claude/build"
	trustOn(t, c)
	if b := trustBlock(c, build); b != "" {
		t.Errorf("nothing answered yet: %q", b)
	}
	write := func(id, by, question string) {
		l := trust.Line{ID: id, T: time.Now().UTC().Truncate(time.Second), Member: "work-dev-engineer", Mode: "default", Code: "k2m", By: by, Question: question,
			Options: []trust.Option{{Label: "Yes"}, {Label: "No"}}, Pick: 2, Ended: trust.Gone}
		if err := trust.Append(c, build, l); err != nil {
			t.Fatal(err)
		}
	}
	write("a1", trust.ByTrust, "Run the tests again?")
	write("a2", trust.ByUser, "Push the branch?")
	want := "- work-dev-engineer (k2m) asked: Run the tests again? You picked 2. No. Pressed, and the question went."
	b := trustBlock(c, build)
	if !strings.Contains(b, want) || strings.Contains(b, "Push the branch?") || !strings.HasPrefix(b, "Answered under trust since the user's last own message") {
		t.Errorf("the block: %q", b)
	}
	// A member's reply, and the runtime's own notices, aren't the user's prompt.
	for _, prompt := range []string{"Another Claude session sent a message:\n<cross-session-message from=\"x\">done</cross-session-message>", "<task-notification>x</task-notification>",
		"<system-reminder>x</system-reminder>", "<agent-message from=\"a\">x</agent-message>", "", "  "} {
		if !notUsersPrompt(prompt) {
			t.Errorf("%q is taken for the user's own prompt", prompt)
		}
	}
	for _, prompt := range []string{"what did you answer?", "ok", "use <b> tags"} {
		if notUsersPrompt(prompt) {
			t.Errorf("%q isn't taken for the user's own prompt", prompt)
		}
	}
	if b := trustBlock(c, build); !strings.Contains(b, want) {
		t.Errorf("after a member's reply: %q", b)
	}
	// The user's own prompt ends the list, for the blocks after it.
	trustSeen(build, time.Now().Add(2*time.Second))
	if b := trustBlock(c, build); b != "" {
		t.Errorf("after the user's own prompt: %q", b)
	}
	// With trust off, nothing is listed.
	os.Remove(trustSeenPath(build))
	trust.TurnOff(c)
	if b := trustBlock(c, build); b != "" {
		t.Errorf("trust off: %q", b)
	}
}

// A8, L4, P5: archive and uninstall delete the setting on purpose, so a
// restore never brings it back.
func TestArchiveAndRestoreLeaveTrustOff(t *testing.T) {
	home := sandbox(t)
	withTmux(t, home)
	must(t, "init", "work")
	c := home + "/.cadrei/work"
	trustOn(t, c)
	must(t, "uninstall", "--archive", "--yes")
	archives := cadreis.Archives()
	if len(archives) != 1 {
		t.Fatalf("%d archives", len(archives))
	}
	for _, name := range []string{trust.EntryFile, trust.CountFile} {
		if _, err := os.Lstat(filepath.Join(archives[0].Dir, "config", name)); err == nil {
			t.Errorf("the archive holds %s", name)
		}
	}
	// One put into an archive by hand doesn't come back either.
	os.MkdirAll(filepath.Join(archives[0].Dir, "config"), 0o755)
	machine, _ := trust.Machine()
	forged := `{"version":1,"crews":{"` + c + `":{"on":true,"since":"2026-12-26T00:00:00Z","cadrei_version":"x","covers":["routine-questions"],"path":"` + c + `","machine":"` + machine + `"}}}`
	os.WriteFile(filepath.Join(archives[0].Dir, "config", trust.EntryFile), []byte(forged), 0o600)
	os.WriteFile(filepath.Join(archives[0].Dir, "config", trust.CountFile), []byte(`{"version":1,"crews":{"`+c+`":{"written":0,"dropped":0,"pressed":0}}}`), 0o600)
	stubAttach(t, home)
	// The restore opens the orchestrator after: one that ends at once.
	writeStub(t, home+"/bin/claude", "#!/bin/sh\n"+stubAnswers+"exit 0\n")
	_, out, errOut := callIn("\n\n", "restore")
	if _, err := os.Stat(c); err != nil {
		t.Fatalf("the crew didn't come back:\n%s%s", out, errOut)
	}
	if trust.On(c) || trust.InEffect(c, trust.RoutineQuestions) {
		t.Error("trust is on after a restore")
	}
}
