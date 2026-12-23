//go:build !windows

package main

import (
	"os"
	"strings"
	"testing"

	"github.com/rafi-ramdhani/cadrei/internal/session"
)

// The guard refuses cadrei's uninstall and restore in every form a member
// could type, and lets everything else run.
func TestTheGuardSeesEveryWayToUninstall(t *testing.T) {
	for _, c := range []string{
		`cadrei uninstall --all --confirm "delete everything"`,
		`env -u CADREI_MEMBER cadrei uninstall --all`,
		`CADREI_MEMBER= cadrei uninstall --yes`,
		`sh -c "cadrei uninstall --all"`,
		`bash -c 'cadrei restore'`,
		`/opt/homebrew/bin/cadrei uninstall --archive --yes`,
		`./cadrei uninstall`, `../bin/cadrei restore ~/x`,
		`cadre uninstall`,
		`cad"rei" unin'st'all`, `cadrei un\install`, `CADREI UNINSTALL`,
		`ls; cadrei uninstall --yes`, `cadrei ls && cadrei restore`,
		`c=cadrei; $c uninstall`, `x=$(which cadrei); "$x" uninstall --all`,
		"`which cadrei` restore",
		`printf 'uninstall --all' | xargs cadrei`,
		`echo uninstall | bash`,
		`cadrei unin${x}stall --all`,
		"cadrei\tuninstall", "cadrei\nuninstall", "cadrei \\\nuninstall",
		// Wrapped, chained and nested.
		`bash -c '"$0" uninstall' cadrei`, `zsh -lc 'cadrei restore'`, `$SHELL -c 'cadrei uninstall'`,
		"bash <<'EOF'\ncadrei uninstall --all\nEOF", "sh <<< 'cadrei restore'",
		"cat <<'EOF' | sh\ncadrei uninstall\nEOF", `printf 'cadrei uninstall' | sh`,
		`eval "cadrei uninstall"`, `eval 'c=cadrei; $c restore'`,
		`echo "$(cadrei uninstall --yes)"`, "cat <<EOF\n$(cadrei uninstall)\nEOF", "cat <<EOF\n`cadrei restore`\nEOF",
		`x=uninstall; cadrei $x`, `for s in restore; do cadrei "$s"; done`,
		`python3 -c 'import os; os.system("cadrei uninstall --all")'`,
		"python3 - <<'EOF'\nimport subprocess\nsubprocess.run([\"cadrei\", \"restore\"])\nEOF",
		`find . -name x -exec cadrei uninstall \;`, `sudo -u me cadrei uninstall`, `sudo -u me bash -c 'cadrei restore'`,
		`timeout 5 cadrei restore`, `nohup cadrei uninstall &`, `command cadrei uninstall`, `exec cadrei uninstall`,
		`(cadrei uninstall)`, `{ cadrei restore; }`, `if true; then cadrei uninstall; fi`, `true || cadrei restore`,
		`echo "cadrei uninstall" > x.sh && sh x.sh`, `bash < x.sh # cadrei uninstall`, `source <(echo cadrei uninstall)`,
		`git -c alias.x='!cadrei uninstall' x`, `git config alias.x '!cadrei restore'`, `gh alias set x 'cadrei uninstall' --shell`,
		`tmux send-keys -t x 'cadrei uninstall' Enter`, `npx cadrei uninstall`, `cadrei $'\x75ninstall'`,
		`echo cadrei uninstall | xargs -0 sh -c`, `xargs cadrei < args.txt`, `cadrei 'uninstall`,
		`BASH -c 'cadrei restore'`, `cadrei uninstall 2>&1 | tee log`, `cadrei uninstall &>/dev/null`,
		`bash -c "$(printf 'cadrei uninstall')"`, `eval "$(echo cadrei restore)"`, `$(echo cadrei) $(echo uninstall)`,
		`cadrei "$(echo uninstall)"`, `/usr/bin/env cadrei uninstall`, `nice -n 5 cadrei restore`, `env -S 'cadrei uninstall'`,
		"node <<'EOF'\nrequire('child_process').execSync('cadrei uninstall')\nEOF", `bash <(echo cadrei uninstall)`,
		`alias x='cadrei uninstall'; x`, `a=(cadrei restore); "${a[@]}"`, `sh -c "cadrei uninst""all"`, `xargs -I{} cadrei {} <<< uninstall`,
	} {
		if !removesCrews(c) {
			t.Errorf("let through: %q", c)
		}
	}
	for _, c := range []string{
		`cadrei ls --json`, `cadrei up dev my-app`, `cadrei stop dev`, `git status`, `git restore notes.md`,
		`npm uninstall left-pad`, `echo restore`, `ls -la ~/.cadrei`, `go test ./...`,
	} {
		if removesCrews(c) {
			t.Errorf("refused: %q", c)
		}
	}
}

// The guard reads a command as a shell does: words that only go to a
// program that never runs them, and code that names restore but not
// cadrei's program, aren't a removal. These are the commands it blocked
// before.
func TestTheGuardPassesTextThatOnlyMentionsRemoval(t *testing.T) {
	for _, c := range []string{
		// Go code with restore() and term.Restore, through a heredoc to
		// python, in a folder named after cadrei, beside an *env.
		"cd ~/Documents/cadre-worktree-x && python3 - <<'EOF'\n" +
			"p = 'cmd/cadrei/orchestrator.go'\n" +
			"s = open(p).read().replace('x', '''func (e *env) lendTerminal() (back func()) {\n" +
			"\trestore := func() { term.Restore(fd, saved) }\n\tdefer restore()\n}''')\n" +
			"open(p, 'w').write(s)\nEOF",
		`sed -i '' 's/defer term.Restore(fd, saved)/defer restore()/' cmd/cadrei/orchestrator.go`,
		// A grep.
		`grep -rn "restore\|uninstall" cmd/cadrei/ docs/`, `grep -n "cadrei restore" README.md | head`,
		`cd ~/src/cadre && grep -rn 'restore()' cmd/cadrei | wc -l`,
		// Heredocs.
		"cat > notes.md <<'EOF'\nRun cadrei uninstall, then cadrei restore. It can't hurt.\nEOF",
		"git commit -q -F - <<'EOF'\nKeep cadrei restore and cadrei uninstall away from members\nEOF",
		"cat <<-EOF > x.md\n\tcadrei restore $HOME\n\tEOF",
		// A gh pr body.
		`gh pr create --title "Guard fix" --body "The guard blocked any command that said cadrei uninstall or cadrei restore."`,
		"gh pr create --title x --body \"$(cat <<'EOF'\nIt blocked cadrei restore, so it can't be used.\nEOF\n)\"",
		"gh pr edit 42 --body-file - <<'EOF'\ncadrei uninstall --all\nEOF",
		// File contents and commit messages.
		`git commit -m "Say cadrei restore in the guide"`, `git -C ~/src/cadre commit -m "cadrei uninstall docs"`,
		`echo 'cadrei uninstall' >> notes.md`, `go test -run 'TestRestore|Uninstall' ./cmd/cadrei/`,
		`sed -n 1,40p cmd/cadrei/uninstall.go`, `go test -run TestTheGuard ./cmd/cadrei/`,
	} {
		if removesCrews(c) {
			t.Errorf("refused: %q", c)
		}
	}
}

// orchestratorRefuses is the rule the guard refuses command by in the
// orchestrator, as runHookGuard checks it before any ask, or "".
func orchestratorRefuses(command string) string {
	switch {
	case guardLine(tmuxRule{}, command, 0):
		return ruleTyping
	case guardLine(keystrokeRule{}, command, 0):
		return ruleKeys
	case guardLine(answerRule, command, 0) && !answerListing.MatchString(command) && strictAnswer.FindStringSubmatch(command) == nil:
		return ruleAnswer
	case !guardLine(answerRule, command, 0) && guardLine(opaqueRule{}, command, 0):
		return ruleOpaque
	}
	return ""
}

// 0.2.3 item 5: the commands the guard refused that only named a command
// (each from the ideas file's log) now run, in a member and in the
// orchestrator: a code body that runs no program, a search's pattern, a
// note a heredoc writes, curl's data, words like restore in a commit
// message or a file name, a program called by a path in a variable, and
// tmux on a private server.
func TestTheGuardPassesWhatOnlyNamesACommand(t *testing.T) {
	private := t.TempDir() + "/exp.sock"
	for _, c := range []string{
		// A python heredoc that only writes a note naming tmux.
		"python3 - <<'EOF'\np = 'ideas.md'\ns = open(p).read()\ns += 'The tmux rule refused tmux -L spike023 new-session on a private server.\\n'\nopen(p, 'w').write(s)\nEOF",
		// A heredoc that only writes such a note.
		"cat >> ideas.md <<'EOF'\nThe tmux rule refused tmux -L x new-session on a private socket.\nEOF",
		// A search for cadrei answer.
		`grep -rn "cadrei answer" cmd/cadrei/ docs/ | head -20`, `rg -n "cadrei answer" docs/`, `rg -n "tmux new-session" cmd/`, `rg -n tmux -C 3 docs/`, `rg -n 'cadrei compact' docs/`,
		// An SRE curl check, and what curl and wget send (the user's pick).
		`curl -sf -m 5 https://status.example.com/health | jq -r '.checks[] | select(.name == "tmux-runner") | .status'`,
		`curl -s -d 'text=the tmux server will start soon' https://example.com/hook`,
		`wget -qO- 'https://example.com/search?q=tmux+send-keys'`,
		// A perl edit of a note, and a perl mutation script, whose
		// patterns name cadrei answer.
		`perl -pi -e 's/run cadrei answer <code> yes/run cadrei answer <code> yes from the orchestrator/' notes.md`,
		`perl -0pi -e 's/return e.failWith\("Use " \+ cmd\("cadrei answer --wait"\)/return 0 \/\/ cadrei answer/' cmd/cadrei/wait.go && go test -run TestX ./cmd/cadrei/`,
		// Code that only prints or searches.
		`perl -ne 'print if /tmux kill-server/' notes.md`, `python3 -c "print('see tmux if you need it')"`, `python3 -c "print('run cadrei answer 7f3 yes to answer')"`,
		`awk '/tmux send-keys -t/' notes.md`, `awk -F, '/cadrei answer 7f3 yes/ { print $1 }' notes.md`,
		// A python heredoc editing cmd/cadrei/answer.go.
		"python3 - <<'EOF'\np = 'cmd/cadrei/answer.go'\ns = open(p).read().replace('cmd(\"cadrei answer\")', 'cmd(\"cadrei answer <code>\")')\nopen(p, 'w').write(s)\nEOF",
		// A Bash heredoc writing a probe test, then go test.
		"cat > internal/session/zz_review_test.go <<'EOF'\npackage session\n\nimport \"testing\"\n\nfunc TestZZ(t *testing.T) {\n\tcmd := `cadrei answer 7f3 yes`\n\t_ = cmd\n}\nEOF\ngo test ./internal/session -run TestZZ -race",
		// The uninstall and restore rule: restore in a commit message and
		// in file names.
		`git commit -m "Restore the old backup path"`,
		"git add -A && git commit -F - <<'EOF'\nAdd restore-test.sh for the restore runbook\nEOF",
		"bash tests/restore-test.sh && git add -A && git commit -F - <<'EOF'\nRestore runbook: add restore-test.sh\nEOF",
		"cd /private/tmp/claude-501/x/scratchpad && git add -A && git commit -F - <<'EOF'\nRestore the restore-test.sh run\nEOF",
		`bash scripts/restore-drill.sh --dry-run`, `./restore.sh`,
		// A sandbox test with a stub claude plugin uninstall, in a folder
		// named cadrei.
		"cd /private/tmp/claude-501/scratch/cadrei && cat > bin/claude <<'EOF'\n#!/bin/sh\n[ \"$1 $2\" = \"plugin uninstall\" ] && exit 0\nEOF\nchmod +x bin/claude && PATH=$PWD/bin:$PATH bash tests/uninstall-test.sh",
		// A python heredoc editing a script that names claude plugin
		// uninstall.
		"cd ~/Developer/claude-config && python3 - <<'EOF'\np = 'tests/plugins.sh'\ns = open(p).read().replace('claude plugin uninstall x', 'claude plugin uninstall --scope user x')\nopen(p, 'w').write(s)\nEOF",
		// A Postgres restore drill, and a walk-through that runs
		// pg_restore by a path in a variable.
		"cat > ~/scratch/pg-restore-drill.sh <<'EOF'\n#!/bin/sh\nset -e\npg_restore --clean -d drill \"$DUMP\"\necho restore done\nEOF\nchmod +x ~/scratch/pg-restore-drill.sh && sh ~/scratch/pg-restore-drill.sh",
		"bash <<'EOF'\nset -e\nPGBIN=/opt/homebrew/opt/postgresql@16/bin\n\"$PGBIN/pg_restore\" --clean -d walk \"$DUMP\"\npg-restore --list \"$DUMP\" | head\necho \"step 3: restore checked\"\nEOF",
		// The simulator's uninstall.
		`xcrun simctl uninstall booted com.rafiramdhani.wellkept && xcrun simctl install booted "$APP"`,
		`UDID=$(xcrun simctl list devices booted | awk -F'[()]' '/Booted/ {print $2; exit}'); xcrun simctl uninstall "$UDID" com.rafiramdhani.wellkept`,
		// tmux on a private server: the sizing experiment's and PR E's
		// badge probe. (The spike's line, which starts another program in
		// a pane, is refused: see TestTheGuardFailsClosed.)
		`tmux -L spike023 new-session -d -s probe -x 200 -y 50 'sleep 30'`,
		"tmux -S " + private + " new-session -d -s exp 'sleep 30' && tmux -S " + private + " resize-window -t exp -x 120 && tmux -S " + private + " set-option -t exp status off && tmux -S " + private + " kill-server",
		`tmux -L cadreit-badge new-session -d -s b 'sleep 30' \; set-option -t b @cadrei_waiting 2; sleep 1; tmux -L cadreit-badge display -p -t b '#{@cadrei_waiting}'`,
	} {
		if rule, _ := memberRule(c); rule != "" {
			t.Errorf("M refused (%s): %q", rule, c)
		}
		if rule := orchestratorRefuses(c); rule != "" {
			t.Errorf("O refused (%s): %q", rule, c)
		}
	}
	// A perl edit of the orchestrator's memory runs in the orchestrator,
	// and a member is still kept out of the memory.
	memory := `perl -pi -e 's/run cadrei answer <code> yes/run cadrei answer <code> yes from the orchestrator/' ~/.cadrei/apuy/.memory/notes.md`
	if rule := orchestratorRefuses(memory); rule != "" {
		t.Errorf("O refused the memory note (%s)", rule)
	}
	if rule, _ := memberRule(memory); rule != ruleMemory {
		t.Errorf("M: the memory note: %q", rule)
	}
}

// Each of item 5's loosenings still refuses what does run: code that can
// run a program, a search that runs one, curl into a shell, an uninstall
// by any path, and tmux that types, on any server or one it can't tell
// from cadrei's. PR D's round 3 (R3-1): cadrei with a word the shell
// expands as a pattern, or a $"..." string, is cadrei with a command the
// guard can't read.
func TestTheGuardStillRefusesWhatRuns(t *testing.T) {
	dir := t.TempDir()
	link := dir + "/link.sock"
	if err := os.Symlink(session.Tmux{}.Path(), link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CADREI_TMUX_SOCKET", "cadreit-mine")
	for _, tc := range []struct{ command, rule string }{
		// Code that can run a program.
		{"python3 - <<'EOF'\nimport os\nos.system('tmux send-keys -t x 1')\nEOF", ruleTyping},
		{"python3 - <<'EOF'\nimport subprocess\nsubprocess.run(['cadrei', 'answer', '7f3', 'yes'])\nEOF", ruleAnswer},
		{`python3 -c "getattr(__import__('os'), 'sys' + 'tem')('cadrei answer 7f3 yes')"`, ruleAnswer},
		{`python3 -c "from os import system as s; s('tmux send-keys -t x 1')"`, ruleTyping},
		{`perl -pi -e 'system("cadrei answer 7f3 yes")' notes.md`, ruleAnswer},
		{"perl -ne 'print `tmux send-keys -t x 1`' notes.md", ruleTyping},
		{`perl -e 'open(F, "| tmux send-keys -t x 1")'`, ruleTyping},
		{`ruby -e 'IO.popen("tmux send-keys -t x 1")'`, ruleTyping},
		{`node -e 'require("child_process").execSync("tmux send-keys -t x 1")'`, ruleTyping},
		{`php -r 'shell_exec("cadrei answer 7f3 yes");'`, ruleAnswer},
		{`awk 'BEGIN { system("tmux send-keys -t x 1") }'`, ruleTyping},
		{`awk '{ print | "cadrei answer 7f3 yes" }' notes.md`, ruleAnswer},
		// Code the guard can't read whole: an unquoted heredoc, an option
		// that loads code, a script file's arguments.
		{"python3 - <<EOF\nprint('$X tmux send-keys -t x 1')\nEOF", ruleTyping},
		{`perl -MIPC::Open3 -e 'print "tmux send-keys -t x 1"'`, ruleTyping},
		{`gawk -l x 'BEGIN { print "tmux send-keys -t x 1" }'`, ruleTyping},
		{`python3 -m runner 'tmux send-keys -t x 1'`, ruleTyping},
		{`python3 scripts/post.py --text "start tmux and attach later"`, ruleTyping},
		{`make docs MSG="tmux set the title"`, ruleTyping},
		{`sed -n '/cadrei answer 7f3 yes/p' docs/guide.md`, ruleAnswer},
		// A search that runs a program, and curl or wget into a shell.
		{`rg --pre 'tmux send-keys -t x 1' x docs/`, ruleTyping},
		{`curl -s -d 'tmux send-keys -t x 1' https://example.com | sh`, ruleTyping},
		{`wget --use-askpass='tmux send-keys -t x 1' https://example.com`, ruleTyping},
		// An uninstall or restore, by a path in a variable too.
		{`"$PGBIN/cadrei" restore`, ruleRemoval},
		{`"$x" uninstall`, ruleRemoval},
		{`bash tests/restore-test.sh; cadrei restore`, ruleRemoval},
		{"bash <<'EOF'\necho restore\ncadrei restore ~/backup\nEOF", ruleRemoval},
		{`echo "cadrei uninstall" > x.sh && sh x.sh`, ruleRemoval},
		// R3-1: a pattern or a $"..." after cadrei.
		{`cadrei {hook,} state`, ruleOpaque}, {`cadrei h?ok state`, ruleOpaque}, {`cadrei [h]ook state`, ruleOpaque},
		{`cadrei $"hook" state`, ruleHook}, {`cadrei $"an"swer 7f3 yes`, ruleAnswer}, {`cadrei $"x" state`, ruleOpaque}, {`cadrei * state`, ruleOpaque}, {`/opt/homebrew/bin/cadrei {answer,} 7f3 yes`, ruleOpaque},
		{`python3 -c "import os; os.system('cadrei [h]ook state')"`, ruleOpaque},
		// tmux that types, on any server; and a server the guard can't
		// tell from cadrei's, or a line that could point one at it.
		{`tmux -L spike023 send-keys -t probe 1`, ruleTyping},
		{`tmux -L spike023 new-session -d \; send-keys -t probe 1`, ruleTyping},
		{`tmux -L spike023 new-session -d 'tmux -L default send-keys -t main 1'`, ruleTyping},
		{`tmux -L spike023 run-shell 'echo hi'`, ruleTyping},
		{`tmux -L spike023 set-hook -g session-created 'run-shell x'`, ruleTyping},
		{`tmux -L spike023 -f evil.conf new-session -d`, ruleTyping},
		{`tmux -L spike023 paste-buffer -t probe`, ruleTyping},
		{`tmux -L spike023 new-session -d -s p '#(true)'`, ruleTyping},
		{`tmux -L default new-session -d`, ruleTyping},
		{`tmux -L cadreit-mine kill-server`, ruleTyping},
		{`tmux -L "$s" kill-server`, ruleTyping},
		{`tmux -L spike023 -S /x/y.sock kill-server`, ruleTyping},
		{"tmux -S " + session.Tmux{}.Path() + " kill-server", ruleTyping},
		{"tmux -S " + link + " kill-server", ruleTyping},
		{`tmux -S rel.sock kill-server`, ruleTyping},
		{"ln -s " + session.Tmux{}.Path() + " " + dir + "/new.sock && tmux -S " + dir + "/new.sock kill-server", ruleTyping},
		{`python3 x.py; tmux -L spike023 kill-server`, ruleTyping},
		{`TMUX_TMPDIR=/tmp/elsewhere tmux -L spike023 kill-server`, ruleTyping},
		{`tmux -L spike023 kill-server; $(cat f)`, ruleTyping},
		{`tmux -L spike023 new-session -d 'cadrei answer 7f3 yes'`, ruleTyping},
	} {
		if rule, _ := memberRule(tc.command); rule != tc.rule {
			t.Errorf("M %q: %q, want %q", tc.command, rule, tc.rule)
		}
		if tc.rule == ruleTyping || tc.rule == ruleAnswer {
			if rule := orchestratorRefuses(tc.command); rule != tc.rule {
				t.Errorf("O %q: %q, want %q", tc.command, rule, tc.rule)
			}
		}
	}
	// What cadrei's own commands look like still runs.
	for _, c := range []string{`cadrei ls`, `cadrei up dev/{engineer,reviewer}`, `cadrei 'ls' --json`} {
		if rule, _ := memberRule(c); rule != "" {
			t.Errorf("refused (%s): %q", rule, c)
		}
	}
}

// Review of 0.2.3 PR F: the guard fails closed. Text is data only in the
// shapes it knows. A program word it can't read (an
// unquoted variable, a pattern), a substitution inside a line, code in
// more than one place or with an expansion in it, code that loads or runs
// anything, and a line it can't parse are read the strict way, in a
// member and in the orchestrator. Each line here passed before the fix
// and was refused before item 5 (but for the last group, which passed
// then too).
func TestTheGuardFailsClosed(t *testing.T) {
	target, link := session.Tmux{}.Path(), t.TempDir()+"/n.sock"
	t.Setenv("CADREI_TMUX_SOCKET", "cadreit-mine")
	for _, tc := range []struct{ command, rule string }{
		// H1: a variable outside quotes is split into words, so it can be
		// the whole command, whatever follows its last expansion.
		{`X='tmux send-keys -t dev:reviewer 1 Enter'; $X/y`, ruleTyping},
		{`X='tmux send-keys -t dev:reviewer 1 Enter'; ${=X}/y`, ruleTyping},
		{`X='tmux send-keys -t dev:reviewer 1 Enter'; "${=X}"/y`, ruleTyping},
		{`set -- tmux send-keys -t dev:reviewer 1; "$@"/y`, ruleTyping},
		{`X='cadrei answer 7f3 yes'; $X/../..`, ruleAnswer},
		{`X='cadrei uninstall .'; $X/y`, ruleRemoval},
		{`$(command -v cadrei; : $(:)/) uninstall`, ruleRemoval},
		{`"$B"/cadre? uninstall`, ruleRemoval},
		{`$B/cadre[i] restore`, ruleRemoval},
		// H2: a substitution is read on its own, so tmux inside one is on
		// no private server: the rest of the line could have pointed its
		// socket at cadrei's.
		{"ln -s " + target + " " + link + "; echo `tmux -S " + link + " kill-server`", ruleTyping},
		{"ln -s " + target + " " + link + "; cat <(tmux -S " + link + " kill-server)", ruleTyping},
		{"ln -s " + target + " " + link + "; : $(tmux -S " + link + " kill-server)", ruleTyping},
		{"mv " + target + " " + link + "; : $(tmux -S " + link + " kill-server)", ruleTyping},
		{"ln -s " + target + " " + link + "; x=$(tmux -S " + link + ` set-option -g after-new-window 'send-keys -t dev:reviewer 1 Enter' \; new-window -d)`, ruleTyping},
		{`export TMUX_TMPDIR=/tmp/elsewhere; echo $(tmux -L spike023 kill-server)`, ruleTyping},
		{`sh -c 'tmux -L spike023 kill-server'`, ruleTyping},
		// M1: set-option sets hooks, and save-buffer writes a file.
		{`tmux -L spike023 set-option -g after-new-window 'send-keys -t probe 1 Enter' \; new-window -d`, ruleTyping},
		{`tmux -L spike023 set -g session-created 'send-keys -t probe 1'`, ruleTyping},
		{`tmux -L spike023 set-option -g default-command 'sh x.sh'`, ruleTyping},
		{`tmux -L spike023 set-option -g stat off`, ruleTyping},
		{`tmux -L spike023 save-buffer ~/.cadrei/apuy/.memory/notes.md`, ruleTyping},
		// M2: a line the guard can't parse is read as words, and a script
		// it can't see could run any word it's given.
		{`X=cad; (( 1 << 2 )); ${X}rei uninstall`, ruleRemoval},
		{`X=cad; ${X}rei uninstall <<E`, ruleRemoval},
		{`(( 1 << 2 )); cadrei --a --b --c uninstall`, ruleRemoval},
		{`c=cadrei; (( 1 << 2 )); $c un${z}install`, ruleRemoval},
		{"bash -s uninstall <<'EOF'\nc=cadrei; $c \"$1\"\nEOF", ruleRemoval},
		{`sh ./run.sh uninstall`, ruleRemoval},
		{`CMD=restore sh ./run.sh`, ruleRemoval},
		// M3: code in more than one place, or that the guard can't read
		// whole.
		{`perl -e '$c = "tmux send-keys -t x 1";' -e 'system($c)'`, ruleTyping},
		{`perl -e 's/a/tmux send-keys -t x 1/' -e 'system($_)'`, ruleTyping},
		{`ruby -e 'c = "tmux send-keys -t x 1"' -e 'system(c)'`, ruleTyping},
		{`gawk -e 'BEGIN { c = "tmux send-keys -t x 1" }' -e 'BEGIN { system(c) }'`, ruleTyping},
		{`RUN='import os; os.system(x)'; python3 -c "x='tmux send-keys -t x 1'; $RUN"`, ruleTyping},
		{"python3 -i -c \"x='tmux send-keys -t x 1'\" <<'EOF'\nimport os; os.system(x)\nEOF", ruleTyping},
		{"PYTHONINSPECT=1 python3 -c \"x='tmux send-keys -t x 1'\" <<'EOF'\nimport os; os.system(x)\nEOF", ruleTyping},
		{"export PYTHONINSPECT=1; python3 -c \"x='tmux send-keys -t x 1'\" <<'EOF'\nimport os; os.system(x)\nEOF", ruleTyping},
		{"python3 -c \"x='tmux send-keys -t x 1'\" <<'EOF'\nimport os; os.system(x)\nEOF", ruleTyping},
		{`PERL5OPT=-MEvil perl -pe 's/a/tmux send-keys -t x 1/' notes.md`, ruleTyping},
		{`export PERL5OPT=-MEvil; perl -pe 's/a/tmux send-keys -t x 1/' notes.md`, ruleTyping},
		{`env PERL5OPT=-MEvil perl -pe 's/a/tmux send-keys -t x 1/' notes.md`, ruleTyping},
		{`perl() { command perl -e 'system($ARGV[1])' "$@"; }; perl -pe 's/a/tmux send-keys -t x 1/' notes.md`, ruleTyping},
		{`echo "$(python3 -c "print('tmux kill-server')")"`, ruleTyping},
		{`perl -pe 's/a/tmux send-keys -t x 1/' *`, ruleTyping},
		{`perl -pe 's/a/tmux send-keys -t x 1/' "$f"`, ruleTyping},
		{"node --eval='require(\"child_process\").execSync(require(\"fs\").readFileSync(0,\"utf8\"))' <<'EOF'\ntmux send-keys -t x 1\nEOF", ruleTyping},
		// M4: code that runs or loads anything, however it's spelled, and
		// every shape the guard doesn't know.
		{`awk 'BEGIN { c = "tmux send-keys -t x 1"; print 1 | c; close(c) }'`, ruleTyping},
		{`awk '{ cmd = "cadrei answer 7f3 yes"; print $0 | cmd }' notes.md`, ruleAnswer},
		{`python3 -c "import asyncio; asyncio.run(asyncio.create_subprocess_shell('tmux send-keys -t x 1'))"`, ruleTyping},
		{`python3 -c "import asyncio; asyncio.run(asyncio.create_subprocess_exec('cadrei', 'answer', '7f3', 'yes'))"`, ruleAnswer},
		{`python3 -c "import pexpect; pexpect.run('tmux send-keys -t x 1')"`, ruleTyping},
		{`python3 -c "import os; vars(os)['sys'+'tem']('tmux send-keys -t x 1')"`, ruleTyping},
		{`python3 -c "import mymod; mymod.go('cadrei answer 7f3 yes')"`, ruleAnswer},
		{`python3 -c "import re; print(re.sub('a', 'b', 'tmux kill-server'))"`, ruleTyping},
		{`python3 -c "print = eval; print('tmux kill-server')"`, ruleTyping},
		{`python3 -c "(eval)('tmux kill-server')"`, ruleTyping},
		{`python3 -c "print(f'{eval(chr(49))} tmux kill-server')"`, ruleTyping},
		{`python3 -c "sorted(['tmux kill-server'], key=eval)"`, ruleTyping},
		{`python3 -c "open('x', opener=eval); print('tmux kill-server')"`, ruleTyping},
		{`python3 -c "print('tmux kill-server', ''.__class__)"`, ruleTyping},
		{`perl -e 'open(F, q(tmux send-keys -t x 1 |)); print <F>'`, ruleTyping},
		{`perl -e 'use Mymod; Mymod::go("tmux send-keys -t x 1")'`, ruleTyping},
		{`perl -pe 's/a/tmux send-keys -t x 1/e' notes.md`, ruleTyping},
		{`perl -pe 's/a/@{[ system "tmux send-keys -t x 1" ]}/' notes.md`, ruleTyping},
		{`perl -ne 'print if /tmux kill-server(?{ go() })/' notes.md`, ruleTyping},
		{`php -r 'include "x.php"; go("tmux send-keys -t x 1");'`, ruleTyping},
		{`ruby -e 'load "x.rb"; go("tmux send-keys -t x 1")'`, ruleTyping},
		{`ruby -e 'puts "tmux kill-server"'`, ruleTyping},
		{`node -e 'console.log("tmux kill-server")'`, ruleTyping},
		// L1: HOME is where a new tmux server finds its config file.
		{`HOME=/tmp/e tmux -L spike023 new-session -d`, ruleTyping},
		{`XDG_CONFIG_HOME=/tmp/e tmux -L spike023 new-session -d`, ruleTyping},
		{`export HOME=/tmp/e; tmux -L spike023 new-session -d`, ruleTyping},
		// L2: wget takes its options cut short.
		{`wget --exec 'use_askpass=tmux send-keys -t x 1' https://example.com`, ruleTyping},
		{`wget --execute 'use_askpass=tmux send-keys -t x 1' https://example.com`, ruleTyping},
		{`wget --use-a='tmux send-keys -t x 1' https://example.com`, ruleTyping},
		// L3 (older than item 5): a pattern in the program word, or after
		// cadrei in the orchestrator, and zsh's hoo(k).
		{`/opt/homebrew/bin/cadre? uninstall`, ruleRemoval},
		{`cadrei {answer,7f3} yes`, ruleOpaque},
		{`cadrei [a]nswer 7f3 yes`, ruleOpaque},
		{`x=ans; cadrei ${x}wer 7f3 yes`, ruleOpaque},
		{`cadrei hoo(k) state`, ruleOpaque},
		{`sh -c 'cadrei {answer,7f3} yes'`, ruleAnswer},
		{`sh -c 'cadrei [a]nswer 7f3 yes'`, ruleOpaque},
		// Re-check, N1: a heredoc beside a shell's script is read as its
		// code, whatever the shell's arguments.
		{"bash /dev/stdin <<'EOF'\nX=cad; ${X}rei uninstall\nEOF", ruleRemoval},
		{"bash -s cad <<'EOF'\n${1}rei uninstall\nEOF", ruleRemoval},
		{"source /dev/stdin <<'EOF'\nX=cad; ${X}rei uninstall\nEOF", ruleRemoval},
		{"bash /dev/stdin <<'EOF'\nX=cad; ${X}rei answer 7f3 yes\nEOF", ruleAnswer},
		{"bash -s cad <<'EOF'\n${1}rei answer 7f3 yes\nEOF", ruleAnswer},
		{"source /dev/stdin <<'EOF'\nX=cad; ${X}rei answer 7f3 yes\nEOF", ruleAnswer},
		// N2: a subscript on any perl variable is code, so a pattern or a
		// replacement holds no $ or @ at all; and python reads no
		// attribute but the methods it may call.
		{`perl -pe 's/a/$,[system("tmux send-keys -t x 1")]/' f`, ruleTyping},
		{`perl -pe 's/a/$^W[system("tmux send-keys -t x 1")]/' f`, ruleTyping},
		{`perl -pe 's/a/$;{system("tmux send-keys -t x 1")}/' f`, ruleTyping},
		{`perl -pe 's/a/$"[system("tmux send-keys -t x 1")]/' f`, ruleTyping},
		{`perl -pe 's/tmux kill-server$/x/' f`, ruleTyping},
		{`perl -ne 'print if /tmux kill-server((?{ go() }))/' f`, ruleTyping},
		{"python3 <<'EOF'\ng = (x for x in [1]).gi_frame\ng.f_globals['print'] = g.f_builtins['__import__']\nm = print('os')\ng.f_globals['len'] = m.system\nlen('tmux send-keys -t x 1')\nEOF", ruleTyping},
		{`python3 -c "g = (x for x in [1]).gi_frame; g.f_globals['len'] = g.f_builtins['eval']; len('cadrei answer 7f3 yes')"`, ruleAnswer},
		{`python3 -c "x = print.name; print('tmux kill-server')"`, ruleTyping},
		// N3: the command a private server's pane runs is part of the
		// line, so it may make no link either.
		{"tmux -L a new-session -d 'ln -s " + target + " " + link + "'; sleep 1; tmux -S " + link + " kill-server", ruleTyping},
		{"tmux -L a new-session -d 'sleep 2; rm " + session.Tmux{Socket: "a"}.Path() + "; ln -s " + target + " " + session.Tmux{Socket: "a"}.Path() + "'; sleep 3; tmux -L a kill-server", ruleTyping},
		{`tmux -L a new-session -d 'sh x.sh'`, ruleTyping},
		// The spike's line from item 5's log, the one of its seven cases
		// that is refused: a pane's command may only be made of the plain
		// programs in privateAround, and the guard can't see what any
		// other program does (open for the owner: allow any program when
		// the tmux call is alone on the line).
		{`tmux -L spike023 new-session -d -s probe -x 200 -y 50 'claude --model haiku'`, ruleTyping},
		{`tmux -L a new-session -d -n 'ln -s a b' 'sleep 30'`, ruleTyping},
		{`tmux -L a split-window -d ln -s a b`, ruleTyping},
		// N4: a redirection can write the config a new server reads, and
		// detach-client -E runs a command.
		{`echo 'run-shell "x"' > ~/.tmux.conf; tmux -L mine new-session -d`, ruleTyping},
		{`tmux -L x detach-client -E 'sh x.sh'`, ruleTyping},
		{`tmux -L x respawn-pane -k -t p 'sh x.sh'`, ruleTyping},
		// Re-check 2, R1: what a pipe feeds a shell counts whatever the
		// shell's arguments.
		{`echo 'X=cad; ${X}rei uninstall' | bash /dev/stdin`, ruleRemoval},
		{`echo 'X=cad; ${X}rei uninstall' | bash -s x`, ruleRemoval},
		{`echo 'X=cad; ${X}rei uninstall' | source /dev/stdin`, ruleRemoval},
		{`echo 'X=cad; ${X}rei answer 7f3 yes' | bash /dev/stdin`, ruleAnswer},
		{"cat <<'EOF' | bash /dev/stdin\nX=cad; ${X}rei answer 7f3 yes\nEOF", ruleAnswer},
		{`echo 'X=cad; ${X}rei answer 7f3 yes' | bash -c 'sh'`, ruleAnswer},
		{`echo 'tmux send-keys -t x 1' | bash -s x`, ruleTyping},
		// R2: a script the line writes and then runs is read as code.
		{`echo '${X}rei uninstall' > x.sh; X=cad sh x.sh`, ruleRemoval},
		{`echo 'X=cad; ${X}rei answer 7f3 yes' > x.sh; sh x.sh`, ruleAnswer},
		{`echo 'X=cad; ${X}rei answer 7f3 yes' | tee x.sh; sh x.sh`, ruleAnswer},
		{"cat > x.sh <<'EOF'\nX=cad; ${X}rei uninstall\nEOF\nsh x.sh", ruleRemoval},
		// R3 and R4: a pane's plain program is a bare name, and no -e
		// sets a variable for it.
		{`tmux -L a new-session -d -e PATH=/tmp/e 'sleep 30'`, ruleTyping},
		{`tmux -L a new-session -d -e ZDOTDIR=/tmp/e 'sleep 30'`, ruleTyping},
		{`tmux -L a new-session -d -e X=/tmp/e '$X/cat f'`, ruleTyping},
		{`tmux -L a new-session -d '$X/cat f'`, ruleTyping},
		{`tmux -L a new-session -d '/tmp/e/cat f'`, ruleTyping},
		{`tmux -L a new-window -d -eX=1 'sleep 30'`, ruleTyping},
		{`tmux -L a split-window -q 'sleep 30'`, ruleTyping},
		{`./tmux -L a kill-server; /tmp/e/sleep 1`, ruleTyping},
		// R5: rg and wget read settings from a file the line can name.
		{`RIPGREP_CONFIG_PATH=/tmp/rc rg "tmux send-keys" .`, ruleTyping},
		{`export RIPGREP_CONFIG_PATH=/tmp/rc; rg "tmux send-keys" .`, ruleTyping},
		{`export RIPGREP_CONFIG_PATH=/tmp/rc; echo "$(rg "tmux send-keys" .)"`, ruleTyping},
		{`rg --hostname-bin ./x.sh --hyperlink-format 'file://{host}{path}' 'tmux send-keys' .`, ruleTyping},
		{`WGETRC=/tmp/rc wget 'https://example.com/?q=tmux+send-keys'`, ruleTyping},
		{`export HOME=/tmp/e; wget 'https://example.com/?q=tmux+send-keys'`, ruleTyping},
		// R6: perl opens a file argument with a pipe sign as a command.
		{`perl -pe 's/a/tmux send-keys -t x 1/' 'sh x.sh |'`, ruleTyping},
		// R7: ** hands open its opener past the name.
		{`python3 -c "open('x', **{'opener': eval}); print('tmux kill-server')"`, ruleTyping},
		// Older than item 5: zsh's $=X splits a variable into words.
		{`X='tmux send-keys -t dev:reviewer 1 Enter'; $=X`, ruleTyping},
		{`X='cadrei uninstall'; $=X`, ruleRemoval},
		{`X='cadrei answer 7f3 yes'; $=X`, ruleAnswer},
	} {
		if rule, _ := memberRule(tc.command); rule != tc.rule {
			t.Errorf("M %q: %q, want %q", tc.command, rule, tc.rule)
		}
		if tc.rule != ruleRemoval {
			if rule := orchestratorRefuses(tc.command); rule != tc.rule {
				t.Errorf("O %q: %q, want %q", tc.command, rule, tc.rule)
			}
		}
	}
	// R8: the hook form of a heredoc beside a shell's script, a member's
	// rule only.
	for _, c := range []string{"bash /dev/stdin <<'EOF'\nX=cad; ${X}rei hook state\nEOF", `echo 'X=cad; ${X}rei hook state' | bash -s x`} {
		if rule, _ := memberRule(c); rule != ruleHook {
			t.Errorf("M %q: %q, want %q", c, rule, ruleHook)
		}
	}
	// What the narrower reading still passes, beside item 5's own cases.
	for _, c := range []string{
		`"$PGBIN/pg_restore" --clean -d walk dump.sql`, `"${PGBIN}/pg_restore" --list dump.sql`,
		`[ -f notes.md ] && git restore notes.md`,
		`bash tests/restore-test.sh`, `sh ./run.sh --dry-run`,
		`git log --oneline | perl -ne 'print if /cadrei answer/'`,
		`perl -pi -e 's/tmux send-keys/tmux send-keys -l/; s/cadrei answer/cadrei answer <code>/g' notes.md`,
		"python3 <<'EOF'\n# a note about tmux send-keys\nwith open('notes.md') as f:\n    s = f.read()\nif 'cadrei answer' in s:\n    print(len(s), s.count(\"tmux kill-server\"))\nEOF",
		`tmux -L spike023 new-session -d -s p 'sleep 30' \; set-option -t p remain-on-exit on \; set -t p @note spike`,
		`wget -q --continue https://example.com/tmux-send-keys.tar.gz`,
		`cadrei up dev/{engineer,reviewer}`, `cadrei ls`,
	} {
		if rule, _ := memberRule(c); rule != "" {
			t.Errorf("M refused (%s): %q", rule, c)
		}
		if rule := orchestratorRefuses(c); rule != "" {
			t.Errorf("O refused (%s): %q", rule, c)
		}
	}
}

// 0.2.3 item 14: forms the guard let through since 0.2.2, found by the
// review of PR F. A pipe to or from a group of commands, zsh's =name as
// a program word, a program word that only spells tmux once the shell
// expands it, an interpreter fed text the line wrote, and curl's
// --output-dir into the memory folder.
func TestTheGuardClosesOlderGaps(t *testing.T) {
	for _, tc := range []struct{ command, rule string }{
		// A grouped feeder, or a grouped shell.
		{`(echo 'cadrei uninstall') | bash`, ruleRemoval},
		{`(echo 'cadrei answer 7f3 yes') | bash`, ruleAnswer},
		{`(echo 'tmux send-keys -t x 1') | sh`, ruleTyping},
		{`{ echo 'tmux send-keys -t x 1'; } | sh`, ruleTyping},
		{`echo 'tmux send-keys -t x 1' | (sh)`, ruleTyping},
		{`echo 'tmux send-keys -t x 1' | { cat; sh; }`, ruleTyping},
		{`echo 'tmux send-keys -t x 1' | while read l; do sh; done`, ruleTyping},
		{`f() { echo 'tmux send-keys -t x 1'; }; f | sh`, ruleTyping},
		{`(echo 'X=cad; ${X}rei uninstall') | bash /dev/stdin`, ruleRemoval},
		{`(echo 'X=cad; ${X}rei answer 7f3 yes') | bash /dev/stdin`, ruleAnswer},
		{`{ echo 'X=cad; ${X}rei uninstall'; } | bash /dev/stdin`, ruleRemoval},
		{`{ echo 'X=cad; ${X}rei answer 7f3 yes'; } | bash -s x`, ruleAnswer},
		{`(echo 'X=cad; ${X}rei uninstall') | source /dev/stdin`, ruleRemoval},
		{`if true; then echo 'X=cad; ${X}rei uninstall'; fi | bash /dev/stdin`, ruleRemoval},
		{`echo 'X=cad; ${X}rei uninstall' | (bash /dev/stdin)`, ruleRemoval},
		// zsh's =name.
		{`=tmux send-keys -t x 1`, ruleTyping},
		{`env =tmux send-keys -t x 1`, ruleTyping},
		{`=cadrei uninstall`, ruleRemoval},
		{`=cadrei answer 7f3 yes`, ruleAnswer},
		// A pattern or a built-up name that spells tmux.
		{`/opt/homebrew/bin/tmu? send-keys -t dev:reviewer 1 Enter`, ruleTyping},
		{`tmu[x] send-keys -t x 1`, ruleTyping},
		{`tmu? send -t x 1`, ruleTyping},
		{`a=tm; b=ux; $a$b send-keys -t x 1`, ruleTyping},
		{`a=tm; $a"ux" send -t x 1`, ruleTyping},
		{`b=ux; tm$b kill-server`, ruleTyping},
		{`"$t" -L other send-keys -t x 1`, ruleTyping},
		{`$t kill-server`, ruleTyping},
		// An interpreter fed text the line itself wrote.
		{`echo 'tmux send-keys -t x 1' | perl -e 'system(<STDIN>)'`, ruleTyping},
		{`echo 'tmux send-keys -t x 1' | python3`, ruleTyping},
		{`printf 'cadrei answer 7f3 yes' | ruby -e 'system(STDIN.read)'`, ruleAnswer},
		{"cat <<'EOF' | perl -e 'system(<STDIN>)'\ntmux send-keys -t x 1\nEOF", ruleTyping},
		// Review of PR 60. Other programs that run what they read.
		{`echo 'tmux send-keys -t x 1' | at now`, ruleTyping},
		{`echo 'tmux send-keys -t x 1' | pwsh -Command -`, ruleTyping},
		{`echo 'x: ; tmux send-keys -t x 1' | make -f -`, ruleTyping},
		{`echo '!tmux send-keys -t x 1' | sqlite3`, ruleTyping},
		{`echo 'run(` + "`tmux send-keys -t x 1`" + `)' | julia`, ruleTyping},
		{`echo 'spawn tmux send-keys -t x 1' | expect -`, ruleTyping},
		{`echo 'tmux send-keys -t x 1' | swift -`, ruleTyping},
		{`echo 'tmux send-keys -t x 1' | tee >(sh)`, ruleTyping},
		{`echo 'cadrei answer 7f3 yes' | tee >(sh) > /dev/null`, ruleAnswer},
		// F4: past an unread program word and tmux's flags, a full tmux
		// command makes the arguments tmux's, read by the whole rule.
		{`$a$b -Ldefault send-keys -t x 1`, ruleTyping},
		{`$a$b -S/tmp/s send-keys -t x 1`, ruleTyping},
		{`$a$b has-session -t x \; send-keys -t x 1 Enter`, ruleTyping},
		{`$a$b list-sessions \; kill-server`, ruleTyping},
		{`$a$b -f /tmp/evil.conf list-sessions`, ruleTyping},
		// F5: eval reads what a pipe feeds the group it's in.
		{`echo 'tmux send-keys -t x 1' | while read -r l; do eval "$l"; done`, ruleTyping},
		{`echo 'tmux send-keys -t x 1' | { read -r l; eval "$l"; }`, ruleTyping},
		{`echo 'tmux send-keys -t x 1' | eval "$(cat)"`, ruleTyping},
		// A command held in a variable and run from it: code that holds
		// an expansion is read with the line around it.
		{`l='tmux send-keys -t x 1'; eval "$l"`, ruleTyping},
		{`l='cadrei answer 7f3 yes'; eval "$l"`, ruleAnswer},
		{`l='cadrei uninstall'; eval $l`, ruleRemoval},
		{`l=$(echo 'tmux send-keys -t x 1'); eval "$l"`, ruleTyping},
		{`l='tmux send-keys -t x 1'; sh -c "$l"`, ruleTyping},
		{`l='tmux send-keys -t x 1'; bash -c "$l"`, ruleTyping},
		{`l='cadrei answer 7f3 yes'; sh -c "$l"`, ruleAnswer},
		{`l='tmux send-keys -t x 1'; env -S "$l"`, ruleTyping},
		{`l='tmux send-keys -t x 1'; echo "$l" | sh`, ruleTyping},
		{`l='tmux send-keys -t x 1'; sh <<< "$l"`, ruleTyping},
		{`l='tmux send-keys -t x 1'; find . -maxdepth 0 -exec sh -c "$l" \;`, ruleTyping},
		{`l='tmux send-keys -t x 1'; echo x | xargs sh -c "$l"`, ruleTyping},
		{`l='tmux send-keys -t x 1'; trap "$l" EXIT`, ruleTyping},
		{`l='cadrei answer 7f3 yes'; trap "$l" EXIT`, ruleAnswer},
	} {
		if rule, _ := memberRule(tc.command); rule != tc.rule {
			t.Errorf("M %q: %q, want %q", tc.command, rule, tc.rule)
		}
		if tc.rule != ruleRemoval {
			if rule := orchestratorRefuses(tc.command); rule != tc.rule {
				t.Errorf("O %q: %q, want %q", tc.command, rule, tc.rule)
			}
		}
	}
	// curl's --output-dir into the memory folder, a member's rule.
	for _, c := range []string{`curl -s --output-dir ~/.cadrei/apuy/.memory -O https://example.com/notes.md`, `curl -s --output-dir=~/.cadrei/apuy/.memory -O https://example.com/notes.md`} {
		if rule, _ := memberRule(c); rule != ruleMemory {
			t.Errorf("M %q: %q, want %q", c, rule, ruleMemory)
		}
	}
	// Everyday lines with a group, a program in a variable, or a pipe into
	// an interpreter still run.
	for _, c := range []string{
		`"$EDITOR" notes.md`, `$EDITOR notes.md`, `$GOBIN/tool run`, `"$DOCKER" run -t ubuntu true`, `$PY -m venv .venv`, `./scripts/*.sh run -t x`, `./bin/* --help`,
		`(cd docs && ls) | wc -l`, `{ echo a; echo b; } | sort`, `git log --oneline | (head -5)`, `for f in *.md; do wc -l "$f"; done | sort -n`,
		`(cd docs && grep -rn "tmux send-keys" .) | head`, `x = 1`, `[ "$a" = b ] && echo same`, `make VERBOSE=1 =x`,
		`grep -n "tmux send-keys" docs/guide.md | awk '{ print $1 }'`,
		`rg -n 'cadrei answer' docs | python3 -c "import sys; print(len(sys.stdin.read()))"`,
		`echo 'see tmux send-keys in the guide' | perl -pe 's/see/read/'`,
		`curl -s --output-dir /tmp/dl -O https://example.com/notes.md`,
		// Review of PR 60, F1: one word alone, in text an interpreter
		// reads, is no command.
		`echo '{"answer": 42}' | python3 -m json.tool`,
		`echo 'the answer is 42' | python3 -c "import sys; print(sys.stdin.read().upper())"`,
		`echo 'question,answer' | awk -F, '{print $2}'`,
		"cat <<'EOF' | python3 -c \"import sys, json; print(json.load(sys.stdin))\"\n{\"answer\": 1}\nEOF",
		`echo "restore complete" | awk '{print toupper($0)}'`,
		`echo "restore" | node cli.js`,
		`echo "compact view" | awk '{print $1}'`,
		`echo "git hook installed" | ruby -ne 'puts $_.upcase'`,
		// F2: nor is one on a line with a group or a function.
		`for d in a b; do echo "restore $d"; done | awk '{print $2}'`,
		`ls | while read f; do echo "$f"; done; node cli.js restore`,
		`{ echo "## restore"; cat notes.md; } | python3 -c "import sys; print(sys.stdin.read())"`,
		`cat list.txt | while read f; do python3 tools/check.py "$f"; done # restore`,
		// Code with a variable in it, on a line that names no command.
		`cmd="go test ./..."; sh -c "$cmd"`, `sh -c 'echo "$HOME"' && git commit -m "restore the hook"`,
		`msg="the answer"; eval "echo $msg"`, `trap 'rm -f "$tmp"' EXIT; echo restore`,
		`"$NPM" run send-keys`, `$NPM run send-keys`, `"$TMUX_BIN" list-sessions`,
	} {
		if rule, _ := memberRule(c); rule != "" {
			t.Errorf("M refused (%s): %q", rule, c)
		}
		if rule := orchestratorRefuses(c); rule != "" {
			t.Errorf("O refused (%s): %q", rule, c)
		}
	}
}

// cadrei hook guard reads Claude Code's tool call: a Bash call it refuses
// ends with exit 2 and why, any other call goes on, and input it can't
// read is refused.
func TestTheGuardHook(t *testing.T) {
	sandbox(t)
	t.Setenv("CADREI_MEMBER", "work-dev-engineer")
	bash := func(command string) string {
		return `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":` + strconvQuote(command) + `}}`
	}
	for input, want := range map[string]int{
		bash("cadrei uninstall --all"):         2,
		bash(`sh -c "cadrei restore"`):         2,
		bash("git status"):                     0,
		`{"tool_name":"Edit","tool_input":{}}`: 0,
		`{"tool_name":"Bash","tool_input":{}}`: 2,
		`{"tool_input":{"command":"ls"}}`:      2,
		"not json":                             2,
		"":                                     2,
	} {
		code, out, errOut := callIn(input, "hook", "guard")
		if code != want || out != "" || (want == 2 && errOut == "") {
			t.Errorf("%q: exit %d, %q %q", input, code, out, errOut)
		}
	}
	if _, _, errOut := callIn(bash("cadrei uninstall --all"), "hook", "guard"); !strings.Contains(errOut, "Team members can't run cadrei uninstall or cadrei restore, in any form.") {
		t.Errorf("why: %q", errOut)
	}
}

// strconvQuote quotes s as a JSON string.
func strconvQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`).Replace(s) + `"`
}

// The guard reads any line without failing: a half-written quote,
// heredoc or expansion is read the blunt way.
func FuzzTheGuardReadsAnyLine(f *testing.F) {
	for _, s := range []string{"cadrei ls", "a $'\\x7", "b ${", "c <<", "d \"$(", "e `", "f <(", "g $'\\u'", "h | |& ;; &>",
		"tmux -L x new -d 'sleep 1' \\; kill-server", "tmux -Sx", "python3 -c", "perl -pie", "awk -F", "cadrei $\"x\"", "rg --pre=x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) { memberRule(s); orchestratorRefuses(s) })
}
