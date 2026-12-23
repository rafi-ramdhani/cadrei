//go:build !windows

package main

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/rafi-ramdhani/cadrei/internal/cadreis"
	"github.com/rafi-ramdhani/cadrei/internal/gitx"
	"github.com/rafi-ramdhani/cadrei/internal/memory"
	"github.com/rafi-ramdhani/cadrei/internal/paths"
)

// envEndWorker marks the process that does the session end hook's work,
// apart from the hook Claude Code runs.
const envEndWorker = "CADREI_HOOK_END_WORKER"

var (
	// endPushLimit is how long the push at a session's end may take. The
	// worker is on its own by then, so this only keeps a hung push from
	// staying around.
	endPushLimit = 30 * time.Second
	// endLockWait is how long the worker waits for another commit of the
	// memory (the next session's start) before it leaves it to that one.
	endLockWait = 5 * time.Second
	// endInline makes the hook do its work itself (for tests).
	endInline = false
)

// runHookEnd is the hidden cadrei hook end: the session end hook in the
// orchestrator's settings. It commits the orchestrator's memory, as the
// session start hook does, and pushes the crew to its backup, so another
// machine gets this one's latest notes.
//
// The hook itself only starts a worker of its own and returns: Claude
// Code's exit neither waits for the push nor ends it. It says nothing and
// never fails: whatever it couldn't do, the next start does or names (the
// commit by its own hook, the push in the snapshot's backup line).
//
// It runs for every end Claude Code names (an exit, /clear, a logout):
// each is a point where the notes so far are worth keeping. A Claude Code
// that is killed runs no hook, and the next start's commit covers that.
func runHookEnd(e *env) int {
	defer func() { recover() }()
	if inMember() || os.Getenv("CADREI_ORCHESTRATOR") == "" {
		return 0
	}
	if os.Getenv(envEndWorker) == "" && !endInline {
		startEndWorker()
		return 0
	}
	wd, _ := paths.Getwd()
	r, err := cadreis.Resolve(wd, nil)
	if err != nil {
		return 0
	}
	endMemory(r.Cadrei)
	return 0
}

// startEndWorker runs this program's hook end again in a session of its
// own, with nothing to read or write, and doesn't wait for it.
func startEndWorker() {
	self, err := os.Executable()
	if err != nil {
		return
	}
	c := exec.Command(self, "hook", "end")
	c.Env = append(os.Environ(), envEndWorker+"=1")
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if c.Start() == nil {
		c.Process.Release()
	}
}

// endMemory commits the crew's memory and pushes the crew, when it may:
//
//   - the crew keeps the memory, the user was told, and this isn't the
//     session that told them (commitMemory's rule);
//   - no other commit of the memory is under way (the memory lock, held
//     through the push, so two ends don't push at once);
//   - for the push: the crew has a backup, its branch follows the branch
//     of the same name on origin, it has commits that aren't there yet,
//     and git isn't in the middle of something.
//
// The push is a plain one, through the crew's pre-push check: never
// forced, and with no pull, rebase or merge before it. One that origin
// refuses (it has commits this machine lacks) or the check holds back
// changes nothing, here or there.
func endMemory(c cadreis.Cadrei) {
	if os.Getenv(envMemoryNotice) != "" || !memoryShared(c) {
		return
	}
	release, _, err := lockMemory(c, endLockWait)
	if err != nil {
		return
	}
	defer release()
	crew := paths.Real(c.Path)
	memory.Commit(crew, memoryCommit)
	if !memory.HasRemote(crew) || memory.Unpushed(crew) <= 0 || memory.Busy(crew) != "" || !followsOrigin(crew) {
		return
	}
	pushWithin(crew, endPushLimit)
}

// followsOrigin reports whether the crew's branch follows the branch of
// its own name on origin, which is where pushWithin pushes: any other
// setup is the user's own, and a push there could make a new branch.
func followsOrigin(crew string) bool {
	read := func(args ...string) string {
		out, err := gitx.Reading(crew, args...).Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	branch := read("symbolic-ref", "-q", "--short", "HEAD")
	return branch != "" && read("rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}") == "origin/"+branch
}
