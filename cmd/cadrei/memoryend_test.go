//go:build !windows

package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/rafi-ramdhani/cadrei/internal/cadreis"
)

// endCrew is a crew whose memory lives in it, committed, with the user
// told, and a backup it's up to date with. The hook does its work itself
// here, and pushes skip git hooks: the pre-push check would run this test
// binary (tests/smoke.sh pushes through it).
func endCrew(t *testing.T) (c, bare string) {
	t.Helper()
	home, c, _ := memoryCrew(t)
	must(t)
	must(t)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
	t.Setenv("GIT_CONFIG_VALUE_0", home+"/no-hooks")
	bare = backedUp(t, c)
	t.Setenv("CADREI_HOME", c)
	t.Setenv("CADREI_ORCHESTRATOR", "1")
	endInline = true
	t.Cleanup(func() { endInline = false })
	return c, bare
}

// git runs git in dir and returns what it printed, trimmed.
func gitOut(dir string, args ...string) string {
	out, _ := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	return strings.TrimSpace(string(out))
}

// ended runs the session end hook, which says nothing and never fails.
func ended(t *testing.T) {
	t.Helper()
	if code, out, errOut := callIn(`{"hook_event_name":"SessionEnd","reason":"other"}`, "hook", "end"); code != 0 || out != "" || errOut != "" {
		t.Errorf("hook end: exit %d, %q %q", code, out, errOut)
	}
}

// 0.2.3 item 2: when the orchestrator's session ends, its memory is
// committed, alone, and the crew is pushed to its backup.
func TestASessionsEndCommitsAndPushesTheMemory(t *testing.T) {
	c, bare := endCrew(t)
	// The orchestrator's settings run the hook.
	if settings := readFile(t, c+"/.claude/build/orchestrator-settings.json"); !strings.Contains(settings, `"SessionEnd"`) || !strings.Contains(settings, " hook end 2>/dev/null; exit 0") {
		t.Errorf("no session end hook:\n%s", settings)
	}
	os.WriteFile(c+"/.memory/late.md", []byte("A note from the end of the day.\n"), 0o644)
	os.WriteFile(c+"/scratch.md", []byte("not memory\n"), 0o644)
	ended(t)
	if got := gitOut(c, "log", "-1", "--format=%s"); got != memoryCommit {
		t.Errorf("the last commit: %q", got)
	}
	if files := gitOut(c, "show", "--name-only", "--format=", "HEAD"); files != ".memory/late.md" {
		t.Errorf("the commit holds: %q", files)
	}
	if gitOut(bare, "rev-parse", "main") != gitOut(c, "rev-parse", "HEAD") {
		t.Error("the commit wasn't pushed")
	}
	// Nothing new: nothing committed, nothing pushed.
	head := gitOut(c, "rev-parse", "HEAD")
	ended(t)
	if gitOut(c, "rev-parse", "HEAD") != head {
		t.Error("a second end committed again")
	}
}

// Only the orchestrator's session, only a memory the crew keeps and the
// user was told about, and never the session that told them.
func TestASessionsEndLeavesWhatIsntItsToSave(t *testing.T) {
	c, bare := endCrew(t)
	crew := cadreis.Cadrei{Name: "work", Path: c}
	head := gitOut(c, "rev-parse", "HEAD")
	os.WriteFile(c+"/.memory/late.md", []byte("late\n"), 0o644)
	untouched := func(why string) {
		t.Helper()
		ended(t)
		if gitOut(c, "rev-parse", "HEAD") != head || gitOut(bare, "rev-parse", "main") != head {
			t.Errorf("%s: it committed or pushed", why)
		}
	}
	t.Setenv("CADREI_MEMBER", "work-dev-engineer")
	untouched("in a member")
	os.Unsetenv("CADREI_MEMBER")
	os.Unsetenv("CADREI_ORCHESTRATOR")
	untouched("outside the orchestrator")
	t.Setenv("CADREI_ORCHESTRATOR", "1")
	t.Setenv(envMemoryNotice, "1")
	untouched("in the session that gave the notice")
	os.Unsetenv(envMemoryNotice)
	cadreis.SetMemoryNotice(crew, "")
	untouched("before the notice")
	cadreis.SetMemoryNotice(crew, "2026-10-14T12:00:00Z")
	conf := readFile(t, c+"/cadrei.conf")
	os.WriteFile(c+"/cadrei.conf", []byte(conf+"MEMORY=machine\n"), 0o644)
	untouched("with the memory kept on this machine")
	os.WriteFile(c+"/cadrei.conf", []byte(conf), 0o644)
	// Another commit of the memory under way: left to that one.
	release, _, err := lockMemory(crew, 0)
	if err != nil {
		t.Fatal(err)
	}
	old := endLockWait
	endLockWait = 50 * time.Millisecond
	untouched("with the memory lock held")
	endLockWait = old
	release()
	ended(t)
	if gitOut(c, "rev-parse", "HEAD") == head || gitOut(bare, "rev-parse", "main") != gitOut(c, "rev-parse", "HEAD") {
		t.Error("with all of it in order, it didn't commit and push")
	}
}

// The push is a plain one: a backup with commits this machine lacks is
// left as it is (no force, no pull), a crew with no backup only commits,
// and a branch that follows no branch of its name on origin isn't pushed.
func TestASessionsEndNeverForcesAPush(t *testing.T) {
	c, bare := endCrew(t)
	// Another machine pushed first.
	other := t.TempDir() + "/other"
	for _, args := range [][]string{{"clone", "-q", bare, other}, {"-C", other, "-c", "user.name=o", "-c", "user.email=o@example.com", "commit", "-q", "--allow-empty", "-m", "from the other machine"}, {"-C", other, "push", "-q", "--no-verify", "origin", "main"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	theirs := gitOut(bare, "rev-parse", "main")
	os.WriteFile(c+"/.memory/late.md", []byte("late\n"), 0o644)
	ended(t)
	if got := gitOut(c, "log", "-1", "--format=%s"); got != memoryCommit {
		t.Errorf("the note wasn't committed: %q", got)
	}
	if gitOut(bare, "rev-parse", "main") != theirs {
		t.Error("the backup changed")
	}
	if log := gitOut(c, "log", "--format=%s"); strings.Contains(log, "from the other machine") || gitOut(c, "rev-list", "--merges", "--count", "HEAD") != "0" {
		t.Errorf("it pulled or merged:\n%s", log)
	}
	// A branch of another name: nothing new on origin.
	exec.Command("git", "-C", c, "checkout", "-q", "-b", "side").Run()
	os.WriteFile(c+"/.memory/side.md", []byte("side\n"), 0o644)
	ended(t)
	if gitOut(bare, "for-each-ref", "--format=%(refname:short)") != "main" {
		t.Errorf("a branch was made on the backup: %s", gitOut(bare, "for-each-ref", "--format=%(refname:short)"))
	}
	// No backup at all: the commit alone.
	exec.Command("git", "-C", c, "checkout", "-q", "main").Run()
	exec.Command("git", "-C", c, "remote", "remove", "origin").Run()
	os.WriteFile(c+"/.memory/alone.md", []byte("alone\n"), 0o644)
	ended(t)
	if files := gitOut(c, "show", "--name-only", "--format=", "HEAD"); !strings.Contains(files, ".memory/alone.md") {
		t.Errorf("with no backup, the note wasn't committed: %q", files)
	}
}

// A lock git left on the memory's own index (a commit killed half way)
// doesn't stop every later commit: the holder of the memory lock clears
// it.
func TestALeftoverIndexLockDoesntStopTheMemorysCommits(t *testing.T) {
	c, bare := endCrew(t)
	if err := os.WriteFile(c+"/.git/cadrei-memory-index.lock", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(c+"/.memory/late.md", []byte("late\n"), 0o644)
	ended(t)
	if files := gitOut(c, "show", "--name-only", "--format=", "HEAD"); files != ".memory/late.md" || gitOut(bare, "rev-parse", "main") != gitOut(c, "rev-parse", "HEAD") {
		t.Errorf("at an end: the commit holds %q", files)
	}
	// And at a start, a pull and an open, which commit the same way.
	os.WriteFile(c+"/.git/cadrei-memory-index.lock", nil, 0o644)
	os.WriteFile(c+"/.memory/next.md", []byte("next\n"), 0o644)
	if !saveMemory(cadreis.Cadrei{Name: "work", Path: c}) {
		t.Error("at a start: nothing was committed")
	}
}

// Two ends at once both end cleanly, with one commit and the backup up
// to date: the memory lock is let go before the push, so neither waits
// out the other's.
func TestTwoSessionsEndingAtOnce(t *testing.T) {
	c, bare := endCrew(t)
	crew := cadreis.Cadrei{Name: "work", Path: c}
	os.WriteFile(c+"/.memory/late.md", []byte("late\n"), 0o644)
	before := gitOut(c, "rev-parse", "HEAD")
	done := make(chan struct{})
	for range 2 {
		go func() { endMemory(crew); done <- struct{}{} }()
	}
	<-done
	<-done
	// One commit for the note, not two.
	if got := gitOut(c, "rev-list", "--count", before+"..HEAD"); got != "1" {
		t.Errorf("%s commits for one note:\n%s", got, gitOut(c, "log", "-3", "--format=%s"))
	}
	if gitOut(bare, "rev-parse", "main") != gitOut(c, "rev-parse", "HEAD") || gitOut(c, "status", "--porcelain", "--", ".memory") != "" {
		t.Error("the backup isn't up to date, or a note is left uncommitted")
	}
	// The lock is free again.
	release, busy, err := lockMemory(crew, 0)
	if busy || err != nil {
		t.Fatalf("the memory lock is still held: %v", err)
	}
	release()
}

// The push at an end asks nothing in a window, and keeps an ssh command
// the user set.
func TestTheEndsPushAsksNothing(t *testing.T) {
	c, _ := endCrew(t)
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("GIT_SSH", "")
	env := strings.Join(unattended(c), "\n")
	for _, want := range []string{"GIT_ASKPASS=\n", "SSH_ASKPASS=\n", "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never", "GIT_SSH_COMMAND=ssh -o BatchMode=yes"} {
		if !strings.Contains(env+"\n", want) {
			t.Errorf("no %q in:\n%s", want, env)
		}
	}
	t.Setenv("GIT_SSH_COMMAND", "ssh -i ~/.ssh/work")
	if strings.Contains(strings.Join(unattended(c), "\n"), "GIT_SSH_COMMAND") {
		t.Error("the user's GIT_SSH_COMMAND was replaced")
	}
	os.Unsetenv("GIT_SSH_COMMAND")
	exec.Command("git", "-C", c, "config", "core.sshCommand", "ssh -i ~/.ssh/work").Run()
	if strings.Contains(strings.Join(unattended(c), "\n"), "GIT_SSH_COMMAND") {
		t.Error("the crew's core.sshCommand was overridden")
	}
}

// A member can't use the hook's command: the guard refuses cadrei hook in
// any form, and the command does nothing in one.
func TestMembersCantRunTheEndHook(t *testing.T) {
	for _, c := range []string{`cadrei hook end`, `/opt/homebrew/bin/cadrei hook end`, `CADREI_ORCHESTRATOR=1 cadrei hook end`, `env -u CADREI_MEMBER cadrei hook end`, `sh -c 'cadrei hook end'`} {
		if rule, _ := memberRule(c); rule != ruleHook {
			t.Errorf("M %q: %q, want %q", c, rule, ruleHook)
		}
	}
}
