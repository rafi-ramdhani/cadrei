//go:build !windows

package main

import (
	"regexp"
	"strconv"
	"strings"
)

// removesCrews reports whether a command line may run cadrei's uninstall
// or restore. It reads the line as a shell does, into the commands it
// runs and their words, with quotes and backslashes read through
// (un"inst"all is uninstall). Case doesn't count, as a case-insensitive
// disk doesn't count it. Text that only goes to a program that never runs
// it (a heredoc to cat, grep's pattern, gh's or git commit's message) is
// passed over, and so is a word alone (restore in a file name). Text a
// shell, eval or another program could run is read too. A line it can't
// read whole is read the blunt way, as words: the command, with cadrei's
// program or anything that could hide it. A line that hands a shell a
// script the guard can't see is read for cadrei's program (or an
// expansion) followed by the command, and for the command among the words
// the script gets.
func removesCrews(command string) bool { return guardLine(removalRule, command, 0) }

// guardRule is one thing the guard looks for in a command line, as
// guardLine reads it.
type guardRule interface {
	// runs reports whether one command, its program at words[p] past any
	// wrapper, runs it; fed is whether what pipes into it mentions it.
	runs(c *shCommand, words []shWord, p int, fed bool, line *lineText) bool
	// calls reports whether code another program runs (an argument, a
	// heredoc) runs it.
	calls(text string) bool
	// mentions reports whether text that may become code (fed to a shell,
	// or behind a program that is an expansion) names it.
	mentions(text string) bool
	// blunt reads a line the guard can't read as commands.
	blunt(text string) bool
}

// unseenRule is a rule with a reading of its own for a line that hands a
// shell a script file the guard can't see. The others read that line the
// blunt way.
type unseenRule interface {
	unseen(text string) bool
}

// writeRule is a rule about what a command writes, which it checks even
// for a program that runs none of its arguments.
type writeRule interface {
	// outputs reports whether a command's output files, on line, are its
	// kind.
	outputs(files []shWord, line *lineText) bool
	// writes reports whether the command, its program at words[p], writes
	// there; fed is whether what pipes into it mentions it.
	writes(words []shWord, p int, fed bool, line *lineText) bool
}

// guardLine checks a command line, or a shell's code inside one, for rule.
func guardLine(rule guardRule, text string, depth int) bool {
	return guardFed(rule, text, depth, false, false)
}

// guardFed is guardLine for code that reads a pipe from outside it (the
// body of a >(...)): fed and said are what that pipe carries, as
// guardCommand takes them.
func guardFed(rule guardRule, text string, depth int, fed, said bool) bool {
	if depth > 16 {
		return true
	}
	line, ok := parseShell(text)
	if !ok {
		return rule.blunt(text)
	}
	for _, s := range line.subs {
		if guardLine(rule, s, depth+1) {
			return true
		}
	}
	whole := &lineText{rule: rule, text: text, depth: depth, shell: &line}
	// tee >(sh): the body reads what the line sends it, which the guard
	// can't follow there, so it's fed by whatever the line names.
	for _, s := range line.readers {
		if guardFed(rule, s, depth+1, whole.mentions(), whole.calls()) {
			return true
		}
	}
	// A pipe to or from a group ((...) | sh, { ...; } | sh, fi | sh,
	// ... | (sh)) or a function: the guard reads commands one pipeline at
	// a time and can't tell what such a pipe carries, so every command on
	// the line counts as fed by whatever the line names.
	if line.grouped || line.defines {
		fed, said = fed || whole.mentions(), said || whole.calls()
	}
	for _, pipe := range line.pipes {
		// fed: what pipes in has a word of what rule looks for, which is
		// enough for a shell. said: text the line itself wrote (echo's or
		// printf's words, a heredoc) names it as code would, the program
		// and then its command, which is what counts for an interpreter:
		// one word alone ("answer" in JSON) is no command.
		fed, said := fed, said
		for _, c := range pipe {
			if guardCommand(rule, c, fed, said, whole, depth) {
				return true
			}
			fed = feeds(rule, c, fed)
			for _, in := range c.input {
				said = said || rule.calls(in)
			}
			var words []string
			for _, w := range c.words {
				fed = fed || rule.mentions(w.text)
				// A word with an expansion could hold anything the line
				// names (l='...'; echo "$l" | sh).
				fed = fed || w.expands && whole.calls()
				words = append(words, w.text)
			}
			said = said || len(words) > 0 && says[wordName(c.words[0])] && rule.calls(strings.Join(words, " "))
		}
	}
	return false
}

// groupOpens and groupCloses are the words that start and end a group of
// commands.
var (
	groupOpens  = setOf("{", "if", "while", "until", "for", "case", "select")
	groupCloses = setOf("}", "fi", "done", "esac")
)

// says are the programs that write their own words out.
var says = setOf("echo", "printf")

// runsInput are the programs that can run what they read: the
// interpreters the guard reads code for, and the other languages.
var runsInput = setOf("ruby", "node", "php", "lua", "osascript", "tclsh", "rscript", "deno", "bun",
	"at", "batch", "pwsh", "powershell", "make", "gmake", "sqlite3", "julia", "expect", "swift")

// lineText is a whole line, read as words at most once, however many of
// its commands ask. depth is how far inside the command line it is: 0 for
// the line itself, more for a substitution or a shell's code in it, which
// the guard reads on its own, without the rest.
type lineText struct {
	rule                    guardRule
	text                    string
	depth                   int
	shell                   *shLine
	mention, unseenly       bool
	readMention, readUnseen bool
	call, readCall          bool
}

func (l *lineText) mentions() bool {
	if !l.readMention {
		l.mention, l.readMention = l.rule.mentions(l.text), true
	}
	return l.mention
}

// calls reports whether the line names, anywhere, what the rule looks
// for in code: the program and then its command, not one word alone.
func (l *lineText) calls() bool {
	if !l.readCall {
		l.call, l.readCall = l.rule.calls(l.text), true
	}
	return l.call
}

// unseen reads a line that hands a shell a script file the guard can't
// see.
func (l *lineText) unseen() bool {
	if !l.readUnseen {
		if u, ok := l.rule.(unseenRule); ok {
			l.unseenly = u.unseen(l.text)
		} else {
			l.unseenly = l.rule.blunt(l.text)
		}
		l.readUnseen = true
	}
	return l.unseenly
}

// shellState are the shell's own commands that change what a later
// command on the line gets or is: its environment, its options, an alias
// or a function, or a file's commands.
var shellState = setOf("export", "declare", "typeset", "local", "readonly", "set", "setopt", "unsetopt", "shopt", "source", ".", "eval",
	"alias", "unalias", "unset", "enable", "emulate", "autoload", "function", "functions", "trap", "hash",
	"for", "select", "read", "getopts", "mapfile", "readarray", "let")

// settled reports whether the guard read the whole command line, and
// nothing on it changes what a program on it gets from the shell: it is
// no substitution's or shell's code (whose line the guard can't see from
// there), and no command on it sets a variable, is one of shellState or
// a program that runs another (env, exec), or makes a function.
func (l *lineText) settled() bool {
	if l.depth > 0 || l.shell == nil || l.shell.defines {
		return false
	}
	for _, pipe := range l.shell.pipes {
		for _, c := range pipe {
			for _, w := range c.words {
				name := wordName(w)
				if assignment.MatchString(w.text) || shellState[name] || runsAnother[name] {
					return false
				}
				if !shKeywords[name] {
					break // the command's program: the rest are its arguments
				}
			}
		}
	}
	return true
}

// guardCommand checks one command of a pipeline for rule: fed is whether
// what pipes into it mentions it, line the whole line it's on.
func guardCommand(rule guardRule, c *shCommand, fed, said bool, line *lineText, depth int) bool {
	// Where its output goes, whatever the program.
	w, writing := rule.(writeRule)
	if writing && w.outputs(c.outputs, line) {
		return true
	}
	words := c.words
	for len(words) > 0 && assignment.MatchString(words[0].text) {
		words = words[1:]
	}
	// The program: past keywords and the programs that run another (env,
	// sudo, nohup and the like), with their options.
	p, wrapped := 0, false
	for p < len(words) {
		name := wordName(words[p])
		if shKeywords[name] {
			p++
			continue
		}
		if runsAnother[name] {
			p, wrapped = p+1, true
			for p < len(words) && (strings.HasPrefix(words[p].bare, "-") || assignment.MatchString(words[p].text) || guardDuration.MatchString(words[p].bare)) {
				// env's split string is the command it runs, with the
				// words after it: a shell's code, as eval's is.
				if code, ok := splitString(name, words[p:]); ok {
					return codeRuns(rule, code, line, depth)
				}
				// An option's value (env -u TMUX) is never the program.
				if takesValue(name, words[p].bare) {
					p++
				}
				p++
			}
			continue
		}
		break
	}
	if p == len(words) {
		return false
	}
	if wrapped && !shells[wordName(words[p])] {
		// sudo -u someone sh -c ...: the option's value isn't the program.
		for k := p + 1; k < len(words); k++ {
			if shells[wordName(words[k])] {
				p = k
				break
			}
		}
	}
	if writing && w.writes(words, p, fed, line) {
		return true
	}
	prog, name := words[p], wordName(words[p])
	// A program that is itself an expansion, such as $(printf 'cadrei
	// uninstall'), could be anything the line spells, and so could one the
	// shell expands as a pattern (cadre?). One whose last path part is
	// written out after a variable in double quotes ("$PGBIN/pg_restore")
	// is that program.
	unknown := nameExpands(prog) || namePattern(prog)
	if unknown && line.mentions() {
		return true
	}
	// rg and wget read settings that can name a program to run, from a
	// file their environment points at: they are data programs only as
	// the first word of a command on the line itself, on a line that
	// names none of those variables.
	settings := readsSettings[name] && (p != 0 || len(words) != len(c.words) || line.depth > 0 || settingsVars.MatchString(line.text))
	if inert(name, words[p+1:]) && !settings {
		return false
	}
	if rule.runs(c, words, p, fed, line) {
		return true
	}
	// Code in an argument or on stdin. An interpreter's own code that the
	// guard can read whole, and that can run or load nothing, is data for
	// the rules about what runs (a write is a write, run or not).
	code, stdinCode := -1, false
	if !writing && !unknown {
		code, stdinCode = plainCode(c, words, p, line)
	}
	for i, w := range words {
		if rule.calls(w.text) && !(code >= 0 && i == p+1+code) {
			return true
		}
	}
	for _, in := range c.input {
		if rule.calls(in) && !stdinCode {
			return true
		}
	}
	// An interpreter that is fed text the line itself wrote could run it
	// (echo '...' | perl -e 'system(<STDIN>)', echo '...' | python3),
	// unless its code is one of the plain shapes, which run nothing.
	if _, reads := interpreterOf(name); said && !writing && (reads || runsInput[name]) && code < 0 && !stdinCode {
		return true
	}
	// A shell that another program runs (find -exec, xargs, flock, ssh):
	// its -c code is a shell's.
	for k := p + 1; k < len(words); k++ {
		if shellPrograms[wordName(words[k])] && codeFlag(words[k+1:]) && shellRuns(rule, c, words[k+1:], fed, line, depth) {
			return true
		}
	}
	// watch runs its words as a shell command.
	watched := false
	for _, w := range words[:p] {
		watched = watched || wordName(w) == "watch"
	}
	switch {
	case watched:
		var code []string
		for _, w := range words[p:] {
			code = append(code, w.text)
		}
		return codeRuns(rule, strings.Join(code, " "), line, depth)
	case name == "eval" || name == "trap":
		// eval runs its words, and what it reads when a pipe feeds the
		// group it's in (... | while read l; do eval "$l"; done). trap
		// keeps its first word to run later.
		var code []string
		for _, w := range words[p+1:] {
			code = append(code, w.text)
		}
		return name == "eval" && fed || codeRuns(rule, strings.Join(code, " "), line, depth)
	case name == "source" || name == ".":
		return inputRuns(rule, c, line, depth) || len(words) > p+1 && (fed || unseenScript(rule, c, line))
	case shells[name] || unknown:
		return inputRuns(rule, c, line, depth) || shellRuns(rule, c, words[p+1:], fed, line, depth)
	}
	return false
}

// codeRuns reads code a shell will run (eval's words, -c code, a
// heredoc, env's split string, trap's command) as a line of its own.
// Code that holds an expansion is more than the guard can read there: a
// variable the line set could be the whole command (l='...'; eval "$l").
// Then the line around it is read for that code: if it names the program
// and then its command anywhere, the code counts.
func codeRuns(rule guardRule, code string, line *lineText, depth int) bool {
	return guardLine(rule, code, depth+1) || strings.ContainsAny(code, "$`") && line.calls()
}

// shellRuns checks what a shell runs: its -c code, a script file (which
// the guard can't see: unseenScript), or its stdin.
func shellRuns(rule guardRule, c *shCommand, args []shWord, fed bool, line *lineText, depth int) bool {
	// What a pipe feeds it, the guard can't read, so a mention there
	// counts, whatever the shell's arguments: bash -s and bash /dev/stdin
	// read their stdin as the script, and -c code can pass it on to a
	// shell.
	if fed {
		return true
	}
	code := false
	for _, a := range args {
		if strings.HasPrefix(a.bare, "-") || strings.HasPrefix(a.bare, "+") {
			if !strings.HasPrefix(a.bare, "--") && strings.Contains(a.bare[1:], "c") {
				code = true
			}
			continue
		}
		if code {
			return codeRuns(rule, a.text, line, depth)
		}
		return unseenScript(rule, c, line)
	}
	return c.fromFile && unseenScript(rule, c, line)
}

// inputRuns reads a shell's heredocs and here-strings as its code, as the
// shell reads them. Beside a script (bash /dev/stdin, bash -s, source
// /dev/stdin) they can be its code too, so they're read the same way
// whatever the shell's arguments.
func inputRuns(rule guardRule, c *shCommand, line *lineText, depth int) bool {
	for _, in := range c.input {
		if codeRuns(rule, in, line, depth) {
			return true
		}
	}
	return false
}

// unseenScript reads a command that hands a shell a script the guard
// can't see (sh run.sh, bash -s, source x, sh < file): the script could
// run any word the command gives it, so one that names what rule looks
// for counts, and so does the line, read as the rule reads such a line.
// The script could also be a file the line itself writes first (echo
// '...' > x.sh; sh x.sh), so what a command on the line sends to a file
// (its words and its heredocs, through a redirection or tee) is read as a
// shell's code too.
func unseenScript(rule guardRule, c *shCommand, line *lineText) bool {
	for _, w := range c.words {
		if rule.mentions(w.text) {
			return true
		}
	}
	if line.shell != nil && line.depth < 16 {
		for _, pipe := range line.shell.pipes {
			writes := false
			for _, o := range pipe {
				writes = writes || len(o.outputs) > 0 || len(o.words) > 0 && wordName(o.words[0]) == "tee"
			}
			for _, o := range pipe {
				if !writes || o == c {
					continue
				}
				for _, w := range o.words {
					if guardLine(rule, w.text, line.depth+1) {
						return true
					}
				}
				for _, in := range o.input {
					if guardLine(rule, in, line.depth+1) {
						return true
					}
				}
			}
		}
	}
	return line.unseen()
}

// codeFlag reports whether a shell's options, the words before its first
// other one, take code to run (-c, -lc).
func codeFlag(args []shWord) bool {
	for _, a := range args {
		if !strings.HasPrefix(a.bare, "-") && !strings.HasPrefix(a.bare, "+") {
			return false
		}
		if !strings.HasPrefix(a.bare, "--") && strings.Contains(a.bare[1:], "c") {
			return true
		}
	}
	return false
}

// feeds reports whether a command's stdin mentions what rule looks for:
// fed, from what pipes into it, or its heredocs.
func feeds(rule guardRule, c *shCommand, fed bool) bool {
	for _, in := range c.input {
		fed = fed || rule.mentions(in)
	}
	return fed
}

// cadreiRule looks for cadrei's program running one of subs.
type cadreiRule struct{ subs map[string]bool }

// The cadrei commands the guard looks for.
var (
	removalRule = cadreiRule{setOf("uninstall", "restore")}
	answerRule  = cadreiRule{setOf("answer")}
	compactRule = cadreiRule{setOf("compact")}
	// hookRule: cadrei hook, which Claude Code runs itself, never through
	// a member's shell. Run there, it could forge a member's record.
	hookRule = cadreiRule{setOf("hook")}
)

func (r cadreiRule) runs(c *shCommand, words []shWord, p int, fed bool, line *lineText) bool {
	if r.subs[wordName(words[p])] {
		return true
	}
	afterCadrei, afterEither := false, false
	for _, w := range words {
		// cadrei, or a word that could expand to it, then the command.
		if afterEither && (r.subs[strings.ToLower(w.bare)] || r.subs[strings.ToLower(w.text)]) {
			return true
		}
		// cadrei $x, where x could be the command.
		if afterCadrei && w.expands && line.mentions() {
			return true
		}
		cadrei := isCadrei(w)
		afterCadrei = afterCadrei || cadrei
		afterEither = afterEither || cadrei || nameExpands(w)
	}
	// xargs running cadrei, a shell, or a program it can't name, with
	// words from its stdin.
	if wordName(words[p]) == "xargs" {
		for _, a := range words[p+1:] {
			if isCadrei(a) || a.expands || shells[wordName(a)] {
				return c.fromFile || feeds(r, c, fed)
			}
		}
	}
	return false
}

// opaqueRule looks for cadrei's program run with a command the guard can't
// read: a variable or a substitution right after it (cadrei $x, cadrei
// $(cat f), cadrei `cat f`), a $"..." string, or a word the shell expands
// as a pattern (cadrei {hook,}, cadrei h?ok, cadrei [h]ook), whatever the
// line names elsewhere. In a member, that could be any command, cadrei
// hook or answer too.
type opaqueRule struct{}

func (opaqueRule) runs(c *shCommand, words []shWord, p int, fed bool, line *lineText) bool {
	for i := p; i+1 < len(words); i++ {
		if isCadrei(words[i]) && (words[i+1].expands || words[i+1].pattern) {
			return true
		}
	}
	return false
}

// opaqueText is cadrei followed by an expansion or a pattern, in code
// another program runs.
var opaqueText = regexp.MustCompile(`(?i)(^|[^a-z0-9_./-])(cadrei|cadre)["']?\s+["']?(\$[({a-z_0-9@*#?!"-]|` + "`" + `|[a-z0-9_-]*[{*?\[]|[a-z0-9_-]+\([^)])`)

func (opaqueRule) calls(text string) bool    { return opaqueText.MatchString(text) }
func (opaqueRule) mentions(text string) bool { return opaqueText.MatchString(text) }
func (opaqueRule) blunt(text string) bool    { return opaqueText.MatchString(text) }

var (
	programs = map[string]bool{"cadrei": true, "cadre": true}
	shells   = setOf("sh", "bash", "zsh", "dash", "ksh", "mksh", "yash", "fish", "csh", "tcsh", "busybox", "eval", "source", ".")
	// shellPrograms are the shells another program can run.
	shellPrograms = setOf("sh", "bash", "zsh", "dash", "ksh", "mksh", "yash", "fish", "csh", "tcsh")
	// runsAnother: programs that run the command after them.
	runsAnother = setOf("env", "command", "builtin", "exec", "nohup", "time", "nice", "sudo", "doas", "timeout", "stdbuf", "caffeinate", "setsid", "unbuffer", "watch", "chronic")
	// wrapperValues: the options of runsAnother's programs that take a
	// value, in macOS's and GNU's spellings.
	wrapperValues = map[string]map[string]bool{
		"env": setOf("-u", "--unset", "-C", "--chdir", "-P"),
		"sudo": setOf("-u", "--user", "-g", "--group", "-h", "--host", "-p", "--prompt", "-C", "--close-from", "-D", "--chdir",
			"-R", "--chroot", "-T", "--command-timeout", "-U", "--other-user", "-r", "--role", "-t", "--type"),
		"doas":       setOf("-u", "-C"),
		"timeout":    setOf("-s", "--signal", "-k", "--kill-after"),
		"nice":       setOf("-n", "--adjustment"),
		"stdbuf":     setOf("-i", "--input", "-o", "--output", "-e", "--error"),
		"caffeinate": setOf("-t", "-w"),
	}
	shKeywords = setOf("if", "then", "else", "elif", "fi", "do", "done", "while", "until", "for", "in", "case", "esac", "select", "function", "{", "}", "!", "[[", "]]")
	// inertPrograms never run their arguments or their stdin.
	inertPrograms = setOf("echo", "printf", "cat", "grep", "egrep", "fgrep", "ls", "head", "tail", "wc", "uniq", "cut", "tr", "diff", "cmp", "comm", "tee", "jq", "mkdir", "cp", "mv", "rm", "rmdir", "ln", "touch", "chmod", "stat", "test", "[", "true", "false", "pwd", "cd", "basename", "dirname", "realpath", "readlink", "which", "whoami", "date", "sleep", "shasum", "od", "hexdump", "column", "nl", "paste", "rev", "git", "gh",
		// A search's pattern and files, and what curl and wget send or
		// fetch, are data (but for the options inert checks).
		"rg", "curl", "wget")
	// gitInert: git commands that run nothing of the line's (hooks in
	// the repo aside, which are files).
	gitInert = setOf("add", "am", "apply", "blame", "branch", "checkout", "cherry-pick", "clone", "commit", "describe", "diff", "fetch", "grep", "init", "log", "ls-files", "merge", "mv", "notes", "pull", "push", "remote", "reset", "restore", "rev-parse", "revert", "rm", "shortlog", "show", "stash", "status", "switch", "tag", "worktree")
	// ghRuns: gh commands that can run a command of the line's.
	ghRuns = setOf("alias", "extension", "ext")

	assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)
	plainName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// readsSettings: the data programs that read settings which can name
	// a program, and settingsVars, where they find them.
	readsSettings = setOf("rg", "wget")
	settingsVars  = regexp.MustCompile(`RIPGREP_CONFIG_PATH|WGETRC|\bHOME\+?=`)
	guardDuration = regexp.MustCompile(`^[0-9.]+[smhd]?$`)
)

func setOf(words ...string) map[string]bool {
	m := map[string]bool{}
	for _, w := range words {
		m[w] = true
	}
	return m
}

// takesValue reports whether opt, an option of wrapper, takes the word
// after it as its value: -u NAME, or -iu NAME, where short options are
// grouped. -uNAME and --unset=NAME hold theirs.
func takesValue(wrapper, opt string) bool {
	values := wrapperValues[wrapper]
	switch {
	case values == nil || opt == "-" || opt == "--":
		return false
	case strings.HasPrefix(opt, "--"):
		return !strings.Contains(opt, "=") && values[opt]
	}
	for k := 1; k < len(opt); k++ {
		if values["-"+opt[k:k+1]] {
			return k == len(opt)-1
		}
	}
	return false
}

// splitString is the command env runs from its split string, args at an
// option of env's: the string (-S x, -Sx, --split-string x or
// --split-string=x) with the words after it, as env splits them.
func splitString(wrapper string, args []shWord) (string, bool) {
	if wrapper != "env" || len(args) == 0 {
		return "", false
	}
	opt, code, rest := args[0].text, "", args[1:]
	switch {
	case strings.HasPrefix(opt, "--split-string="):
		code = opt[len("--split-string="):]
	case opt == "--split-string":
		if len(rest) == 0 {
			return "", false
		}
		code, rest = rest[0].text, rest[1:]
	case strings.HasPrefix(opt, "--") || !strings.HasPrefix(opt, "-"):
		return "", false
	default:
		k := 1
		for ; k < len(opt) && opt[k] != 'S'; k++ {
			if wrapperValues["env"]["-"+opt[k:k+1]] {
				return "", false // -uS: S is -u's value
			}
		}
		switch {
		case k == len(opt):
			return "", false
		case k < len(opt)-1:
			code = opt[k+1:]
		case len(rest) == 0:
			return "", false
		default:
			code, rest = rest[0].text, rest[1:]
		}
	}
	for _, w := range rest {
		code += " " + w.text
	}
	return code, true
}

// inert reports whether a program runs none of its arguments: git only
// with no -c and a command from gitInert, gh with none of ghRuns, rg with
// no --pre (a program it runs on each file), wget with no command of its
// own (-e runs a .wgetrc line, which can name a program to run).
func inert(name string, args []shWord) bool {
	if !inertPrograms[name] {
		return false
	}
	switch name {
	case "rg":
		for _, a := range args {
			if opt, _, _ := strings.Cut(a.bare, "="); opt == "--pre" || opt == "--hostname-bin" {
				return false
			}
		}
	case "wget":
		for _, a := range args {
			b := a.bare
			if strings.HasPrefix(b, "-") && !strings.HasPrefix(b, "--") && strings.Contains(b, "e") {
				return false
			}
			// A long option, in full or cut short, as wget takes any start
			// of one that no other option shares.
			if opt, _, _ := strings.Cut(b, "="); len(opt) > 2 && strings.HasPrefix(opt, "--") {
				for _, runs := range []string{"--execute", "--use-askpass", "--config"} {
					if strings.HasPrefix(runs, opt) || strings.HasPrefix(opt, runs) {
						return false
					}
				}
			}
		}
	case "git":
		for i := 0; i < len(args); i++ {
			a := args[i].bare
			switch {
			case a == "-C":
				i++
			case a == "-c" || strings.HasPrefix(a, "--config-env") || strings.HasPrefix(a, "--exec-path"):
				return false
			case strings.HasPrefix(a, "-"):
			default:
				return gitInert[strings.ToLower(a)]
			}
		}
	case "gh":
		for _, a := range args {
			if ghRuns[strings.ToLower(a.bare)] {
				return false
			}
		}
	}
	return true
}

// nameExpands reports whether a word, as a program's name, could be
// anything its expansions spell: $c and ${x}rei could. "$PGBIN/pg_restore"
// couldn't: a variable in double quotes is part of one word, and the last
// path part is written out after it. Outside quotes the shell splits a
// variable into words ($X/y runs X's words), so that one is unknown, as is
// any other expansion ($(...), "$@", ${=x}), or a pattern beside it.
func nameExpands(w shWord) bool {
	if !w.expands {
		return false
	}
	return w.loose || w.pattern || !strings.Contains(w.text[w.tail:], "/")
}

// namePattern reports whether a program word's last path part holds a
// pattern the shell expands (cadre?, cadre[i], {cadrei,}): the guard
// can't know which program that names.
func namePattern(w shWord) bool {
	if !w.pattern || w.text == "[" {
		return false
	}
	return strings.ContainsAny(w.text[strings.LastIndex(w.text, "/")+1:], "{*?[")
}

// wordName is a word as a program's name: its last path part, in lower case.
func wordName(w shWord) string {
	b := strings.ToLower(w.bare)
	return b[strings.LastIndex(b, "/")+1:]
}

// isCadrei reports whether a word names cadrei's program (or cadre
// 0.1.x's), by any path.
func isCadrei(w shWord) bool {
	t := strings.ToLower(w.text)
	return programs[wordName(w)] || programs[t[strings.LastIndex(t, "/")+1:]]
}

// expansion is a shell expansion the guard can't know the value of.
var expansion = regexp.MustCompile(`\$\{[^}]*\}|\$\([^)]*\)|\$[a-z_][a-z0-9_]*|\$[0-9@*#?$!-]|` + "`[^`]*`")

// guardWord is a word of a command line, as far as the blunt reading
// reads one.
var (
	guardWord = regexp.MustCompile(`[a-z0-9_.\-/]+`)
	// guardSplit is a word, or a ; as tmux splits its commands by.
	guardSplit = regexp.MustCompile(`[a-z0-9_.\-/]+|;`)
)

// bluntWords are text's words, read the blunt way: lower case, quotes and
// backslashes taken out, and read again with each expansion taken out, as
// an empty one expands (unin${x}stall runs uninstall). Each is its last
// path part.
func bluntWords(text string) []string { return readWords(text, guardWord) }

// splitWords are bluntWords, with each ; a word of its own.
func splitWords(text string) []string { return readWords(text, guardSplit) }

func readWords(text string, word *regexp.Regexp) []string {
	text = strings.ToLower(text)
	text = strings.NewReplacer(`"`, "", `'`, "", `\`, "").Replace(text)
	text += "\n" + expansion.ReplaceAllString(text, "")
	words := word.FindAllString(text, -1)
	for i, w := range words {
		words[i] = w[strings.LastIndex(w, "/")+1:]
	}
	return words
}

// blunt is the blunt reading, for text the guard can't read as commands:
// one of the commands, with cadrei's program by any path, or with
// something that can hide the program's name: an expansion ($, a
// backtick), or another shell, eval, source or xargs.
func (r cadreiRule) blunt(text string) bool {
	hides := strings.ContainsAny(text, "$`")
	program, sub := false, false
	for _, w := range bluntWords(text) {
		switch {
		case programs[w]:
			program = true
		case r.subs[w]:
			sub = true
		case bluntHides[w]:
			hides = true
		}
	}
	return sub && (program || hides)
}

// bluntHides: words that can hide the program's name, to the blunt
// reading.
var bluntHides = setOf("sh", "bash", "zsh", "dash", "ksh", "fish", "eval", "source", "xargs", "exec", "env")

// unseen reads a line that hands a shell a script the guard can't see,
// for what the line itself runs: one of the commands after cadrei's
// program, by any path (calls), or right after an expansion that could be
// the program ($c uninstall, `which cadrei` restore). A word alone
// elsewhere on the line (a commit message's "restore", restore-test.sh,
// pg_restore) is no command. The words the script gets are unseenScript's.
func (r cadreiRule) unseen(text string) bool {
	if r.calls(text) {
		return true
	}
	for _, m := range hiddenProgram.FindAllStringSubmatch(strings.NewReplacer(`"`, "", `'`, "", `\`, "").Replace(text), -1) {
		if r.subs[strings.ToLower(m[1])] {
			return true
		}
	}
	return false
}

// hiddenProgram is an expansion, then the word after it.
var hiddenProgram = regexp.MustCompile(`(?:\$\{[^}]*\}|\$\([^)]*\)|\$[A-Za-z_][A-Za-z0-9_]*|\$[0-9@*#?$!-]|` + "`[^`]*`" + `)\s+([A-Za-z_-]+)`)

// mentions reports whether text has one of the commands as a word.
func (r cadreiRule) mentions(text string) bool {
	for _, w := range bluntWords(text) {
		if r.subs[w] {
			return true
		}
	}
	return false
}

// calls reports whether code another program runs (python's -c, a heredoc
// to node) has cadrei, then one of the commands within the next three
// words: "cadrei uninstall", or ["cadrei", "restore"].
func (r cadreiRule) calls(text string) bool {
	words := bluntWords(text)
	for i, w := range words {
		if !programs[w] {
			continue
		}
		for _, v := range words[i+1 : min(i+4, len(words))] {
			if r.subs[v] {
				return true
			}
		}
	}
	return false
}

// A command line, read as a shell reads it.
type (
	shWord struct {
		text    string // quotes and backslashes read through, expansions as written
		bare    string // the same, without its expansions
		quoted  bool   // part of it was quoted
		expands bool   // it has an expansion, whose value the guard can't know
		pattern bool   // it has an unquoted {, *, ? or [, or a ( right after it, which the shell can expand
		loose   bool   // one of its expansions can be more than part of one word: any but "$name", "${name}" or "$1" in double quotes
		tail    int    // where its last expansion ends in text
	}
	shCommand struct {
		words    []shWord
		input    []string // the heredocs and here-strings it reads
		literal  []bool   // for each input, whether the shell expands nothing in it
		fromFile bool     // it reads a file on stdin (<)
		outputs  []shWord // the files its output goes to (>, >>, &>)
	}
	shLine struct {
		pipes [][]*shCommand
		// subs are the command and process substitutions, which run
		// on their own.
		subs []string
		// defines: it makes a function (name() or the function keyword),
		// which can stand in for any program after it.
		defines bool
		// grouped: a pipe on it goes to or comes from a group of
		// commands, which the guard reads apart from the pipe.
		grouped bool
		// readers are the bodies of the >(...) on it, which read what
		// the line sends them.
		readers []string
	}
)

// parseShell reads a command line into its pipelines of commands. It
// reports false for one it can't read whole: an open quote, an unclosed
// $( or a redirection with nothing after it.
func parseShell(s string) (shLine, bool) {
	s = strings.ReplaceAll(s, "\\\n", "")
	type doc struct {
		cmd     *shCommand
		delim   string
		tabs    bool // <<- takes the tabs off each line
		literal bool // a quoted delimiter: no expansions in the body
	}
	var (
		line        shLine
		pipe        []*shCommand
		cmd         = &shCommand{}
		text, bare  []byte
		in, q, x, g bool   // in a word, quoted, expands, a pattern
		l, dq       bool   // a loose expansion in the word; inside double quotes now
		eq          bool   // the word starts with a bare =
		tail        int    // where the word's last expansion ends
		target      string // what the next word is for: a redirection's operator, or "" for an argument
		docs        []doc
		bad         bool
		addc        = func(c byte) { text, bare, in = append(text, c), append(bare, c), true }
		addq        = func(s string) { text, bare, in, q = append(text, s...), append(bare, s...), true, true }
		addx        = func(s string) { text, in, x, l = append(text, s...), true, true, true; tail = len(text) }
		// addv adds a variable by its name: inside double quotes it is
		// part of one word, whatever it holds.
		addv = func(s string) {
			text, in, x, l = append(text, s...), true, true, l || !dq
			tail = len(text)
		}
		sub          = func(s string) { line.subs = append(line.subs, s) }
		endWord      func()
		endCmd       func()
		endPipe      func()
		dollar       func(i int) int
		redirect     func(i int) int
		readBacktick func(i int) int
	)
	endWord = func() {
		if !in {
			return
		}
		// zsh reads =name as the full path of the program name: as a
		// program's name, the word is name.
		if eq && len(bare) > 1 && plainName.MatchString(string(bare[1:2])) {
			bare = bare[1:]
		}
		eq = false
		w := shWord{text: string(text), bare: string(bare), quoted: q, expands: x, pattern: g, loose: l, tail: tail}
		switch target {
		case "":
			line.defines = line.defines || len(cmd.words) == 0 && w.text == "function" && !q
			// A group that reads a pipe: ... | { cat; sh; }, ... | if.
			line.grouped = line.grouped || len(cmd.words) == 0 && len(pipe) > 0 && !q && groupOpens[w.text]
			cmd.words = append(cmd.words, w)
		case "<<<":
			cmd.input = append(cmd.input, w.text)
			cmd.literal = append(cmd.literal, !w.expands)
		case "<<", "<<-":
			docs = append(docs, doc{cmd, w.bare, target == "<<-", w.quoted})
		case "<":
			cmd.fromFile = true
		case ">":
			cmd.outputs = append(cmd.outputs, w)
		}
		text, bare, in, q, x, g, l, tail, target = nil, nil, false, false, false, false, false, 0, ""
	}
	endCmd = func() {
		endWord()
		if target != "" {
			bad = true
		}
		if len(cmd.words) > 0 || len(cmd.input) > 0 || cmd.fromFile || len(cmd.outputs) > 0 {
			pipe = append(pipe, cmd)
		}
		cmd = &shCommand{}
	}
	endPipe = func() {
		endCmd()
		if len(pipe) > 0 {
			line.pipes = append(line.pipes, pipe)
		}
		pipe = nil
	}
	// readBacktick reads `...` from i, the opening backtick, and returns
	// the index of the closing one.
	readBacktick = func(i int) int {
		for k := i + 1; k < len(s); k++ {
			switch s[k] {
			case '\\':
				k++
			case '`':
				sub(s[i+1 : k])
				addx(s[i : k+1])
				return k
			}
		}
		bad = true
		return len(s)
	}
	// dollar reads an expansion from i, its $, and returns the index of
	// its last byte.
	dollar = func(i int) int {
		if i+1 >= len(s) {
			addc('$')
			return i
		}
		switch c := s[i+1]; {
		case c == '(':
			body, end, ok := balanced(s, i+1)
			if !ok {
				bad = true
				return len(s)
			}
			sub(body)
			addx(s[i : end+1])
			return end
		case c == '{':
			end := strings.IndexByte(s[i:], '}')
			if end < 0 {
				bad = true
				return len(s)
			}
			// ${x:-$(cmd)} runs cmd.
			subs, ok := substitutions(s[i+2 : i+end])
			if !ok {
				bad = true
			}
			line.subs = append(line.subs, subs...)
			if plainName.MatchString(s[i+2 : i+end]) {
				addv(s[i : i+end+1])
			} else {
				addx(s[i : i+end+1])
			}
			return i + end
		case c == '\'':
			// $'...': a backslash in it can spell any letter (\x75 is u).
			// One the guard can't spell counts as unknown.
			for k := i + 2; k < len(s); k++ {
				switch s[k] {
				case '\\':
					k++
				case '\'':
					if body, ok := ansiC(s[i+2 : k]); ok {
						addq(body)
					} else {
						addx(s[i : k+1])
					}
					return k
				}
			}
			bad = true
			return len(s)
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			k := i + 1
			for k < len(s) && (s[k] == '_' || s[k] >= 'a' && s[k] <= 'z' || s[k] >= 'A' && s[k] <= 'Z' || s[k] >= '0' && s[k] <= '9') {
				k++
			}
			addv(s[i:k])
			return k - 1
		case c >= '0' && c <= '9':
			addv(s[i : i+2])
			return i + 1
		case strings.IndexByte("@*#?$!-", c) >= 0:
			addx(s[i : i+2])
			return i + 1
		case c == '"':
			// $"...": a string the shell may translate, so its words can't
			// be known. The quotes are read as a string after it.
			addx("$")
			return i
		case strings.IndexByte("=~^+", c) >= 0:
			// zsh's $=x, $~x, $^x and $+x: $=x splits x into words.
			addx(s[i : i+2])
			return i + 1
		}
		addc('$')
		return i
	}
	// redirect reads a redirection's operator from i and returns the
	// index of its last byte.
	redirect = func(i int) int {
		// An fd number before it (2>) isn't a word.
		if in && !q && !x && strings.Trim(string(text), "0123456789") == "" {
			text, bare, in = nil, nil, false
		}
		endWord()
		if target != "" {
			bad = true
		}
		rest := s[i:]
		if strings.HasPrefix(rest, "<(") || strings.HasPrefix(rest, ">(") {
			body, end, ok := balanced(s, i+1)
			if !ok {
				bad = true
				return len(s)
			}
			if rest[0] == '>' {
				line.readers = append(line.readers, body)
			} else {
				sub(body)
			}
			addx(s[i : end+1])
			return end
		}
		for _, op := range []string{"<<<", "<<-", "<<", "<>", "<&", "<", ">>", ">&", ">|", ">"} {
			if strings.HasPrefix(rest, op) {
				switch op {
				case "<<<", "<<-", "<<", "<":
					target = op
				default:
					target = ">"
				}
				return i + len(op) - 1
			}
		}
		return i
	}
	for i := 0; i < len(s) && !bad; i++ {
		switch c := s[i]; {
		case c == ' ' || c == '\t':
			endWord()
		case c == '\n':
			endPipe()
			for _, d := range docs {
				body, next := heredoc(s, i+1, d.delim, d.tabs)
				d.cmd.input = append(d.cmd.input, body)
				d.cmd.literal = append(d.cmd.literal, d.literal)
				if !d.literal {
					subs, ok := substitutions(body)
					if !ok {
						return line, false
					}
					line.subs = append(line.subs, subs...)
				}
				i = next - 1
			}
			docs = nil
		case c == '#' && !in:
			for i+1 < len(s) && s[i+1] != '\n' {
				i++
			}
		case c == '&' && i+1 < len(s) && s[i+1] == '>':
			i = redirect(i + 1)
		case c == '|' && (i+1 >= len(s) || s[i+1] != '|'):
			// A pipe from a group: after a ) (no command of its own
			// before the |), or after }, fi, done or esac.
			endWord()
			line.grouped = line.grouped || len(cmd.words) == 0 || groupCloses[cmd.words[0].text]
			endCmd()
			if i+1 < len(s) && s[i+1] == '&' {
				i++
			}
		case c == ';' || c == '&' || c == '|' || c == '(' || c == ')':
			// A ( right after a word: name() makes a function, and any
			// other (hoo(k) in zsh) is a pattern the shell expands.
			if c == '(' && in {
				if i+1 < len(s) && s[i+1] == ')' {
					line.defines = true
				} else {
					g = true
				}
			}
			// A ( right after a |: a group that reads the pipe.
			line.grouped = line.grouped || c == '(' && !in && len(cmd.words) == 0 && len(pipe) > 0
			endPipe()
		case c == '<' || c == '>':
			i = redirect(i)
		case c == '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return line, false
			}
			addq(s[i+1 : i+1+end])
			i += end + 1
		case c == '"':
			in, q, dq = true, true, true
			k := i + 1
			for ; k < len(s) && s[k] != '"'; k++ {
				switch s[k] {
				case '\\':
					if k+1 < len(s) && strings.IndexByte("$`\"\\", s[k+1]) >= 0 {
						k++
					}
					addc(s[k])
				case '$':
					k = dollar(k)
				case '`':
					k = readBacktick(k)
				default:
					addc(s[k])
				}
			}
			dq = false
			if k >= len(s) {
				return line, false
			}
			i = k
		case c == '\\':
			if i+1 < len(s) {
				i++
				addc(s[i])
			}
		case c == '$':
			i = dollar(i)
		case c == '`':
			i = readBacktick(i)
		default:
			g = g || strings.IndexByte("{*?[", c) >= 0
			eq = eq || c == '=' && !in
			addc(c)
		}
	}
	endPipe()
	if bad || len(docs) > 0 {
		return line, false
	}
	return line, true
}

// ansiC spells the body of a $'...' as the shell does: \x75, \165 and
// u are all u. It reports false for an escape it can't spell.
func ansiC(body string) (string, bool) {
	var out strings.Builder
	for k := 0; k < len(body); k++ {
		if body[k] != '\\' {
			out.WriteByte(body[k])
			continue
		}
		rest := body[k+1:]
		n, base := 0, 0
		switch {
		case rest == "":
			return "", false
		case rest[0] == 'x':
			rest, base = rest[1:], 16
			for n < 2 && n < len(rest) && strings.IndexByte("0123456789abcdefABCDEF", rest[n]) >= 0 {
				n++
			}
			k += 1
		case rest[0] == 'u' || rest[0] == 'U':
			rest, base = rest[1:], 16
			for n < 8 && n < len(rest) && strings.IndexByte("0123456789abcdefABCDEF", rest[n]) >= 0 {
				n++
			}
			k += 1
		case rest[0] >= '0' && rest[0] <= '7':
			base = 8
			for n < 3 && n < len(rest) && rest[n] >= '0' && rest[n] <= '7' {
				n++
			}
		case strings.IndexByte(`\'"?`, rest[0]) >= 0:
			out.WriteByte(rest[0])
			k++
			continue
		default:
			// \n, \t and the like: no letter of a word.
			out.WriteByte(' ')
			k++
			continue
		}
		v, err := strconv.ParseUint(rest[:n], base, 32)
		if n == 0 || err != nil {
			return "", false
		}
		out.WriteRune(rune(v))
		k += n
	}
	return out.String(), true
}

// balanced reads the parentheses opened at s[open], past quotes and
// heredocs inside (a body's "can't" opens no quote), and returns what's
// between them and the index of the closing one.
func balanced(s string, open int) (string, int, bool) {
	type doc struct {
		delim string
		tabs  bool
	}
	var docs []doc
	depth := 0
	for k := open; k < len(s); k++ {
		switch s[k] {
		case '<':
			if strings.HasPrefix(s[k:], "<<<") {
				k += 2
				continue
			}
			if !strings.HasPrefix(s[k:], "<<") {
				continue
			}
			j, d := k+2, doc{}
			if j < len(s) && s[j] == '-' {
				j, d.tabs = j+1, true
			}
			for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
				j++
			}
			start := j
			for j < len(s) && strings.IndexByte(" \t\n;|&()<>", s[j]) < 0 {
				j++
			}
			d.delim = strings.NewReplacer(`'`, "", `"`, "", `\`, "").Replace(s[start:j])
			docs = append(docs, d)
			k = j - 1
		case '\n':
			for _, d := range docs {
				_, next := heredoc(s, k+1, d.delim, d.tabs)
				k = next - 1
			}
			docs = nil
		case '\\':
			k++
		case '\'':
			end := strings.IndexByte(s[k+1:], '\'')
			if end < 0 {
				return "", 0, false
			}
			k += end + 1
		case '"':
			for k++; k < len(s) && s[k] != '"'; k++ {
				if s[k] == '\\' {
					k++
				}
			}
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[open+1 : k], k, true
			}
		}
	}
	return "", 0, false
}

// substitutions are the $(...) and `...` in text a shell expands, such as
// a heredoc's body with a bare delimiter.
func substitutions(text string) ([]string, bool) {
	var out []string
	for k := 0; k < len(text); k++ {
		switch {
		case text[k] == '\\':
			k++
		case strings.HasPrefix(text[k:], "$("):
			body, end, ok := balanced(text, k+1)
			if !ok {
				return nil, false
			}
			out = append(out, body)
			k = end
		case text[k] == '`':
			end := strings.IndexByte(text[k+1:], '`')
			if end < 0 {
				return nil, false
			}
			out = append(out, text[k+1:k+1+end])
			k += end + 1
		}
	}
	return out, true
}

// heredoc reads a heredoc's body from start, up to the line that is its
// delimiter, and returns it and where the line after that starts. A body
// with no such line runs to the end, as a shell runs it.
func heredoc(s string, start int, delim string, tabs bool) (string, int) {
	for k := start; k < len(s); {
		end := strings.IndexByte(s[k:], '\n')
		next := len(s)
		if end >= 0 {
			end += k
			next = end + 1
		} else {
			end = len(s)
		}
		l := s[k:end]
		if tabs {
			l = strings.TrimLeft(l, "\t")
		}
		if l == delim {
			return s[start:k], next
		}
		k = next
	}
	return s[start:], len(s)
}
