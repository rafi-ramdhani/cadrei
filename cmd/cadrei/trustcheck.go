//go:build !windows

package main

import (
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rafi-ramdhani/cadrei/internal/backup"
	"github.com/rafi-ramdhani/cadrei/internal/cadreis"
	"github.com/rafi-ramdhani/cadrei/internal/paths"
	"github.com/rafi-ramdhani/cadrei/internal/runtime"
	"github.com/rafi-ramdhani/cadrei/internal/session"
	"github.com/rafi-ramdhani/cadrei/internal/trust"
)

// Trust: the user's standing approval for the orchestrator to answer a
// member's routine question with no press of theirs. This file holds every
// check that stands between a request and that. Each is an allow list: a
// request passes only when cadrei recognizes all of it, and any miss, any
// error and any doubt means the user is asked, as with trust off.

// routineHeader is the header a member gives a question to say it's
// routine: a pick between ways to do its task, or a go-ahead for a step
// its task names. Exactly this word. A question without it may be the one
// that asks for the user's own yes, and only the member can say.
const routineHeader = "Routine"

// trustModes are the members' permission modes trust covers a question
// from, by the mode the hook recorded with the question. bypassPermissions,
// dontAsk, plan, no recorded mode and one cadrei doesn't know never are.
//
// auto is in the list by the user's decision. A yes to a question may
// count with a member's auto mode classifier and help one action it would
// have stopped go through. How much isn't measured on a live member yet.
// cadrei trust on says so before the typed word. Taking "auto" out of
// this list is the whole change back.
var trustModes = setOf("default", "acceptEdits", "auto")

// trustMark starts cadrei's note for a request trust covers, before any
// of the member's own text. The same words later in a note are the
// member's, and mean nothing.
const trustMark = "[trust covers this]"

// uncovered says why trust doesn't cover req, or "" when it does. It
// covers one thing: a question Claude Code's own hook recorded, one
// question with one pick, marked routine by its member, that cadrei holds
// whole and knows every part of, with nothing in it that looks like a
// credential, from a member in a mode trust covers.
func uncovered(req *session.Request) string {
	switch {
	case req == nil || req.Kind != session.ForQuestion:
		return "it isn't a question"
	case req.Source != session.FromHook:
		return "its record isn't from the hook"
	case req.Multi || len(req.Parts) > 0:
		return "it takes more than one pick, or holds more than one question"
	case req.Header != routineHeader:
		return "it isn't marked routine"
	case !req.Exact:
		return "cadrei doesn't hold it whole"
	case len(req.Options) == 0 || len(req.Options) > runtime.MaxOptions || len(req.Descriptions) != len(req.Options):
		return "its options aren't all recorded"
	case !trustModes[req.Mode]:
		return "its member's permission mode isn't one trust covers"
	}
	// The texts once more, as the record holds them: the hook checked what
	// it was given, and the record is a file.
	texts := []string{req.Question}
	if req.Question == "" || !runtime.ExactText(req.Question, runtime.SummaryLimit) {
		return "its question isn't shown exactly as written"
	}
	for i, label := range req.Options {
		if label == "" || !runtime.ExactText(label, runtime.OptionLimit) || !runtime.ExactText(req.Descriptions[i], runtime.SummaryLimit) {
			return "an option isn't shown exactly as written"
		}
		// The two the runtime adds are never a member's own.
		if questionExtra(label) {
			return "an option reads like one the runtime adds"
		}
		texts = append(texts, label, req.Descriptions[i])
	}
	if backup.LooksSecret([]byte(strings.Join(texts, "\n"))) {
		return "it holds what looks like a credential"
	}
	return ""
}

// The lines of a question's box that are Claude Code's own, as recorded
// live (testdata/answer/question-live.txt): its foot, and the two options
// it adds under the member's own.
const (
	questionFoot  = "Enter to select · ↑/↓ to navigate · Esc to cancel"
	extraType     = "Type something."
	extraChat     = "Chat about this"
	headerBox     = "☐"
	trustMaxBelow = 1 // rule lines that may sit under the foot
	// optionColumn is where an option's number is drawn: after the
	// pointer, or the two spaces in its place.
	optionColumn = 2
	// wrapsFrom is the shortest label that may wrap onto a second line:
	// none shorter does in a window of 80 columns or more, the narrowest
	// cadrei starts a member in.
	wrapsFrom = 60
)

// footRule is the one line a recorded screen shows under a question's
// foot: a rule, plain or with the session's name in it.
var footRule = regexp.MustCompile(`^─+(?: [A-Za-z0-9._-]{1,120} ─+)?$`)

// tight is text without its spaces and line breaks, which a screen's
// wrapping changes. Nothing else is dropped.
func tight(text string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' {
			return -1
		}
		return r
	}, text)
}

// routineBox reports whether screen shows req's question box, all of it
// and nothing else where a prompt is drawn. What it takes:
//
//   - The box is the last thing on the screen. Its foot line is the last
//     "Esc to cancel" line, it's exactly Claude Code's foot, and under it
//     there are only blank lines and at most one rule line. Anything else
//     there (another prompt, most of all) means no.
//   - Its options are exactly the recorded ones, in order, each with its
//     recorded description, then exactly the two Claude Code adds. No
//     more, no fewer.
//   - Above them, the recorded header and the recorded question, and
//     nothing else.
//
// A screen cadrei doesn't know is a no: the user is asked.
func routineBox(screen string, req *session.Request) bool {
	if req == nil || len(req.Options) == 0 || len(req.Descriptions) != len(req.Options) {
		return false
	}
	lines := strings.Split(strings.TrimRight(screen, " \n"), "\n")
	foot := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "Esc to cancel") {
			foot = i
			break
		}
	}
	// The foot starts where Claude Code draws it, at the left edge: a copy
	// of the box printed as a reply's text is indented.
	if foot < 0 || strings.TrimRight(lines[foot], " ") != questionFoot {
		return false
	}
	rules := 0
	for _, l := range lines[foot+1:] {
		switch t := strings.TrimSpace(l); {
		case t == "":
		case footRule.MatchString(t):
			rules++
		default:
			return false
		}
	}
	if rules > trustMaxBelow {
		return false
	}
	opts, box, ok := screenOptions(screen, false)
	if !ok || len(opts) != len(req.Options)+2 || takesMore(box, opts) {
		return false
	}
	for i, label := range req.Options {
		// The label, then its description, on the option's own line and
		// the lines under it, however the window wrapped them.
		o := opts[i]
		if o.digit != optionColumn {
			return false
		}
		// A label short enough to fit any window cadrei starts is on its
		// own line, exactly, so where the label ends and its description
		// starts is the record's. Only a long one may wrap.
		if utf8.RuneCountInString(label) < wrapsFrom && o.label != label {
			return false
		}
		if o.label == "" || !strings.HasPrefix(tight(label), tight(o.label)) {
			return false
		}
		if tight(o.label+strings.Join(o.under, "")) != tight(label+req.Descriptions[i]) {
			return false
		}
	}
	for i, want := range []string{extraType, extraChat} {
		if o := opts[len(req.Options)+i]; o.label != want || len(o.under) > 0 || o.digit != optionColumn {
			return false
		}
	}
	// The box: the header's line, then the question, and no other text.
	var text []string
	for _, l := range box {
		if strings.TrimSpace(l) != "" {
			text = append(text, strings.TrimRight(l, " "))
		}
	}
	// The header sits one column in, and the question at the left edge.
	if len(text) < 2 || text[0] != " "+headerBox+" "+req.Header {
		return false
	}
	for _, l := range text[1:] {
		if strings.HasPrefix(l, " ") {
			return false
		}
	}
	return tight(strings.Join(text[1:], "")) == tight(req.Question)
}

// thisProgram reports whether program, as the command names cadrei (its
// bare name, or a full path), is this same program: the allow vouches
// for the program that runs, not for a name. The bare name is looked up
// in the hook's own environment.
var thisProgram = func(program string) bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	if program == "cadrei" {
		found, err := exec.LookPath("cadrei")
		if err != nil {
			return false
		}
		program = found
	}
	return paths.Real(program) == paths.Real(self)
}

// trustRefusal says why an answer to w's request with choice can't go out
// under trust, or "" when it can. The guard runs it before it allows, and
// cadrei answer runs it again itself for an answer the guard allowed,
// since nobody pressed for that one. transcript is the transcript of the
// orchestrator's session, for its version; program is how the command
// named cadrei ("" for the answer itself, which is the program running).
func trustRefusal(rt runtime.Runtime, crew string, w *waitingOn, transcript, program, choice, screen string) string {
	n, err := strconv.Atoi(choice)
	switch {
	case !trust.InEffect(crew, trust.RoutineQuestions):
		return "trust isn't on"
	case !rt.Sessions().AllowKnown(transcript):
		return "this version of " + rt.Title() + " isn't one cadrei knows an allow is safe on"
	}
	if why := uncovered(w.req); why != "" {
		return why
	}
	switch {
	case err != nil || strconv.Itoa(n) != choice || n < 1 || n > len(w.req.Options):
		return "the choice isn't one of its own options"
	case program != "" && !thisProgram(program):
		return "the command's cadrei isn't this program"
	case !routineBox(screen, w.req):
		return "its question box isn't all the member's screen shows"
	}
	return ""
}

// stampAnswer notes on w's request, under its member's lock, that the
// guard allowed an answer with choice and no prompt. It reports whether
// the stamp is on.
func stampAnswer(build string, w *waitingOn, choice string, now time.Time) bool {
	on := false
	_, _, err := session.ChangeState(build, w.name, guardLockWait, func(st *session.State) *session.State {
		i := slices.IndexFunc(st.Requests(), func(r *session.Request) bool { return r.Code == w.req.Code })
		if i < 0 {
			return st
		}
		next := *st
		next.Open = slices.Clone(st.Open)
		stamped := *st.Open[i]
		stamped.Trusted = &session.Stamp{Choice: choice, At: now}
		next.Open[i] = &stamped
		on = true
		return &next
	})
	return on && err == nil
}

// clearStamp takes off w's request the stamp w was read with, and only
// that one: a stamp another allowed call left since is that call's, and
// stays for it. It's compared under the member's lock.
func clearStamp(build string, w *waitingOn) {
	read := w.req.Trusted
	if read == nil {
		return
	}
	session.ChangeState(build, w.name, guardLockWait, func(st *session.State) *session.State {
		i := slices.IndexFunc(st.Requests(), func(r *session.Request) bool { return r.Code == w.req.Code })
		if i < 0 || st.Open[i].Trusted == nil {
			return st
		}
		if now := st.Open[i].Trusted; now.Choice != read.Choice || !now.At.Equal(read.At) {
			return st
		}
		next := *st
		next.Open = slices.Clone(st.Open)
		plain := *st.Open[i]
		plain.Trusted = nil
		next.Open[i] = &plain
		return &next
	})
}

// guardAllows is the one place the guard allows anything: an answer to a
// routine question, in its strict form, after every check the ask needs
// has passed and every check for trust has too, and once its stamp is on.
// Anything else is false, and the guard asks.
func guardAllows(rt runtime.Runtime, r *cadreis.Resolved, call runtime.ShellCall, w *waitingOn, program, choice, screen string) bool {
	// Only the orchestrator's own call: a subagent of its doesn't carry
	// the skill's rules for answering, and is the part most exposed to
	// what it reads. Its call gets the ask.
	if r == nil || call.Subagent || trustRefusal(rt, r.Path, w, call.Transcript, program, choice, screen) != "" {
		return false
	}
	return stampAnswer(rt.BuildDir(r.Path), w, choice, time.Now())
}

// allowReason is cadrei's text for an allow: what was answered, built
// from the record only.
func allowReason(w *waitingOn, choice string) string {
	n, _ := strconv.Atoi(choice)
	return "Cadrei: trust is on, so this answers " + w.place() + " with \"" + choice + ". " + w.req.Options[n-1] + "\", with no press of the user's. It asks: " + w.req.Question
}

// trusted reports whether trust is in effect for w's crew and covers its
// request, so cadrei's note for it starts with trustMark.
func (w *waitingOn) trusted() bool {
	return w.home != "" && uncovered(w.req) == "" && trust.InEffect(w.home, trust.RoutineQuestions)
}

// described lists a question's options with their descriptions, as
// 1. a (what a does), 2. b.
func described(req *session.Request) string {
	var opts []string
	for i, o := range req.Options {
		text := strconv.Itoa(i+1) + ". " + o
		if i < len(req.Descriptions) && req.Descriptions[i] != "" {
			text += " (" + req.Descriptions[i] + ")"
		}
		opts = append(opts, text)
	}
	return strings.Join(opts, ", ")
}
