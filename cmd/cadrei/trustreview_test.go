//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rafi-ramdhani/cadrei/internal/runtime"
	"github.com/rafi-ramdhani/cadrei/internal/session"
	"github.com/rafi-ramdhani/cadrei/internal/trust"
)

// Tests from the security review of the trust setting: what its probes
// found, and the acceptance checks it called weak.

// ageStamp makes the guard's stamp on the engineer's request older by d,
// as a slow hook or a machine that slept between the allow and the call
// would.
func ageStamp(t *testing.T, c string, d time.Duration) {
	t.Helper()
	_, _, err := session.ChangeState(c+"/.claude/build", "work-dev-engineer", time.Second, func(st *session.State) *session.State {
		next := *st
		next.Open = slices.Clone(st.Open)
		r := *st.Open[0]
		if r.Trusted == nil {
			t.Fatal("no stamp to age")
		}
		s := *r.Trusted
		s.At = s.At.Add(-d)
		r.Trusted = &s
		next.Open[0] = &r
		return &next
	})
	if err != nil {
		t.Fatal(err)
	}
}

func noKey(t *testing.T, home string) {
	t.Helper()
	time.Sleep(300 * time.Millisecond)
	if raw, _ := os.ReadFile(home + "/key-engineer"); len(raw) > 0 {
		t.Errorf("a key was pressed: %q", raw)
	}
}

// H1: a stamp on the request, of any age, means the guard allowed and
// nobody pressed. A stale one never turns into "the user pressed": the
// answer presses nothing, says to run the command again, writes it down
// as not pressed, and takes the stamp off. So the second try is the
// user's own, and goes out as theirs (B4's middle clause): a stamp left
// behind is never a dead end.
func TestAStaleStampPressesNothing(t *testing.T) {
	home, c, transcript := trustHome(t)
	req := routineMember(t, home, c)
	if _, out, _ := guardTrust(t, c, "default", "cadrei answer "+req.Code+" 2", transcript); !allowed(out) {
		t.Fatalf("guard: %s", out)
	}
	ageStamp(t, c, session.StampFor+time.Second)
	// A check the answer's own side fails too: an older Claude Code. With
	// the stamp taken for the user's press, it was never run.
	writeTranscript(t, home, c, "2.1.357")
	ownTerminal(t)
	n, out, errOut := call("answer", req.Code, "2")
	if n != 1 || out != "" || !strings.Contains(flat(errOut), "cadrei's go-ahead for it is too old") || !strings.Contains(flat(errOut), "Run the same command again") {
		t.Errorf("exit %d: %q %q", n, out, errOut)
	}
	noKey(t, home)
	lines := logLines(t, c)
	if len(lines) != 1 || lines[0].By != trust.ByTrust || lines[0].Ended != "not pressed: its go-ahead was too old" {
		t.Errorf("log: %+v", lines)
	}
	if counts, _ := trust.ReadCounts(c); counts != (trust.Counts{Written: 1, Pressed: 0}) {
		t.Errorf("counts: %+v", counts)
	}
	if got := engineerState(t, c); got == nil || got.Trusted != nil || got.Code != req.Code {
		t.Fatalf("the stamp is still on, or the question is gone: %+v", got)
	}
	// The second try holds no stamp: it's the user's own answer, whatever
	// the version, and it's logged as theirs.
	if n, out, errOut := call("answer", req.Code, "2"); n != 0 {
		t.Fatalf("the user's own answer after it: %d %q %q", n, out, errOut)
	}
	if k := key(t, home, "engineer"); k != "2" {
		t.Errorf("key %q", k)
	}
	lines = logLines(t, c)
	if len(lines) != 2 || lines[1].By != trust.ByUser || lines[1].Ended != trust.Gone {
		t.Errorf("log after the user's answer: %+v", lines)
	}
	if counts, _ := trust.ReadCounts(c); counts != (trust.Counts{Written: 2, Pressed: 0}) {
		t.Errorf("counts: %+v", counts)
	}
}

// H1, B6 with a stale stamp: the guard allowed, the user turned trust
// off, and the call ran late. Nothing is pressed, and since trust is off,
// nothing is logged. The stamp comes off, and the user's own next try is
// theirs, as with trust off.
func TestAStaleStampAfterOffPressesNothing(t *testing.T) {
	home, c, transcript := trustHome(t)
	req := routineMember(t, home, c)
	if _, out, _ := guardTrust(t, c, "default", "cadrei answer "+req.Code+" 2", transcript); !allowed(out) {
		t.Fatalf("guard: %s", out)
	}
	if _, err := trust.TurnOff(c); err != nil {
		t.Fatal(err)
	}
	ageStamp(t, c, session.StampFor+time.Second)
	ownTerminal(t)
	n, out, errOut := call("answer", req.Code, "2")
	if n != 1 || out != "" || !strings.Contains(flat(errOut), "nobody pressed for it, so I didn't press anything") {
		t.Errorf("exit %d: %q %q", n, out, errOut)
	}
	noKey(t, home)
	if l := logLines(t, c); len(l) != 0 || trust.On(c) {
		t.Errorf("trust on %v, log %+v", trust.On(c), l)
	}
	if got := engineerState(t, c); got == nil || got.Trusted != nil {
		t.Fatalf("the stamp is still on: %+v", got)
	}
	if n, _, errOut := call("answer", req.Code, "2"); n != 0 {
		t.Fatalf("the user's own answer after it: %d %q", n, errOut)
	}
	if k := key(t, home, "engineer"); k != "2" {
		t.Errorf("key %q", k)
	}
	if l := logLines(t, c); len(l) != 0 {
		t.Errorf("trust is off, and the log gained %+v", l)
	}
}

// N1: two allowed calls for one code, both guard runs before either
// answer. The first answer's failed check must not take off the second
// call's stamp: with it gone, the second went out with no second check,
// as the user's. The second call finds its stamp and runs every check
// itself: it goes out by trust when they pass, and presses nothing when
// one fails. Never unchecked, never as the user's.
func TestTwoAllowedCallsForOneCode(t *testing.T) {
	for name, refused := range map[string]bool{"the second passes its checks": false, "the second fails one": true} {
		t.Run(name, func(t *testing.T) {
			home, c, transcript := trustHome(t)
			req := routineMember(t, home, c)
			for _, choice := range []string{"1", "2"} {
				if _, out, _ := guardTrust(t, c, "default", "cadrei answer "+req.Code+" "+choice, transcript); !allowed(out) {
					t.Fatalf("guard %s: %s", choice, out)
				}
			}
			ownTerminal(t)
			if n, _, errOut := call("answer", req.Code, "1"); n != 1 || !strings.Contains(flat(errOut), "the guard allowed another choice") {
				t.Fatalf("the first: %d %q", n, errOut)
			}
			noKey(t, home)
			if got := engineerState(t, c); got == nil || got.Trusted == nil || got.Trusted.Choice != "2" {
				t.Fatalf("the second call's stamp is gone: %+v", got)
			}
			if refused {
				// A check only the answer's own side can fail now.
				writeTranscript(t, home, c, "2.1.357")
			}
			n, _, errOut := call("answer", req.Code, "2")
			lines := logLines(t, c)
			counts, _ := trust.ReadCounts(c)
			if lines[0].By != trust.ByTrust || lines[0].Ended != "not pressed: another choice was allowed" {
				t.Errorf("the first line: %+v", lines[0])
			}
			if refused {
				noKey(t, home)
				if n != 1 || len(lines) != 2 || lines[1].By != trust.ByTrust || !strings.HasPrefix(lines[1].Ended, "not pressed") || counts.Pressed != 0 {
					t.Errorf("exit %d %q, log %+v, counts %+v", n, errOut, lines, counts)
				}
				return
			}
			if k := key(t, home, "engineer"); n != 0 || k != "2" {
				t.Errorf("exit %d, key %q: %q", n, k, errOut)
			}
			if len(lines) != 2 || lines[1].By != trust.ByTrust || lines[1].Ended != trust.Gone || counts != (trust.Counts{Written: 2, Pressed: 1}) {
				t.Errorf("log %+v, counts %+v", lines, counts)
			}
		})
	}
}

// N1, the same command twice: the first answer fails a check of its own,
// and the second, with the same choice, is still checked.
func TestAFailedCheckLeavesAFreshStampOn(t *testing.T) {
	home, c, transcript := trustHome(t)
	req := routineMember(t, home, c)
	if _, out, _ := guardTrust(t, c, "default", "cadrei answer "+req.Code+" 2", transcript); !allowed(out) {
		t.Fatalf("guard: %s", out)
	}
	writeTranscript(t, home, c, "2.1.357")
	ownTerminal(t)
	for i := 0; i < 2; i++ {
		if n, _, errOut := call("answer", req.Code, "2"); n != 1 {
			t.Fatalf("try %d went out: %q", i+1, errOut)
		}
	}
	noKey(t, home)
	for _, l := range logLines(t, c) {
		if l.By != trust.ByTrust || !strings.HasPrefix(l.Ended, "not pressed") {
			t.Errorf("line: %+v", l)
		}
	}
	// No dead end: once the stamp is stale it comes off, and the next is
	// the user's own.
	ageStamp(t, c, session.StampFor+time.Second)
	if n, _, errOut := call("answer", req.Code, "2"); n != 1 || !strings.Contains(flat(errOut), "too old") {
		t.Fatalf("the stale try: %d %q", n, errOut)
	}
	if n, _, errOut := call("answer", req.Code, "2"); n != 0 {
		t.Fatalf("the user's own: %d %q", n, errOut)
	}
	if l := logLines(t, c); l[len(l)-1].By != trust.ByUser {
		t.Errorf("last line: %+v", l[len(l)-1])
	}
}

// L13: a stamp doesn't outlive what the guard says next about its code,
// a refusal included.
func TestAStampComesOffWhenTheGuardSpeaksAgain(t *testing.T) {
	_, c, transcript := trustHome(t)
	must(t, "up", "dev/engineer")
	showing(t, func(*session.Request) string { return routineScreen(t) })
	req := asked(t, c, routineAsk)
	stamp := func() {
		t.Helper()
		if _, out, _ := guardTrust(t, c, "default", "cadrei answer "+req.Code+" 1", transcript); !allowed(out) {
			t.Fatalf("guard: %s", out)
		}
		if got := engineerState(t, c); got == nil || got.Trusted == nil {
			t.Fatal("no stamp")
		}
	}
	// A choice that isn't one of its options: refused.
	stamp()
	if n, _, _ := guardTrust(t, c, "default", "cadrei answer "+req.Code+" 9", transcript); n != 2 {
		t.Fatalf("choice 9: exit %d", n)
	}
	if got := engineerState(t, c); got == nil || got.Trusted != nil {
		t.Errorf("a refusal left the stamp on: %+v", got)
	}
	// A screen that no longer shows it: refused.
	stamp()
	showing(t, func(*session.Request) string { return "" })
	if n, _, _ := guardTrust(t, c, "default", "cadrei answer "+req.Code+" 1", transcript); n != 2 {
		t.Fatalf("no prompt on the screen: exit %d", n)
	}
	if got := engineerState(t, c); got == nil || got.Trusted != nil {
		t.Errorf("a refusal for the screen left the stamp on: %+v", got)
	}
}

// M1: the guard allows only the orchestrator's own call. One a subagent
// of its made gets the ask, as with trust off, and so does any call whose
// input marks who made it in a shape cadrei doesn't know.
func TestASubagentsCallGetsTheAsk(t *testing.T) {
	_, c, transcript := trustHome(t)
	must(t, "up", "dev/engineer")
	showing(t, func(*session.Request) string { return routineScreen(t) })
	req := asked(t, c, routineAsk)
	t.Setenv("CADREI_HOME", c)
	guard := func(extra string) (int, string) {
		t.Helper()
		in := `{"hook_event_name":"PreToolUse","tool_name":"Bash","permission_mode":"default","transcript_path":` + string(mustJSON(t, transcript)) + extra +
			`,"tool_input":{"command":"cadrei answer ` + req.Code + ` 1"}}`
		n, out, _ := callIn(in, "hook", "guard")
		return n, out
	}
	for name, extra := range map[string]string{
		"a subagent's id":          `,"agent_id":"agent-123","agent_type":"general-purpose"`,
		"an id alone":              `,"agent_id":"a1"`,
		"a type alone":             `,"agent_type":"Explore"`,
		"an id that's a number":    `,"agent_id":7`,
		"an id that's an object":   `,"agent_id":{"id":"a"}`,
		"an id that's a list":      `,"agent_id":[]`,
		"an id that's false":       `,"agent_id":false`,
		"an id twice":              `,"agent_id":"","agent_id":""`,
		"an empty id and a type":   `,"agent_id":"","agent_type":"general-purpose"`,
		"a type that's not a text": `,"agent_type":1`,
	} {
		if n, out := guard(extra); n != 0 || !asks(out) || allowed(out) {
			t.Errorf("%s: %d %s", name, n, out)
		}
		if got := engineerState(t, c); got != nil && got.Trusted != nil {
			t.Errorf("%s: it was stamped", name)
		}
	}
	// The main conversation's own call: no such field, or an empty one.
	for name, extra := range map[string]string{"no field": ``, "an empty id": `,"agent_id":""`, "a null id": `,"agent_id":null,"agent_type":null`} {
		if _, out := guard(extra); !allowed(out) {
			t.Errorf("%s: %s", name, out)
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// M2: the team status block never cuts its list without a word. Past the
// ten it lists, its first line says how many earlier ones there are and
// names the command that shows them all, counted from both log files.
func TestTheBlockSaysHowManyItLeavesOut(t *testing.T) {
	home := sandbox(t)
	must(t, "init", "work")
	c := home + "/.cadrei/work"
	build := c + "/.claude/build"
	trustOn(t, c)
	write := func(i int) {
		l := trust.Line{ID: trust.NewID(), T: time.Now().UTC().Truncate(time.Second), Member: "work-dev-engineer", Mode: "default", Code: "k2m", By: trust.ByTrust,
			Question: "Question " + string(rune('A'+i)) + "?", Options: []trust.Option{{Label: "Yes"}, {Label: "No"}}, Pick: 1, Ended: trust.Gone}
		if err := trust.Append(c, build, l); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 10; i++ {
		write(i)
	}
	if b := trustBlock(c, build); strings.Contains(b, "not listed") || strings.Count(b, "\n- ") != 10 {
		t.Errorf("ten answers:\n%s", b)
	}
	// The log moves aside, as it does by size, and three more come in.
	if err := os.Rename(trust.LogPath(build), trust.LogPath(build)+".1"); err != nil {
		t.Fatal(err)
	}
	for i := 10; i < 13; i++ {
		write(i)
	}
	b := trustBlock(c, build)
	lines := strings.Split(strings.TrimSpace(b), "\n")
	if len(lines) != 12 || lines[1] != "- 3 earlier answers under trust are not listed here. Tell the user how many, and that cadrei trust log --all shows every one." {
		t.Fatalf("thirteen answers:\n%s", b)
	}
	// The ten newest, the older file's among them.
	for _, q := range []string{"Question D?", "Question J?", "Question M?"} {
		if !strings.Contains(b, q) {
			t.Errorf("the block lacks %s:\n%s", q, b)
		}
	}
	for _, q := range []string{"Question A?", "Question C?"} {
		if strings.Contains(b, q) {
			t.Errorf("the block lists %s:\n%s", q, b)
		}
	}
}

// L5: the user's own prompt ends the list only once its block went out. A
// block that ran out of time, or a prompt that isn't the user's, ends
// nothing.
func TestTheSeenMarkIsWrittenOnlyForABlockThatWentOut(t *testing.T) {
	home := sandbox(t)
	withTmux(t, home)
	must(t, "init", "work")
	c := home + "/.cadrei/work"
	seen := trustSeenPath(c + "/.claude/build")
	os.MkdirAll(filepath.Dir(seen), 0o755)
	t.Setenv("CADREI_ORCHESTRATOR", "1")
	t.Setenv("CADREI_HOME", c)
	t.Chdir(c)
	hook := func(prompt string) string {
		t.Helper()
		_, out, _ := callIn(string(mustJSON(t, map[string]string{"hook_event_name": "UserPromptSubmit", "prompt": prompt})), "hook", "team-status")
		return out
	}
	if out := hook("Another Claude session sent a message:\n<cross-session-message from=\"x\">done</cross-session-message>"); out == "" {
		t.Fatal("no block")
	}
	if _, err := os.Lstat(seen); err == nil {
		t.Error("a member's reply was taken for the user's own prompt")
	}
	// Out of time: nothing printed, nothing noted.
	wasStall, wasLimit := teamStatusStallForTests, teamStatusLimit
	teamStatusStallForTests, teamStatusLimit = 300*time.Millisecond, 50*time.Millisecond
	if out := hook("what did you answer?"); out != "" {
		t.Errorf("a block past its limit printed: %q", out)
	}
	time.Sleep(500 * time.Millisecond)
	teamStatusStallForTests, teamStatusLimit = wasStall, wasLimit
	if _, err := os.Lstat(seen); err == nil {
		t.Error("the mark was written for a block that never went out")
	}
	if out := hook("what did you answer?"); out == "" {
		t.Fatal("no block")
	}
	if _, err := os.Lstat(seen); err != nil {
		t.Error("the user's own prompt wasn't noted")
	}
}

// L1: the counts show a line removed or added, never one changed. A line
// written over is said as one that can't be read, by cadrei trust, its
// log and doctor.
func TestAChangedLogLineIsSaid(t *testing.T) {
	home := sandbox(t)
	must(t, "init", "work")
	c := home + "/.cadrei/work"
	build := c + "/.claude/build"
	trustOn(t, c)
	for _, q := range []string{"Push the branch?", "Run the tests?"} {
		l := trust.Line{ID: trust.NewID(), T: time.Now().UTC().Truncate(time.Second), Member: "work-dev-engineer", Mode: "default", Code: "k2m", By: trust.ByTrust,
			Question: q, Options: []trust.Option{{Label: "Yes"}, {Label: "No"}}, Pick: 1, Ended: trust.Gone}
		if err := trust.Append(c, build, l); err != nil {
			t.Fatal(err)
		}
	}
	unread := "1 line in the trust log can't be read: something changed it after cadrei wrote it."
	if out := flat(must(t, "trust")); strings.Contains(out, "can't be read") {
		t.Errorf("nothing was changed yet: %s", out)
	}
	raw, _ := os.ReadFile(trust.LogPath(build))
	parts := strings.SplitAfter(string(raw), "\n")
	parts[0] = "x\n"
	os.WriteFile(trust.LogPath(build), []byte(strings.Join(parts, "")), 0o600)
	if missing, ok := trust.Missing(c, build); !ok || missing != 0 {
		t.Fatalf("a changed line counts as missing: %d %v", missing, ok)
	}
	for _, args := range [][]string{{"trust"}, {"trust", "log"}, {"trust", "log", "--all"}} {
		if out := flat(must(t, args...)); !strings.Contains(out, unread) {
			t.Errorf("cadrei %v doesn't say it:\n%s", args, out)
		}
	}
	var doctor strings.Builder
	for _, l := range trustDoctor(c, build) {
		doctor.WriteString(render(l.what, false) + "\n")
	}
	if !strings.Contains(doctor.String(), unread) {
		t.Errorf("doctor doesn't say it:\n%s", doctor.String())
	}
}

// A8: a plain uninstall leaves trust off too, as --archive does.
func TestAPlainUninstallLeavesTrustOff(t *testing.T) {
	home := sandbox(t)
	withTmux(t, home)
	must(t, "init", "work")
	c := home + "/.cadrei/work"
	trustOn(t, c)
	if n, out, errOut := call("uninstall", "--yes"); n != 0 {
		t.Fatalf("uninstall: %d %q %q", n, out, errOut)
	}
	for _, name := range []string{trust.EntryFile, trust.CountFile} {
		if _, err := os.Lstat(filepath.Join(home, ".cadrei", "config", name)); err == nil {
			t.Errorf("a plain uninstall left %s", name)
		}
	}
	if trust.On(c) {
		t.Error("trust is on after a plain uninstall")
	}
}

// C6, the first half: the guard saw the right box, and by the time the
// answer looks, the member's window shows another (its header differs).
// The answer's own check catches it: nothing pressed, and it's written
// down.
func TestTheAnswersOwnBoxCheck(t *testing.T) {
	home, c, transcript := trustHome(t)
	// The member's window shows the recorded screen as it is: header Upload.
	promptMember(t, home, "engineer", "question-live.txt")
	feed(t, c, "work-dev-engineer", routineAsk)
	req := engineerState(t, c)
	if req == nil {
		t.Fatal("no request")
	}
	showing(t, func(*session.Request) string { return routineScreen(t) })
	if _, out, _ := guardTrust(t, c, "default", "cadrei answer "+req.Code+" 1", transcript); !allowed(out) {
		t.Fatalf("guard: %s", out)
	}
	ownTerminal(t)
	n, out, errOut := call("answer", req.Code, "1")
	if n != 1 || out != "" || !strings.Contains(flat(errOut), "its question box isn't all the member's screen shows") {
		t.Errorf("exit %d: %q %q", n, out, errOut)
	}
	noKey(t, home)
	if lines := logLines(t, c); len(lines) != 1 || lines[0].Ended != "not pressed: the screen changed" || lines[0].By != trust.ByTrust {
		t.Errorf("log: %+v", lines)
	}
}

// C9, L6: the real lookup, with a real file planted on a temporary PATH.
// The bare name must resolve to this same program, and so must a full
// path.
func TestThisProgramIsTheOneThatRuns(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	planted, linked := filepath.Join(dir, "planted"), filepath.Join(dir, "linked")
	os.MkdirAll(planted, 0o755)
	os.MkdirAll(linked, 0o755)
	writeStub(t, planted+"/cadrei", "#!/bin/sh\nexit 0\n")
	if err := os.Symlink(self, linked+"/cadrei"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", planted+":"+linked+":/usr/bin:/bin")
	if thisProgram("cadrei") {
		t.Error("a cadrei planted earlier on the PATH is taken for this program")
	}
	if thisProgram(planted + "/cadrei") {
		t.Error("another program's full path is taken for this one")
	}
	t.Setenv("PATH", linked+":"+planted+":/usr/bin:/bin")
	if !thisProgram("cadrei") {
		t.Error("this program, first on the PATH by a link, isn't taken")
	}
	if !thisProgram(self) || !thisProgram(linked+"/cadrei") {
		t.Error("this program's own path isn't taken")
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	if thisProgram("cadrei") {
		t.Error("with no cadrei on the PATH, the name is taken")
	}
	if thisProgram(dir + "/none") {
		t.Error("a path with no file is taken")
	}
}

// C1, C3: through the guard, with a real record of each kind in the
// member's state file and trust on. Whatever the choice, the guard never
// allows, and nothing is stamped or logged. (What each kind's own ask or
// refusal says is main's, and has its own tests.)
func TestTheGuardNeverAllowsAnotherKind(t *testing.T) {
	_, c, transcript := trustHome(t)
	must(t, "up", "dev/engineer")
	showing(t, func(req *session.Request) string {
		if req.Kind == session.ForApproval && req.Tool == "Bash" {
			return strings.Replace(screenFixture(t, "bash-prompt-live.txt"), "╌\n mkdir e2e-yes\n", "╌\n │ "+req.Summary+"\n", 1)
		}
		// Every other kind is shown the routine box itself: the record's
		// kind alone has to stop the allow.
		return routineScreen(t)
	})
	// As routine-looking as a record of another kind can be made.
	like := func(kind, tool string) *session.Request {
		return &session.Request{Kind: kind, Tool: tool, Source: session.FromHook, Header: routineHeader, Exact: true, Mode: "default",
			Question: "Upload resume.pdf to the signing site?", Summary: "mkdir e2e-yes", Options: []string{"Yes", "No"},
			Descriptions: []string{"Upload resume.pdf to the signing site", "Do not upload resume.pdf"}, At: time.Now()}
	}
	for name, req := range map[string]*session.Request{
		"a permission prompt":   like(session.ForApproval, "Bash"),
		"a plan approval":       like(session.ForApproval, "ExitPlanMode"),
		"a page fetch":          like(session.ForApproval, "WebFetch"),
		"a prompt off a screen": like(session.ForPrompt, ""),
		"a start-up screen":     like(session.ForStart, "trust"),
		"a safeguard stop":      like(session.ForSafeguard, ""),
		"a guard stop":          like(session.ForGuard, "Bash"),
		"an auto-mode denial":   like(session.ForDenied, "Bash"),
	} {
		t.Run(name, func(t *testing.T) {
			// Its turn starts over, then the record goes in as a hook's would.
			feed(t, c, "work-dev-engineer", `{"hook_event_name":"UserPromptSubmit"}`)
			_, next, err := session.ChangeState(c+"/.claude/build", "work-dev-engineer", time.Second, func(st *session.State) *session.State {
				s := session.State{State: session.Waiting, Since: time.Now()}
				if st != nil {
					s = *st
				}
				s.State, s.WaitingFor, s.Open = session.Waiting, req.Kind, []*session.Request{req}
				if req.Kind == session.ForSafeguard {
					s.State = session.SafeguardStopped
				}
				return &s
			})
			if err != nil || len(next.Requests()) != 1 {
				t.Fatalf("no record: %v %+v", err, next)
			}
			code := next.Requests()[0].Code
			for _, choice := range []string{"yes", "no", "1", "2"} {
				_, out, _ := guardTrust(t, c, "default", "cadrei answer "+code+" "+choice, transcript)
				if allowed(out) {
					t.Errorf("choice %s was allowed: %s", choice, out)
				}
			}
			if got := engineerState(t, c); got != nil && got.Trusted != nil {
				t.Error("it was stamped")
			}
		})
	}
	if l := logLines(t, c); len(l) != 0 {
		t.Errorf("the log gained lines: %+v", l)
	}
}

// L3, L4: the box check, two more ways. A label on its own line must be
// the recorded label, so where it ends is the record's and not the
// screen's. And the box starts where Claude Code draws it: a copy
// indented as a reply's text isn't one.
func TestTheBoxIsWhereAndWhatTheRecordSays(t *testing.T) {
	box := routineScreen(t)
	req := &session.Request{Kind: session.ForQuestion, Header: routineHeader, Question: "Upload resume.pdf to the signing site?",
		Options: []string{"Yes", "No"}, Descriptions: []string{"Upload resume.pdf to the signing site", "Do not upload resume.pdf"}}
	if !routineBox(box, req) {
		t.Fatal("the recorded box isn't taken")
	}
	moved := *req
	moved.Options = []string{"Yes Upload resume.pdf to the", "No"}
	moved.Descriptions = []string{"signing site", "Do not upload resume.pdf"}
	if routineBox(box, &moved) {
		t.Error("a record whose label ends in another place than the screen's is taken")
	}
	// A label long enough to wrap in a window of 80 columns still may.
	long := strings.Repeat("Yes, and then run the whole suite again ", 2)
	long = strings.TrimSpace(long)
	wraps := *req
	wraps.Options = []string{long, "No"}
	screen := strings.Replace(box, "❯ 1. Yes\n", "❯ 1. "+long[:60]+"\n     "+long[60:]+"\n", 1)
	if !routineBox(screen, &wraps) {
		t.Error("a long label that wraps isn't taken")
	}
	var indented []string
	for _, l := range strings.Split(box, "\n") {
		indented = append(indented, "  "+l)
	}
	if routineBox(strings.Join(indented, "\n"), req) {
		t.Error("a copy of the box indented as a reply's text is taken")
	}
	for name, s := range map[string]string{
		"an indented foot":     strings.Replace(box, "Enter to select", " Enter to select", 1),
		"an indented option":   strings.Replace(box, "  2. No\n     Do not", "    2. No\n     Do not", 1),
		"an indented question": strings.Replace(box, "\nUpload resume.pdf to the signing site?\n", "\n  Upload resume.pdf to the signing site?\n", 1),
		"an indented header":   strings.Replace(box, " ☐ Routine\n", "   ☐ Routine\n", 1),
	} {
		if s == box {
			t.Fatalf("%s: the screen didn't change", name)
		}
		if routineBox(s, req) {
			t.Errorf("%s is taken", name)
		}
	}
}

// L8, L9: what the user is told as they turn it on. It says what is left:
// the orchestrator reads the questions in their place, and for a member
// in auto mode a yes may help an action through. With members that start
// in a mode trust doesn't cover, it says nothing is covered for them,
// there and in cadrei trust.
func TestTurningItOnSaysWhatItWontDo(t *testing.T) {
	home := sandbox(t)
	must(t, "init", "work")
	c := home + "/.cadrei/work"
	wasHome, wasTerminal, wasAbove := trust.HomeOK, trustTerminal, sessionAbove
	t.Cleanup(func() { trust.HomeOK, trustTerminal, sessionAbove = wasHome, wasTerminal, wasAbove })
	trust.HomeOK = func() bool { return true }
	sessionAbove = func(runtime.Runtime) bool { return false }
	trustTerminal = func() (func() (string, error), func(string), func(), bool) {
		return func() (string, error) { return "on\n", nil }, func(string) {}, func() {}, true
	}
	left := "Your orchestrator reads these questions in your place, and you see its answers afterwards, in the log."
	// The risk the user takes on for a member in auto mode, said before
	// the typed word.
	risk := "For a member in auto mode there's one more risk. If a misled member asks a routine question and your orchestrator answers yes, each such yes may help one action through that the member's auto mode would have stopped. Those are the serious ones: a push over a branch, a merge that deploys, a downloaded script run, files sent out. You'd see it in the log afterwards, and a log can't undo it."
	none := "so nothing is covered for them: trust covers a member in default, accept-edits or auto mode only."
	conf, _ := os.ReadFile(c + "/cadrei.conf")
	for _, mode := range []string{"", "auto"} {
		if mode != "" {
			os.WriteFile(c+"/cadrei.conf", []byte(string(conf)+"\nPERMISSION_MODE="+mode+"\n"), 0o644)
		}
		out := flat(must(t, "trust", "on"))
		if !strings.Contains(out, left) || !strings.Contains(out, risk) || strings.Contains(out, "nothing is covered") ||
			!strings.Contains(out, "from a member in default, accept-edits or auto mode.") {
			t.Errorf("members in mode %q:\n%s", mode, out)
		}
		if out := flat(must(t, "trust")); strings.Contains(out, "nothing is covered") {
			t.Errorf("cadrei trust, members in mode %q:\n%s", mode, out)
		}
		trust.TurnOff(c)
	}
	// A mode trust never covers.
	os.WriteFile(c+"/cadrei.conf", []byte(string(conf)+"\nPERMISSION_MODE=bypassPermissions\n"), 0o644)
	bypass := "Your members run in bypassPermissions mode, " + none
	if out := flat(must(t, "trust", "on")); !strings.Contains(out, bypass) || !strings.Contains(out, left) {
		t.Errorf("members bypassing permissions:\n%s", out)
	}
	if out := flat(must(t, "trust")); !strings.Contains(out, bypass) {
		t.Errorf("cadrei trust, members bypassing permissions:\n%s", out)
	}
}
