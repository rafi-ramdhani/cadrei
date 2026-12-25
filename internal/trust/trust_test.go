//go:build !windows

package trust

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafi-ramdhani/cadrei/internal/cadreis"
	"github.com/rafi-ramdhani/cadrei/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// home is a fresh HOME that counts as the account's own, with a crew
// folder and its build folder.
func home(t *testing.T) (crew, build string) {
	t.Helper()
	h, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", h)
	was := HomeOK
	HomeOK = func() bool { return true }
	t.Cleanup(func() { HomeOK = was })
	crew = filepath.Join(h, ".cadrei", "work")
	build = filepath.Join(crew, ".claude", "build")
	if err := os.MkdirAll(filepath.Join(build, "state"), 0o755); err != nil {
		t.Fatal(err)
	}
	return crew, build
}

func on(t *testing.T, crew string) {
	t.Helper()
	if _, err := TurnOn(crew, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	if !InEffect(crew, RoutineQuestions) {
		t.Fatalf("trust isn't in effect after it was turned on: %v", statusOf(crew))
	}
}

func statusOf(crew string) string {
	_, on, why := Status(crew)
	if on {
		return "on"
	}
	return "off: " + why
}

// A1, A2: off until it's turned on, and off again after.
func TestOffUntilTurnedOn(t *testing.T) {
	crew, _ := home(t)
	if On(crew) || InEffect(crew, RoutineQuestions) {
		t.Fatal("a new crew has trust on")
	}
	on(t, crew)
	e, _, _ := Status(crew)
	if e.Version != "test" || e.Path != crew || e.Machine == "" || len(e.Covers) != 1 || e.Covers[0] != RoutineQuestions || e.Since.IsZero() {
		t.Errorf("entry: %+v", e)
	}
	if was, err := TurnOff(crew); err != nil || !was {
		t.Errorf("off: %v %v", was, err)
	}
	if On(crew) {
		t.Error("still on after off")
	}
	if was, err := TurnOff(crew); err != nil || was {
		t.Errorf("off twice: %v %v", was, err)
	}
}

// A6: every doubt reads as off.
func TestEveryDoubtReadsAsOff(t *testing.T) {
	entry := func(crew, machine, covers string) string {
		return `{"version":1,"crews":{"` + crew + `":{"on":true,"since":"2026-12-26T00:00:00Z","cadrei_version":"x","covers":[` + covers + `],"path":"` + crew + `","machine":"` + machine + `"}}}`
	}
	for name, breakIt := range map[string]func(t *testing.T, crew string){
		"another crew's path": func(t *testing.T, crew string) {
			m, _ := Machine()
			raw := strings.Replace(entry(crew, m, `"routine-questions"`), `"path":"`+crew+`"`, `"path":"`+crew+`-other"`, 1)
			os.WriteFile(EntryPath(), []byte(raw), 0o600)
		},
		"another machine": func(t *testing.T, crew string) {
			os.WriteFile(EntryPath(), []byte(entry(crew, "not-this-one", `"routine-questions"`)), 0o600)
		},
		"a broken file": func(t *testing.T, crew string) { os.WriteFile(EntryPath(), []byte(`{"version":1,"crews":`), 0o600) },
		"an unknown item": func(t *testing.T, crew string) {
			m, _ := Machine()
			os.WriteFile(EntryPath(), []byte(entry(crew, m, `"routine-questions","permission-prompts"`)), 0o600)
		},
		"nothing covered": func(t *testing.T, crew string) {
			m, _ := Machine()
			os.WriteFile(EntryPath(), []byte(entry(crew, m, ``)), 0o600)
		},
		"an unknown field": func(t *testing.T, crew string) {
			raw, _ := os.ReadFile(EntryPath())
			os.WriteFile(EntryPath(), []byte(strings.Replace(string(raw), `"on": true`, `"on": true, "wider": true`, 1)), 0o600)
		},
		"a key twice": func(t *testing.T, crew string) {
			raw, _ := os.ReadFile(EntryPath())
			os.WriteFile(EntryPath(), []byte(strings.Replace(string(raw), `"on": true`, `"on": false, "on": true`, 1)), 0o600)
		},
		"a newer file version": func(t *testing.T, crew string) {
			raw, _ := os.ReadFile(EntryPath())
			os.WriteFile(EntryPath(), []byte(strings.Replace(string(raw), `"version": 1`, `"version": 2`, 1)), 0o600)
		},
		"a linked file": func(t *testing.T, crew string) {
			real := EntryPath() + ".real"
			os.Rename(EntryPath(), real)
			if err := os.Symlink(real, EntryPath()); err != nil {
				t.Fatal(err)
			}
		},
		"a linked config folder": func(t *testing.T, crew string) {
			real := cadreis.ConfigDir() + "-real"
			os.Rename(cadreis.ConfigDir(), real)
			if err := os.Symlink(real, cadreis.ConfigDir()); err != nil {
				t.Fatal(err)
			}
		},
		"a HOME that isn't the account's": func(t *testing.T, crew string) {
			was := HomeOK
			HomeOK = func() bool { return false }
			t.Cleanup(func() { HomeOK = was })
		},
		"a machine cadrei can't name": func(t *testing.T, crew string) {
			was := Machine
			Machine = func() (string, error) { return "", errors.New("none") }
			t.Cleanup(func() { Machine = was })
		},
	} {
		t.Run(name, func(t *testing.T) {
			crew, _ := home(t)
			on(t, crew)
			breakIt(t, crew)
			if On(crew) || InEffect(crew, RoutineQuestions) {
				t.Errorf("%s reads as on", name)
			}
		})
	}
}

// L6: the real check compares HOME with the account's own home folder.
func TestHomeMustBeTheAccountsOwn(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	was := accountHome
	t.Cleanup(func() { accountHome = was })
	accountHome = func() (string, error) { return h, nil }
	if !HomeOK() {
		t.Error("the account's own home isn't taken")
	}
	accountHome = func() (string, error) { return filepath.Join(h, "elsewhere"), nil }
	if HomeOK() {
		t.Error("a HOME that isn't the account's is taken")
	}
	accountHome = func() (string, error) { return "", errors.New("no account") }
	if HomeOK() {
		t.Error("a home cadrei can't learn is taken")
	}
}

// A7: an entry is never widened by a cadrei that knows more kinds.
func TestAnEntryIsNeverWidened(t *testing.T) {
	crew, _ := home(t)
	on(t, crew)
	before, _ := os.ReadFile(EntryPath())
	known["permission-prompts"] = true
	t.Cleanup(func() { delete(known, "permission-prompts") })
	if !InEffect(crew, RoutineQuestions) || InEffect(crew, "permission-prompts") {
		t.Error("the entry covers what it wasn't written for")
	}
	if after, _ := os.ReadFile(EntryPath()); string(after) != string(before) {
		t.Error("the entry was rewritten")
	}
}

// A8, L5: one crew's change keeps the others' entries, and a broken file
// has every crew off.
func TestOtherCrewsEntriesAreKept(t *testing.T) {
	crew, _ := home(t)
	other := crew + "2"
	on(t, crew)
	on(t, other)
	if !On(crew) || !On(other) {
		t.Fatal("both should be on")
	}
	TurnOff(other)
	if !On(crew) || On(other) {
		t.Error("turning one off changed the other")
	}
	if err := Remove(crew); err != nil {
		t.Fatal(err)
	}
	if On(crew) {
		t.Error("on after its entry was removed")
	}
	if _, ok := ReadCounts(crew); ok {
		t.Error("its counts are still there after Remove (P5)")
	}
	if _, ok := ReadCounts(other); !ok {
		t.Error("the other crew's counts went with it")
	}
	on(t, crew)
	Forget()
	if On(crew) || On(other) {
		t.Error("on after Forget")
	}
	for _, p := range []string{EntryPath(), CountPath()} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s is still there", p)
		}
	}
}

func line(id string) Line {
	return Line{ID: id, T: time.Now().UTC().Truncate(time.Second), Member: "work-dev-engineer", Mode: "default", Code: "k2m", By: ByTrust,
		Question: "Run the tests again?", Options: []Option{{"Yes", "Run them"}, {"No", "Go on"}}, Pick: 1, Ended: Pending}
}

// P1: while trust is on, counts that are missing or broken mean it isn't
// in effect, and nothing is written to the log, until it's turned on
// again.
func TestCountsThatDontReadMeanNotInEffect(t *testing.T) {
	for name, breakIt := range map[string]func(){
		"missing":  func() { os.Remove(CountPath()) },
		"broken":   func() { os.WriteFile(CountPath(), []byte("{"), 0o600) },
		"empty":    func() { os.WriteFile(CountPath(), nil, 0o600) },
		"no entry": func() { os.WriteFile(CountPath(), []byte(`{"version":1,"crews":{}}`), 0o600) },
		"below zero": func() {
			raw, _ := os.ReadFile(CountPath())
			os.WriteFile(CountPath(), []byte(strings.Replace(string(raw), `"written": 0`, `"written": -1`, 1)), 0o600)
		},
		"a linked file": func() { os.Rename(CountPath(), CountPath()+".r"); os.Symlink(CountPath()+".r", CountPath()) },
	} {
		t.Run(name, func(t *testing.T) {
			crew, build := home(t)
			on(t, crew)
			breakIt()
			if !On(crew) {
				t.Error("broken counts turned the setting off: only the user does that")
			}
			if InEffect(crew, RoutineQuestions) {
				t.Error("in effect with counts that don't read")
			}
			if err := Append(crew, build, line("a1")); err == nil {
				t.Error("a line was written with no counts")
			}
			if _, held := ReadLog(build, true); held != 0 {
				t.Errorf("the log holds %d lines", held)
			}
			// Turned on again, the counts start over and it's in effect.
			on(t, crew)
		})
	}
}

// B8, P3: a line is counted when it's written, and pressed only when told.
func TestCountsFollowTheLog(t *testing.T) {
	crew, build := home(t)
	on(t, crew)
	for i, id := range []string{"a1", "a2", "a3"} {
		if err := Append(crew, build, line(id)); err != nil {
			t.Fatal(err)
		}
		if c, _ := ReadCounts(crew); c.Written != i+1 || c.Pressed != 0 {
			t.Errorf("after %s: %+v", id, c)
		}
	}
	if err := End(crew, build, "a1", Gone, true); err != nil {
		t.Fatal(err)
	}
	if err := End(crew, build, "a2", NotPressed("the screen changed"), false); err != nil {
		t.Fatal(err)
	}
	if c, _ := ReadCounts(crew); c.Written != 3 || c.Pressed != 1 || c.Dropped != 0 {
		t.Errorf("counts: %+v", c)
	}
	lines, held := ReadLog(build, true)
	if held != 3 || len(lines) != 3 || lines[0].Ended != Gone || lines[1].Ended != "not pressed: the screen changed" || lines[2].Ended != Pending {
		t.Errorf("log: %d %+v", held, lines)
	}
	if lines[0].Question != "Run the tests again?" || lines[0].Options[1].Description != "Go on" || lines[0].Pick != 1 || lines[0].By != ByTrust {
		t.Errorf("a line lost something: %+v", lines[0])
	}
	if n, ok := Missing(crew, build); !ok || n != 0 {
		t.Errorf("missing: %d %v", n, ok)
	}
	if st, err := os.Stat(LogPath(build)); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("the log's mode: %v %v", st.Mode(), err)
	}
	// An off and an on keep the counts, so the log still adds up (P4).
	TurnOff(crew)
	if kept, err := TurnOn(crew, "test", time.Now()); err != nil || !kept {
		t.Errorf("on again: kept %v, %v", kept, err)
	}
	if n, ok := Missing(crew, build); !ok || n != 0 {
		t.Errorf("missing after off and on: %d %v", n, ok)
	}
}

// D3, P2: a line or a file removed by hand shows as missing, never as
// dropped, and a line added by hand shows too.
func TestRemovedLinesShowAsMissing(t *testing.T) {
	crew, build := home(t)
	on(t, crew)
	was := logLimit
	t.Cleanup(func() { logLimit = was })
	logLimit = 600 // two lines fit, the third moves the log aside
	for _, id := range []string{"a1", "a2", "a3", "a4"} {
		if err := Append(crew, build, line(id)); err != nil {
			t.Fatal(err)
		}
	}
	older := LogPath(build) + ".1"
	if _, err := os.Stat(older); err != nil {
		t.Fatal("the log didn't move aside")
	}
	if n, _ := Missing(crew, build); n != 0 {
		t.Fatalf("missing before anything was removed: %d", n)
	}
	drop := func(path string) {
		raw, _ := os.ReadFile(path)
		_, rest, _ := strings.Cut(string(raw), "\n")
		os.WriteFile(path, []byte(rest), 0o600)
	}
	drop(LogPath(build))
	if n, _ := Missing(crew, build); n != 1 {
		t.Errorf("a line removed from the log: missing %d", n)
	}
	drop(older)
	if n, _ := Missing(crew, build); n != 2 {
		t.Errorf("a line removed from the older file: missing %d", n)
	}
	left := countLines(older)
	os.Remove(older)
	if n, _ := Missing(crew, build); n != 2+left {
		t.Errorf("the older file removed whole: missing %d, want %d", n, 2+left)
	}
	if c, _ := ReadCounts(crew); c.Dropped != 0 {
		t.Errorf("removed lines were counted as dropped: %+v", c)
	}
	// Lines cadrei didn't write.
	f, _ := os.OpenFile(LogPath(build), os.O_APPEND|os.O_WRONLY, 0)
	for i := 0; i < 2+left+3; i++ {
		f.WriteString(`{"id":"forged","by":"user"}` + "\n")
	}
	f.Close()
	if n, _ := Missing(crew, build); n != -3 {
		t.Errorf("lines added by hand: missing %d, want -3", n)
	}
}

// D4, M7: the log moves aside past its size, and the lines that go with
// the older file are counted as dropped, so nothing reads as missing.
func TestTheLogMovesAsideBySize(t *testing.T) {
	crew, build := home(t)
	on(t, crew)
	was := logLimit
	t.Cleanup(func() { logLimit = was })
	logLimit = 600
	for i := 0; i < 12; i++ {
		if err := Append(crew, build, line("id"+string(rune('a'+i)))); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := ReadCounts(crew)
	_, held := ReadLog(build, true)
	if c.Written != 12 || c.Dropped == 0 || c.Written-c.Dropped != held {
		t.Errorf("written %d, dropped %d, held %d", c.Written, c.Dropped, held)
	}
	if n, ok := Missing(crew, build); !ok || n != 0 {
		t.Errorf("missing after an honest move: %d", n)
	}
	newer, _ := ReadLog(build, false)
	all, _ := ReadLog(build, true)
	if len(newer) >= len(all) || all[len(all)-1].ID != "idl" {
		t.Errorf("both files: %d newer, %d in all", len(newer), len(all))
	}
	// An answer that ended after its line moved to the older file.
	if err := End(crew, build, all[0].ID, Gone, false); err != nil {
		t.Errorf("ending a line in the older file: %v", err)
	}
}

// P4: turned on with a log there and counts that don't read, the caller
// moves the old log aside, and the counts start at zero with nothing
// missing and nothing added.
func TestAnOldLogMovesAsideWhenCountsStartOver(t *testing.T) {
	crew, build := home(t)
	on(t, crew)
	Append(crew, build, line("a1"))
	os.Remove(CountPath())
	if !HasLog(build) {
		t.Fatal("no log")
	}
	moved := LogAside(build, time.Now())
	if len(moved) != 1 || HasLog(build) {
		t.Fatalf("moved %v, still a log: %v", moved, HasLog(build))
	}
	if kept, err := TurnOn(crew, "test", time.Now()); err != nil || kept {
		t.Errorf("on: kept %v, %v", kept, err)
	}
	if n, ok := Missing(crew, build); !ok || n != 0 {
		t.Errorf("missing: %d %v", n, ok)
	}
	if raw, err := os.ReadFile(moved[0]); err != nil || !strings.Contains(string(raw), `"id":"a1"`) {
		t.Errorf("the old log's line is gone: %v", err)
	}
}

// R1: an answer's writes never touch trust.json, so an off typed while
// one is under way stays off.
func TestTheLogNeverWritesTheSetting(t *testing.T) {
	crew, build := home(t)
	on(t, crew)
	TurnOff(crew)
	before, _ := os.ReadFile(EntryPath())
	if err := Append(crew, build, line("a1")); err != nil {
		t.Fatal(err)
	}
	End(crew, build, "a1", Gone, true)
	if after, _ := os.ReadFile(EntryPath()); string(after) != string(before) {
		t.Error("a log write changed trust.json")
	}
	if On(crew) {
		t.Error("on again after a log write")
	}
}
