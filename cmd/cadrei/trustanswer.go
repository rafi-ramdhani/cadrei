//go:build !windows

package main

import (
	"strconv"
	"time"

	"github.com/rafi-ramdhani/cadrei/internal/cadreis"
	"github.com/rafi-ramdhani/cadrei/internal/runtime"
	"github.com/rafi-ramdhani/cadrei/internal/session"
	"github.com/rafi-ramdhani/cadrei/internal/trust"
)

// trustAnswer is one answer's part under trust, in cadrei answer. It
// trusts nothing the guard decided. It only reads trust.json: no answer
// ever writes it, so nothing here can turn trust back on.
//
// Two locks are used around an answer, the member's state lock and the
// count file's, and never both at once: each is taken and given up before
// the other is taken.
type trustAnswer struct {
	rt          runtime.Runtime
	crew, build string
	w           *waitingOn
	choice      string
	// covered: trust is in effect and covers the request, so the answer
	// is written to the trust log before its key, whoever gave it.
	covered bool
	// stamp is the guard's stamp on the request, as first read, of any
	// age: the guard allowed an answer with no prompt, so nobody pressed
	// for this one. An ask takes the stamp off, so only a request with no
	// stamp at all was answered by the user. A stale stamp never turns
	// into "the user pressed": it presses nothing and comes off.
	stamp *session.Stamp
	id    string // its log line, once written
}

// trustStep, when set, is called at each point of a covered answer
// ("logged", "key"): tests change things between an answer's steps there.
var trustStep func(point string)

func trustOf(rt runtime.Runtime, r *cadreis.Resolved, build string, w *waitingOn, choice string) *trustAnswer {
	ta := &trustAnswer{rt: rt, crew: r.Path, build: build, w: w, choice: choice}
	ta.covered = uncovered(w.req) == "" && trust.InEffect(r.Path, trust.RoutineQuestions)
	ta.stamp = w.req.Trusted
	return ta
}

func (ta *trustAnswer) byTrust() bool { return ta != nil && ta.stamp != nil }

func (ta *trustAnswer) logged() bool { return ta != nil && ta.covered }

func (ta *trustAnswer) step(point string) {
	if ta.logged() && trustStep != nil {
		trustStep(point)
	}
}

// by is who gives the answer, for the logs.
func (ta *trustAnswer) by() string {
	if ta.byTrust() {
		return session.AnswerByTrust
	}
	return session.AnswerByUser
}

// recheck runs every check for trust again, for an answer the guard
// allowed, and says why it can't go out, or "". A failed check is written
// down as not pressed while trust covers the request.
func (ta *trustAnswer) recheck(screen string) string {
	if !ta.byTrust() {
		return ""
	}
	why, short := "", "a check failed"
	if !ta.stamp.Fresh(time.Now()) {
		// Too long ago to go by (a slow hook, a machine that slept, an
		// allowed call that never ran). Nobody pressed, so nothing is
		// pressed. The stamp comes off below, so the same command run
		// again goes to the guard anew, or is the user's own.
		why, short = "cadrei's go-ahead for it is too old", "its go-ahead was too old"
	} else if ta.stamp.Choice != ta.choice {
		why, short = "the guard allowed another choice", "another choice was allowed"
	} else if why = trustRefusal(ta.rt, ta.crew, ta.w, ta.rt.Sessions().OwnTranscript(ta.crew), "", ta.choice, screen); why != "" && !routineBox(screen, ta.w.req) {
		short = "the screen changed"
	}
	if why == "" {
		return ""
	}
	// Only a stale stamp comes off here. A fresh one stays, though this
	// answer failed: it may be another allowed call's (two calls for one
	// code, both guards run first), and with it gone that call would find
	// no stamp and go out as the user's, unchecked. Left on, that call
	// runs every check itself. It comes off when the guard next speaks
	// about this code, or here once it's stale.
	if !ta.stamp.Fresh(time.Now()) {
		clearStamp(ta.build, ta.w)
	}
	if ta.covered {
		ta.write(trust.NotPressed(short))
	}
	return why
}

// late reports what the mark found on the request under the member's
// lock, for an answer that began with no stamp: a stamp that showed up
// since means the guard allowed an answer in the meantime, and this one
// can't tell whose it is. Nothing is pressed for it.
func (ta *trustAnswer) late(m *answerMark) bool {
	return ta != nil && ta.stamp == nil && m.took != nil
}

// begin runs once the answering mark is on, right before the key. For an
// answer the guard allowed, the stamp must have been on the request under
// the member's lock, with this choice. For a covered one, the log line is
// written first (no line, no key), then the member's screen is read once
// more. It says why no key is pressed, or "".
func (ta *trustAnswer) begin(t session.Tmux, m *answerMark) string {
	if ta == nil {
		return ""
	}
	w := ta.w
	inEffect := trust.InEffect(ta.crew, trust.RoutineQuestions)
	if ta.late(m) {
		return "Cadrei's guard allowed an answer to that question while this one was starting, so I didn't press anything. Run the same command again."
	}
	if ta.byTrust() {
		switch {
		case m.took == nil || m.took.Choice != ta.choice || !m.took.Fresh(time.Now()):
			if ta.covered && inEffect {
				ta.write(trust.NotPressed("its go-ahead was gone"))
			}
			return "Cadrei's go-ahead for that answer was gone when I came to press it, and nobody pressed for it, so I didn't press anything. Run the same command again."
		case !inEffect:
			return "Trust was turned off before I pressed, and nobody pressed for that answer, so I didn't press anything. Run the same command again, and cadrei asks the user."
		}
	}
	if !ta.covered {
		return ""
	}
	if !inEffect {
		// Turned off since the first look: the user's own answer goes on,
		// as with trust off.
		ta.covered = false
		return ""
	}
	if err := ta.write(trust.Pending); err != nil {
		return "I couldn't write this answer to the trust log (" + err.Error() + "), so I didn't press anything."
	}
	ta.step("logged")
	screen := t.Screen(w.session, w.window)
	_, why := keyFor(screen, w, ta.choice)
	if why == "" && ta.byTrust() && (!routineBox(screen, w.req) || !trust.InEffect(ta.crew, trust.RoutineQuestions)) {
		why = "changed"
	}
	if why != "" {
		ta.end(trust.NotPressed("the screen changed"), false)
		return "The " + w.role + "'s screen changed before I pressed, so I didn't press anything. Run " + cmd("cadrei answer") + " to see what's waiting now."
	}
	return ""
}

// write appends the answer's line to the trust log, with how it ended so
// far.
func (ta *trustAnswer) write(ended string) error {
	w := ta.w
	n, _ := strconv.Atoi(ta.choice)
	l := trust.Line{ID: trust.NewID(), T: time.Now().UTC().Truncate(time.Second), Member: w.name, Mode: w.req.Mode, Code: w.req.Code,
		By: ta.by(), Question: w.req.Question, Pick: n, Ended: ended}
	for i, o := range w.req.Options {
		opt := trust.Option{Label: o}
		if i < len(w.req.Descriptions) {
			opt.Description = w.req.Descriptions[i]
		}
		l.Options = append(l.Options, opt)
	}
	if err := trust.Append(ta.crew, ta.build, l); err != nil {
		return err
	}
	ta.id = l.ID
	return nil
}

// end writes how the answer ended into its line. With pressed, an answer
// the guard allowed counts as one pressed under trust.
func (ta *trustAnswer) end(ended string, pressed bool) {
	if ta == nil || ta.id == "" {
		return
	}
	trust.End(ta.crew, ta.build, ta.id, ended, pressed && ta.byTrust())
	ta.id = ""
}
