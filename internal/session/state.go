package session

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rafi-ramdhani/cadrei/internal/fsx"
	"github.com/rafi-ramdhani/cadrei/internal/paths"
	"github.com/rafi-ramdhani/cadrei/internal/runtime"
)

// What a running member is doing, as its hooks report it: cadrei learns it
// from the runtime's hook events, never by reading the member's screen.
const (
	Starting = "starting" // its window runs, and no hook has written yet
	Working  = "working"
	Waiting  = "waiting" // on the user: an approval or a question in its window
	Idle     = "idle"
	Unknown  = "unknown" // no state to go by
	// SafeguardStopped: the runtime's safeguards stopped its last reply,
	// so it won't answer (read from its transcript, not from a hook).
	SafeguardStopped = "stopped_by_safeguards"
)

// What waiting is for.
const (
	ForApproval = "approval"
	ForQuestion = "question"
	// ForPrompt: a prompt cadrei read off the member's screen, when no
	// hook said what it asks (the catch-all).
	ForPrompt = "prompt"
	// ForStart: a screen the runtime shows before its prompt (a folder's
	// trust, a login), read off the member's screen while it starts: no
	// hook runs until those screens are behind it.
	ForStart = "start"
	// ForSafeguard: the runtime's safeguards stopped its last reply, so it
	// won't answer until it starts again on another model, on its chat, or
	// starts fresh (SafeguardOptions). Read from its transcript.
	ForSafeguard = "safeguard"
	// ForGuard: cadrei's guard refused one of the member's commands, so it
	// didn't run. The member went on, or stopped to say so: its record
	// stays for the user to answer (Held).
	ForGuard = "guard"
	// ForDenied: the runtime's auto mode denied one of the member's tool
	// calls, so it didn't run. Held, as a guard's refusal is.
	ForDenied = "denied"
)

// How long a held request and an allowance last. A refused or denied call
// is over when its record opens, so nothing in the member's own session
// ends the record: the user's answer does, or the member's next start,
// or HeldFor. A yes that allows a refused command once lasts AllowedFor.
const (
	HeldFor    = 30 * time.Minute
	AllowedFor = 10 * time.Minute
)

// Held reports whether r is about a call that's already over (a guard's
// refusal or an auto-mode denial): no prompt shows for it, the member
// doesn't wait on it, and only the user's answer, the member's next start
// or HeldFor ends it.
func Held(r *Request) bool { return r.Kind == ForGuard || r.Kind == ForDenied }

// SafeguardOptions are what a safeguard stop's request offers, in order.
var SafeguardOptions = []string{"Start it again on another model", "Start it fresh"}

// Where a request's record came from.
const (
	FromHook       = "hook"       // the runtime's hook input
	FromScreen     = "screen"     // the member's screen
	FromTranscript = "transcript" // the member's transcript
)

// Limits on what a state holds: a member rarely has more than one prompt
// open, so the oldest go first past these.
const (
	MaxRequests = 8
	maxCalls    = 32
)

// State is a member's state file, <build>/state/<member name>.json.
type State struct {
	State      string    `json:"state"`
	Since      time.Time `json:"since"`
	Session    string    `json:"session,omitempty"`     // the conversation it is about
	WaitingFor string    `json:"waiting_for,omitempty"` // approval, question or prompt
	Error      bool      `json:"error,omitempty"`       // idle because the last turn hit an error
	Transcript string    `json:"transcript,omitempty"`  // the conversation's transcript, for its last activity
	PromptAt   time.Time `json:"prompt_at,omitempty"`   // when the last prompt arrived
	EndedAt    time.Time `json:"ended_at,omitempty"`    // when a turn last ended (Stop or StopFailure)
	// Open is what it waits on the user for, oldest first, while it
	// waits: each prompt its own request, with its own code.
	Open []*Request `json:"requests,omitempty"`
	// Calls are its tool calls that started and haven't ended, so a
	// permission request, which names no call, is matched to its own.
	Calls []Call `json:"calls,omitempty"`
	// Legacy is the one request a 0.2.2 state file held. ReadState moves
	// it into Open.
	Legacy *Request `json:"request,omitempty"`
	// Allowed are refused commands the user allowed once by their codes:
	// the guard lets each one by once, until it's Until.
	Allowed []Allowance `json:"allowed,omitempty"`
}

// Allowance is a refused command the user allowed once by its code: Key is
// the command's digest (CommandKey).
type Allowance struct {
	Code  string    `json:"code"`
	Key   string    `json:"key"`
	Until time.Time `json:"until"`
}

// CommandKey is the digest a guard's refusal and its allowance go by: of
// the exact command, as the member's runtime passed it, and the folder it
// ran in, so a yes for one folder lets nothing by in another. The folder
// goes by where it really is, as the ask shows it, when it's taken and
// when it's used: a link pointed elsewhere after the yes isn't the same
// folder.
func CommandKey(dir, command string) string {
	if dir != "" {
		dir = paths.Real(dir)
	}
	sum := sha256.Sum256([]byte(dir + "\x00" + command))
	return hex.EncodeToString(sum[:])
}

// Call is a tool call that started: the runtime's id for it, the tool and
// a digest of what the tool got, never the input itself.
type Call struct {
	ID   string `json:"id"`
	Tool string `json:"tool,omitempty"`
	Key  string `json:"key,omitempty"`
}

// Request is what a waiting member asks the user, as the runtime recorded
// it, with the code cadrei gave it: an answer names the code, so it never
// lands on a request that changed.
type Request struct {
	Code string `json:"code"`
	Kind string `json:"kind"` // ForApproval, ForQuestion, ForPrompt, ForStart, ForSafeguard, ForGuard or ForDenied
	// At is when the safeguard stop it's for happened, or when the call it's
	// for was refused or denied.
	At time.Time `json:"at,omitempty"`
	// Tool is the tool it's for; for a start-up screen, what the screen
	// asks (one of the runtime's Start kinds).
	Tool     string   `json:"tool,omitempty"`
	Summary  string   `json:"summary,omitempty"`
	Question string   `json:"question,omitempty"` // a question's text, or a screen prompt's box
	Options  []string `json:"options,omitempty"`
	Multi    bool     `json:"multi,omitempty"` // only its window can answer it
	// Parts are each of a question's questions, when it holds several or
	// takes more than one pick (Question and Options are the first's).
	Parts []Part `json:"parts,omitempty"`
	// Call is the id of the tool call it belongs to, when cadrei knows it:
	// that call's end ends the request.
	Call string `json:"call,omitempty"`
	// Maybe are the open calls it may belong to, when cadrei couldn't tell
	// which: it's theirs once all but one of them end.
	Maybe  []string `json:"maybe,omitempty"`
	Source string   `json:"source,omitempty"` // FromHook or FromScreen
	// For a held request: why the call didn't run (the guard's reason, or
	// auto mode's own words), and the folder the member ran it in. For a
	// guard's refusal, also the rule that refused it, and the command's
	// digest (CommandKey).
	Reason string `json:"reason,omitempty"`
	Dir    string `json:"dir,omitempty"`
	Rule   string `json:"rule,omitempty"`
	Key    string `json:"key,omitempty"`
	// Altered: what it would run held characters Summary shows otherwise
	// (runtime.Altered), so Summary isn't the command itself.
	Altered bool `json:"altered,omitempty"`
	// Answering is when an answer by its code began: its key is pressed
	// right after, so the tool's end may come before the answer drops it.
	// AnsweringBy is who gave that answer (AnswerByTrust or AnswerByUser).
	Answering   time.Time `json:"answering,omitempty"`
	AnsweringBy string    `json:"answering_by,omitempty"`
	// For a question the hook recorded: its header, each option's
	// description (one for each of Options), the member's permission mode
	// when it asked, and whether cadrei holds it whole and knows every
	// part of it (runtime.Request.Exact).
	Header       string   `json:"header,omitempty"`
	Descriptions []string `json:"descriptions,omitempty"`
	Mode         string   `json:"mode,omitempty"`
	Exact        bool     `json:"exact,omitempty"`
	// Trusted is the guard's stamp on an answer it allowed with no prompt,
	// while the user has trust on: the choice it allowed, and when. The
	// answer uses it up, and an ask for the same code clears it. It only
	// says who answered: the answer runs every check again itself.
	Trusted *Stamp `json:"trusted,omitempty"`
	// full is Summary whole, when the hook had to cut it: ChangeState
	// keeps it in its own file (FullPath), out of the state file every
	// hook reads.
	full string
}

// Part is one question of a request that holds several, or takes more
// than one pick.
type Part struct {
	Question string   `json:"question"`
	Options  []string `json:"options"`
	Multi    bool     `json:"multi,omitempty"` // it takes one or more picks
}

// Stamp is the guard's note on a request that it allowed one answer to it
// with no prompt.
type Stamp struct {
	Choice string    `json:"choice"`
	At     time.Time `json:"at"`
}

// StampFor is how long a stamp counts: the answer the guard allowed runs
// right after it.
const StampFor = 10 * time.Second

// Fresh reports whether s is a stamp that still counts at now.
func (s *Stamp) Fresh(now time.Time) bool {
	return s != nil && !s.At.IsZero() && !now.Before(s.At) && now.Sub(s.At) < StampFor
}

// Who gave an answer by code, for the prompt log.
const (
	AnswerByTrust = "trust"
	AnswerByUser  = "user"
)

// answeringFor is how long an answer by code's mark counts: the answer
// takes seconds, and a mark left by one that died must not count later.
const answeringFor = 30 * time.Second

// ByCode reports whether r is being answered by its code at now.
func (r *Request) ByCode(now time.Time) bool {
	return !r.Answering.IsZero() && now.Sub(r.Answering) < answeringFor
}

// Requests are the state's open requests, oldest first.
func (s *State) Requests() []*Request {
	if s == nil {
		return nil
	}
	return s.Open
}

// Current is the oldest open request the member waits on (not Held), or
// nil.
func (s *State) Current() *Request {
	if live := s.Live(); len(live) > 0 {
		return live[0]
	}
	return nil
}

// Live are the open requests the member waits on: all but the Held ones.
func (s *State) Live() []*Request {
	if s == nil {
		return nil
	}
	var out []*Request
	for _, r := range s.Open {
		if !Held(r) {
			out = append(out, r)
		}
	}
	return out
}

// HeldOnes are the open Held requests, oldest first.
func (s *State) HeldOnes() []*Request {
	if s == nil {
		return nil
	}
	var out []*Request
	for _, r := range s.Open {
		if Held(r) {
			out = append(out, r)
		}
	}
	return out
}

// expire drops the held requests and allowances whose time is up at now.
func (s *State) expire(now time.Time) {
	s.Open = slices.DeleteFunc(s.Open, func(r *Request) bool { return Held(r) && now.Sub(r.At) >= HeldFor })
	s.Allowed = slices.DeleteFunc(s.Allowed, func(a Allowance) bool { return !now.Before(a.Until) })
	if len(s.Allowed) == 0 {
		s.Allowed = nil
	}
}

// Expired is s as of now: without the held requests and allowances whose
// time is up. It returns s itself when none is.
func Expired(s *State, now time.Time) *State {
	if s == nil {
		return nil
	}
	next := *s
	next.Open, next.Allowed = slices.Clone(s.Open), slices.Clone(s.Allowed)
	next.expire(now)
	if len(next.Open) == len(s.Open) && len(next.Allowed) == len(s.Allowed) {
		return s
	}
	return &next
}

// Same reports whether two states say the same.
func Same(a, b *State) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

// codeChars are what a request's code is made of: no 0, 1, l or o, which
// read alike.
const codeChars = "abcdefghijkmnpqrstuvwxyz23456789"

// CodeRule is a request code's shape.
var CodeRule = regexp.MustCompile("^[" + codeChars + "]{3}$")

// GiveCode gives each new request in s a code that no other request in
// its folder's state files, nor in s, has.
func GiveCode(path string, s *State) {
	if s == nil {
		return
	}
	taken := map[string]bool{}
	need := false
	for _, r := range s.Open {
		taken[r.Code] = true
		need = need || r.Code == ""
	}
	if !need {
		return
	}
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.json"))
	for _, f := range files {
		if f == path {
			continue
		}
		for _, r := range ReadState(f).Requests() {
			taken[r.Code] = true
		}
	}
	for _, r := range s.Open {
		for r.Code == "" {
			var b [3]byte
			rand.Read(b[:])
			code := string([]byte{codeChars[int(b[0])%len(codeChars)], codeChars[int(b[1])%len(codeChars)], codeChars[int(b[2])%len(codeChars)]})
			if !taken[code] {
				r.Code, taken[code] = code, true
			}
		}
	}
}

// queued is how close a Stop may come after a prompt and still belong to
// the turn before it: a prompt queued at the end of a turn can arrive
// just before that turn's Stop.
const queued = time.Second

// Apply gives the state after event, from prev (nil for none). It returns
// nil when the state file should go (the session ended), and prev itself
// when nothing changes.
//
// Each prompt is its own request. A tool call's start is noted (Calls), and
// a question is recorded right then, from what the tool got, before its
// dialog draws. A permission request, which names no call, is matched to
// the open call with the same tool and input. A call's end ends only its
// own request, so another tool finishing while a prompt waits leaves it
// waiting. A new prompt, a turn's end and a new session end them all, but
// for the Held ones: a refused or denied call is over already, so only the
// user's answer, a new session or HeldFor ends those, and the member never
// waits on them. An auto-mode denial opens one.
func Apply(prev *State, ev runtime.StateEvent, now time.Time) *State {
	if ev.Name == runtime.EvEnd {
		return nil
	}
	next := State{}
	if prev != nil {
		next = *prev
		// A hook runs only once the start-up screens are behind it: one
		// still open was answered in its window, unseen. Any hook but an
		// idle reminder says it's going again after a safeguard stop.
		next.Open = slices.DeleteFunc(slices.Clone(prev.Open), func(r *Request) bool {
			return r.Kind == ForStart || r.Kind == ForSafeguard && ev.Name != runtime.EvIdleReminder
		})
		next.Calls = slices.Clone(prev.Calls)
		next.Allowed = slices.Clone(prev.Allowed)
		next.expire(now)
	}
	if ev.Session != "" {
		next.Session = ev.Session
	}
	if ev.Transcript != "" {
		next.Transcript = ev.Transcript
	}
	become := func(state string) {
		if next.State != state || prev == nil {
			next.Since = now
		}
		next.State = state
		next.Error = false
	}
	clear := func() { next.Open, next.Calls, next.WaitingFor = next.HeldOnes(), nil, "" }
	// settle: waiting while a request it waits on is open, working once
	// none is.
	settle := func() {
		if len(next.Live()) > 0 {
			become(Waiting)
			return
		}
		if next.State == Waiting {
			next.WaitingFor = ""
		}
		become(Working)
	}
	switch ev.Name {
	case runtime.EvPrompt:
		clear()
		become(Working)
		next.PromptAt = now
	case runtime.EvToolUse:
		if ev.ToolID != "" {
			next.addCall(Call{ID: ev.ToolID, Tool: ev.Tool, Key: ev.InputKey})
		}
		if ev.Question && ev.Request != nil && (ev.ToolID == "" || next.requestOf(ev.ToolID) == nil) {
			next.add(record(ForQuestion, ev.Request, ev.ToolID, FromHook, ev.Mode))
		}
		settle()
	case runtime.EvToolDone:
		next.end(ev.ToolID, ev.Tool, ev.NoPrompt)
		settle()
	case runtime.EvPermission:
		kind := ForApproval
		if ev.Question {
			kind = ForQuestion
		}
		call := next.callFor(ev.Tool, ev.InputKey)
		switch {
		case ev.Request == nil:
			next.WaitingFor = kind
		case call != "" && next.requestOf(call) != nil:
			// Recorded at its call's start already: the same request,
			// with the same code.
		default:
			r := record(kind, ev.Request, call, FromHook, ev.Mode)
			if call == "" {
				// With no call to go by, a new prompt takes the place of
				// any other that names none: two such at once is rare, and
				// one left from a prompt already answered isn't.
				next.Open = slices.DeleteFunc(next.Open, func(r *Request) bool { return r.Call == "" && !Held(r) })
				r.Maybe = next.openCalls(ev.Tool)
			}
			next.add(r)
		}
		become(Waiting)
	case runtime.EvPromptShown:
		// The catch-all: a prompt shows and no hook recorded one, so the
		// one read off the screen stands for it.
		if len(next.Live()) > 0 || ev.Request == nil {
			return unchanged(prev)
		}
		next.add(record(ForPrompt, ev.Request, next.loneCall(), FromScreen, ""))
		become(Waiting)
	case runtime.EvStop:
		if prev != nil && prev.State == Working && !prev.PromptAt.IsZero() && now.Sub(prev.PromptAt) < queued {
			return &next // the turn the prompt starts is still going
		}
		clear()
		become(Idle)
		next.EndedAt = now
	case runtime.EvStopFailure:
		clear()
		become(Idle)
		next.Error, next.EndedAt = true, now
	case runtime.EvDenied:
		// The call won't run, and its record stays for the user.
		if ev.Request != nil {
			r := record(ForDenied, ev.Request, "", FromHook, "")
			r.At, r.Reason, r.Dir = now, ev.Reason, ev.Dir
			next.hold(r)
		}
		next.end(ev.ToolID, ev.Tool, false)
		settle()
	case runtime.EvStart:
		// A new session: nothing of the last one's is open anymore.
		clear()
		next.Open, next.Allowed = nil, nil
		become(Idle)
	case runtime.EvIdleReminder:
		// The runtime reminds the user of an idle input line: over a
		// prompt cadrei still has open only when the member's screen shows
		// none (a no or Esc in its window ended it, with no hook to say
		// so), since the reminder can come while a slow prompt is up.
		if next.State != Idle && (len(next.Live()) == 0 || ev.NoPrompt) {
			clear()
			become(Idle)
		}
	default:
		return unchanged(prev)
	}
	if r := next.Current(); r != nil {
		next.WaitingFor = r.Kind
	} else if next.State != Waiting {
		next.WaitingFor = ""
	}
	return &next
}

// unchanged is Apply's answer for an event that changes nothing.
func unchanged(prev *State) *State {
	if prev == nil {
		return nil
	}
	return prev
}

// record is a new request from what the runtime (or the screen) said.
func record(kind string, r *runtime.Request, call, source, mode string) *Request {
	req := &Request{Kind: kind, Tool: r.Tool, Summary: r.Summary, Question: r.Question,
		Options: slices.Clone(r.Options), Multi: r.Multi, Call: call, Source: source, full: r.Full, Altered: r.Altered}
	if kind == ForQuestion && source == FromHook {
		req.Header, req.Descriptions, req.Exact, req.Mode = r.Header, slices.Clone(r.Descriptions), r.Exact, mode
	}
	for _, p := range r.Parts {
		req.Parts = append(req.Parts, Part{Question: p.Question, Options: slices.Clone(p.Options), Multi: p.Multi})
	}
	return req
}

// hold opens a held request, or keeps the one already open for the same
// call (the same kind, tool, rule and command or input, from the same
// folder), with its code, from when it opened: a call tried again and
// refused again is the same one.
func (s *State) hold(r *Request) {
	for _, o := range s.Open {
		if Held(o) && o.Kind == r.Kind && o.Tool == r.Tool && o.Rule == r.Rule && o.Key == r.Key && o.Summary == r.Summary && o.Dir == r.Dir {
			return
		}
	}
	s.add(r)
}

// Refusal is the record of a command the guard refused by rule, for why,
// that the member ran in dir: a ForGuard request for the shell tool, with
// the command cut as a hook cuts a summary (and kept whole, as an
// approval's is), and its digest with dir (CommandKey).
func Refusal(command, why, dir, rule string) *Request {
	r := &Request{Kind: ForGuard, Tool: "Bash", Summary: runtime.RequestText(command, runtime.SummaryLimit),
		Reason: runtime.RequestText(why, runtime.FullLimit), Rule: rule, Key: CommandKey(dir, command), Source: FromHook,
		Altered: runtime.Altered(command)}
	if strings.HasSuffix(r.Summary, "…") {
		r.full = runtime.RequestText(command, runtime.FullLimit)
	}
	if filepath.IsAbs(dir) {
		r.Dir = runtime.RequestText(dir, runtime.FullLimit)
	}
	return r
}

// Refuse gives the state after the guard refused one of the member's
// commands, from prev (nil for none): r, a ForGuard request, opens, unless
// the same one is open already. The member's own state stays as it is,
// and with none yet, it's Unknown until a hook says.
func Refuse(prev *State, r *Request, now time.Time) *State {
	next := State{State: Unknown, Since: now}
	if prev != nil {
		next = *prev
		next.Open, next.Allowed = slices.Clone(prev.Open), slices.Clone(prev.Allowed)
		next.expire(now)
	}
	r.At = now
	next.hold(r)
	return &next
}

// Allow ends the guard's refusal under code, which the user answered with
// a yes, and lets its command by once, until AllowedFor from now. It
// reports whether there was one.
func (s *State) Allow(code string, now time.Time) bool {
	for _, r := range s.Open {
		if r.Code == code && r.Kind == ForGuard && r.Key != "" {
			s.Drop(code)
			s.Allowed = append(slices.DeleteFunc(slices.Clone(s.Allowed), func(a Allowance) bool { return a.Key == r.Key }),
				Allowance{Code: code, Key: r.Key, Until: now.Add(AllowedFor)})
			return true
		}
	}
	return false
}

// TakeAllowance uses up the allowance for the command with digest key, so
// the guard lets it by this once: it reports whether there was one, still
// good at now.
func (s *State) TakeAllowance(key string, now time.Time) bool {
	for i, a := range s.Allowed {
		if a.Key == key && now.Before(a.Until) {
			s.Allowed = slices.Delete(slices.Clone(s.Allowed), i, i+1)
			if len(s.Allowed) == 0 {
				s.Allowed = nil
			}
			return true
		}
	}
	return false
}

// add opens a request, dropping the oldest past MaxRequests.
// Held requests and the others count apart, so calls refused over and over
// never push out a prompt the member waits on.
func (s *State) add(r *Request) {
	var same []int
	for i, o := range s.Open {
		if Held(o) == Held(r) {
			same = append(same, i)
		}
	}
	if len(same) >= MaxRequests {
		drop := map[int]bool{}
		for _, i := range same[:len(same)-MaxRequests+1] {
			drop[i] = true
		}
		var kept []*Request
		for i, o := range s.Open {
			if !drop[i] {
				kept = append(kept, o)
			}
		}
		s.Open = kept
	}
	s.Open = append(s.Open, r)
}

// addCall notes a call's start, dropping the oldest past maxCalls.
func (s *State) addCall(c Call) {
	s.Calls = slices.DeleteFunc(s.Calls, func(o Call) bool { return o.ID == c.ID })
	if len(s.Calls) >= maxCalls {
		s.Calls = s.Calls[len(s.Calls)-maxCalls+1:]
	}
	s.Calls = append(s.Calls, c)
}

// requestOf is the open request of call id, or nil.
func (s *State) requestOf(id string) *Request {
	for _, r := range s.Open {
		if id != "" && r.Call == id {
			return r
		}
	}
	return nil
}

// callFor is the open call a permission request for tool, with input
// digest key, belongs to: the oldest with the same tool and input that has
// no request yet, else the oldest with the same tool and input, else the
// one open call of that tool. "" when none fits.
func (s *State) callFor(tool, key string) string {
	if tool == "" {
		return ""
	}
	var same []Call
	for _, c := range s.Calls {
		if c.Tool == tool && key != "" && c.Key == key {
			same = append(same, c)
		}
	}
	for _, c := range same {
		if s.requestOf(c.ID) == nil {
			return c.ID
		}
	}
	if len(same) > 0 {
		return same[0].ID
	}
	var only string
	for _, c := range s.Calls {
		if c.Tool == tool {
			if only != "" {
				return ""
			}
			only = c.ID
		}
	}
	return only
}

// openCalls are the open calls of tool with no request, when there's more
// than one: those a request that names none may belong to.
func (s *State) openCalls(tool string) []string {
	var ids []string
	for _, c := range s.Calls {
		if c.Tool == tool && s.requestOf(c.ID) == nil {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) < 2 {
		return nil
	}
	return ids
}

// loneCall is the one open call with no request, or "".
func (s *State) loneCall() string {
	var only string
	for _, c := range s.Calls {
		if s.requestOf(c.ID) == nil {
			if only != "" {
				return ""
			}
			only = c.ID
		}
	}
	return only
}

// end ends call id: its note, and its request. A request that may be one
// of several calls' is none of the call that ended (a call waiting on a
// prompt doesn't end), and once one is left, it's that one's; but with
// gone (the member's screen shows no prompt), its prompt ended too, so
// it ends. A call whose start cadrei never saw, with no request of its
// own, ends the oldest request of the same tool that names no call: its
// permission request came without the call's start too.
func (s *State) end(id, tool string, gone bool) {
	if id == "" {
		return
	}
	known := slices.ContainsFunc(s.Calls, func(c Call) bool { return c.ID == id })
	s.Calls = slices.DeleteFunc(s.Calls, func(c Call) bool { return c.ID == id })
	if r := s.requestOf(id); r != nil {
		s.Open = slices.DeleteFunc(s.Open, func(o *Request) bool { return o == r })
		return
	}
	for i, r := range s.Open {
		if slices.Contains(r.Maybe, id) && gone {
			s.Open = slices.Delete(s.Open, i, i+1)
			return
		}
		if slices.Contains(r.Maybe, id) {
			// A copy: the request is prev's too.
			c := *r
			c.Maybe = slices.DeleteFunc(slices.Clone(r.Maybe), func(m string) bool { return m == id })
			if len(c.Maybe) == 1 {
				c.Call, c.Maybe = c.Maybe[0], nil
			}
			s.Open[i] = &c
			return
		}
	}
	if known {
		return
	}
	for i, r := range s.Open {
		if r.Call == "" && len(r.Maybe) == 0 && tool != "" && r.Tool == tool && !Held(r) {
			s.Open = slices.Delete(s.Open, i, i+1)
			return
		}
	}
}

// Starts reports whether s is the state of a member no hook has written
// for yet: starting, or waiting on a start-up screen.
func Starts(s *State) bool {
	return s != nil && (s.State == Starting || s.State == Waiting && s.ofKind(ForStart) >= 0)
}

// ofKind is the index of s's first open request of kind, or -1.
func (s *State) ofKind(kind string) int {
	return slices.IndexFunc(s.Open, func(r *Request) bool { return r.Kind == kind })
}

// SeeStart gives the state after a look at a starting member's screen,
// from prev: s is the start-up screen it shows, or nil for none. A screen
// that waits on the user gets a request, and the member waits on it; the
// one already open stays, with its code, while the screen asks the same.
// Once none shows (it was answered, in its window or by its code), the
// member is starting again. Only a member no hook has written for is
// looked at (Starts). It returns prev itself when nothing changes.
func SeeStart(prev *State, s *runtime.StartScreen, now time.Time) *State {
	if !Starts(prev) {
		return prev
	}
	var open *Request
	if i := prev.ofKind(ForStart); i >= 0 {
		open = prev.Open[i]
	}
	switch {
	case s == nil && open == nil:
		return prev
	case s != nil && open != nil && open.Tool == s.Kind && open.Question == s.Title && slices.Equal(open.Options, s.Options) && open.Multi == s.Multi:
		return prev
	}
	next := *prev
	next.Open = slices.DeleteFunc(slices.Clone(prev.Open), func(r *Request) bool { return r.Kind == ForStart })
	next.Since = now
	if s == nil {
		next.State, next.WaitingFor = Starting, ""
		return &next
	}
	r := &Request{Kind: ForStart, Tool: s.Kind, Question: s.Title, Options: slices.Clone(s.Options), Multi: s.Multi, Source: FromScreen}
	next.Open = append([]*Request{r}, next.Open...)
	next.State, next.WaitingFor = Waiting, ForStart
	return &next
}

// SeeStop gives the state after a look at whether the runtime's safeguards
// stopped the member's last reply, from prev: stopped, at at. A stop gets
// a request offering SafeguardOptions; one no longer stopped ends it. It
// returns prev itself when nothing changes, so a member with no state (no
// state hooks) gets no code.
func SeeStop(prev *State, at time.Time, stopped bool) *State {
	if prev == nil {
		return nil
	}
	i := prev.ofKind(ForSafeguard)
	switch {
	case stopped && i >= 0 && prev.Open[i].At.Equal(at), !stopped && i < 0:
		return prev
	}
	next := *prev
	next.Open = slices.DeleteFunc(slices.Clone(prev.Open), func(r *Request) bool { return r.Kind == ForSafeguard })
	if stopped {
		next.add(&Request{Kind: ForSafeguard, At: at, Options: slices.Clone(SafeguardOptions), Source: FromTranscript})
	}
	return &next
}

// SeeStopOf records what SeeStop says in member name's state in build,
// under its lock, and notes in the prompt log what changed: a stop that
// ended with no answer by its code was dealt with in its window. It
// returns the safeguard stop's request, when one is open.
func SeeStopOf(build, name string, at time.Time, stopped bool) *Request {
	prev, next, err := ChangeState(build, name, time.Second, func(prev *State) *State { return SeeStop(prev, at, stopped) })
	if err != nil {
		return nil
	}
	LogPrompts(build, name, prev, next, func(string) string { return EndedInWindow }, time.Now())
	if next == nil {
		return nil
	}
	if i := next.ofKind(ForSafeguard); i >= 0 {
		return next.Open[i]
	}
	return nil
}

// Drop ends the open request under code: the user answered it. It reports
// whether there was one.
func (s *State) Drop(code string) bool {
	n := len(s.Open)
	s.Open = slices.DeleteFunc(s.Open, func(r *Request) bool { return r.Code == code })
	return len(s.Open) < n
}

// StatePath is a member's state file in a cadrei's build folder, or "" for
// a name cadrei does not make.
func StatePath(build, name string) string {
	if !nameRule.MatchString(name) {
		return ""
	}
	return filepath.Join(build, "state", name+".json")
}

// LockPath is the lock a member's state hooks take around a change of its
// state file, or "" for a name cadrei does not make.
func LockPath(build, name string) string {
	p := StatePath(build, name)
	if p == "" {
		return ""
	}
	return strings.TrimSuffix(p, ".json") + ".lock"
}

// RequestsChanged, when set, is told of a build whose members' open
// requests changed: one came in or ended (the orchestrator's badge counts
// them). It's told after the member's lock is given up, and only from this
// process.
var RequestsChanged func(build string)

// sameCodes reports whether a and b hold the same requests, by code.
func sameCodes(a, b *State) bool {
	ra, rb := a.Requests(), b.Requests()
	if len(ra) != len(rb) {
		return false
	}
	for i := range ra {
		if ra[i].Code != rb[i].Code {
			return false
		}
	}
	return true
}

// ChangeState changes member name's state file in build under the member's
// lock, waiting up to wait for it: change gets what the file holds (nil
// for none) and returns what it should hold (nil removes it). A new
// request gets its code. The file is written only when it changes. It
// returns the state before and after; on an error, nothing changed.
func ChangeState(build, name string, wait time.Duration, change func(prev *State) *State) (prev, next *State, err error) {
	path, lockPath := StatePath(build, name), LockPath(build, name)
	if path == "" {
		return nil, nil, errors.New("no state file for " + name)
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, nil, err
	}
	lock, err := fsx.Acquire(lockPath, wait)
	if err != nil {
		return nil, nil, err
	}
	// Told once the lock is given up (deferred first, so it runs last).
	defer func() {
		if err == nil && RequestsChanged != nil && !sameCodes(prev, next) {
			RequestsChanged(build)
		}
	}()
	defer lock.Release()
	prev = ReadState(path)
	next = change(prev)
	if (prev == nil) != (next == nil) || (next != nil && !Same(next, prev)) {
		GiveCode(path, next)
		// A request's whole text goes in its own file before the state
		// that offers its code, so no answer sees the code without it.
		for _, r := range next.Requests() {
			if p := FullPath(build, name, r.Code); r.full != "" && p != "" {
				fsx.WriteFileNoSync(p, []byte(r.full), 0o600)
			}
			r.full = ""
		}
		if err := WriteState(path, next); err != nil {
			return prev, prev, err
		}
		open := map[string]bool{}
		for _, r := range next.Requests() {
			open[r.Code] = true
		}
		for _, r := range prev.Requests() {
			if !open[r.Code] {
				os.Remove(FullPath(build, name, r.Code))
			}
		}
	}
	return prev, next, nil
}

// FullPath is the file that holds the whole text of member name's request
// under code, when the hook had to cut its summary, or "".
func FullPath(build, name, code string) string {
	p := StatePath(build, name)
	if p == "" || !CodeRule.MatchString(code) {
		return ""
	}
	return strings.TrimSuffix(p, ".json") + ".req-" + code + ".txt"
}

// ReadFull is the whole text of member name's request r, from its file,
// or "" when it has none, or one that isn't r's: its start, cut as the
// hook cuts a summary, must be r's summary.
func ReadFull(build, name string, r *Request) string {
	if r == nil || !strings.HasSuffix(r.Summary, "…") {
		return ""
	}
	raw, err := fsx.ReadOwn(FullPath(build, name, r.Code), 64<<10)
	if err != nil || runtime.RequestText(string(raw), runtime.SummaryLimit) != r.Summary {
		return ""
	}
	return string(raw)
}

// ResetState writes a member's state file whole outside ChangeState, as a
// start does (nil removes it, as a stop does), and removes the whole texts
// of its requests with it: none of them is open anymore.
func ResetState(path string, s *State) error {
	if path == "" {
		return WriteState(path, s)
	}
	dir, base := filepath.Split(strings.TrimSuffix(path, ".json"))
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		code, ok := strings.CutPrefix(e.Name(), base+".req-")
		if code, txt := strings.CutSuffix(code, ".txt"); ok && txt && CodeRule.MatchString(code) {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
	prev := ReadState(path)
	err := WriteState(path, s)
	if err == nil && RequestsChanged != nil && !sameCodes(prev, s) {
		RequestsChanged(filepath.Dir(filepath.Dir(path)))
	}
	return err
}

// ReadState reads a state file cadrei wrote, or nil.
func ReadState(path string) *State {
	raw, err := fsx.ReadOwn(path, 64<<10)
	if err != nil {
		return nil
	}
	var s State
	if json.Unmarshal(raw, &s) != nil || s.State == "" {
		return nil
	}
	if s.Legacy != nil {
		if len(s.Open) == 0 {
			s.Open = []*Request{s.Legacy}
		}
		s.Legacy = nil
	}
	return &s
}

// WriteState writes a state file whole (a new file, then a rename), or
// removes it for nil.
func WriteState(path string, s *State) error {
	if s == nil {
		err := os.Remove(path)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	// A temp file and a rename, without a sync: a state is throwaway, and
	// a sync on every tool event costs more than it's worth.
	return fsx.WriteFileNoSync(path, append(raw, '\n'), 0o600)
}

// safeguardCheck is a member's last safeguard check, kept with the
// transcript's path, size and modification time, so an unchanged
// transcript is not read again on every prompt.
type safeguardCheck struct {
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
	Mod     time.Time `json:"mod"`
	Stopped bool      `json:"stopped"`
	At      time.Time `json:"at,omitempty"`
}

// Safeguard says whether the runtime's safeguards stopped member name's
// last reply in transcript, and when, through its cache in the build
// folder's state/<name>.safeguard. A stop its chat was started again past
// (its record's PastStop) doesn't count.
func Safeguard(ops runtime.SessionOps, build, name, transcript string) (time.Time, bool) {
	at, stopped := safeguardIn(ops, build, name, transcript)
	if stopped && !at.IsZero() {
		if r := ReadRecord(RecordPath(build, name)); r != nil && r.PastStop.Equal(at) {
			return at, false
		}
	}
	return at, stopped
}

// safeguardIn is Safeguard, past stops and all.
func safeguardIn(ops runtime.SessionOps, build, name, transcript string) (time.Time, bool) {
	st, err := os.Stat(transcript)
	if transcript == "" || err != nil || !st.Mode().IsRegular() {
		return time.Time{}, false
	}
	cache := ""
	if p := StatePath(build, name); p != "" {
		cache = strings.TrimSuffix(p, ".json") + ".safeguard"
	}
	var c safeguardCheck
	if raw, err := fsx.ReadOwn(cache, 4096); err == nil && json.Unmarshal(raw, &c) == nil &&
		c.Path == transcript && c.Size == st.Size() && c.Mod.Equal(st.ModTime()) {
		return c.At, c.Stopped
	}
	at, stopped := ops.SafeguardStop(transcript)
	if cache != "" {
		c = safeguardCheck{Path: transcript, Size: st.Size(), Mod: st.ModTime(), Stopped: stopped, At: at}
		if raw, err := json.Marshal(c); err == nil {
			// Throwaway, as a state is: a torn or lost cache only costs one
			// more read of the transcript's tail, so it isn't flushed to
			// disk (a full flush on macOS costs milliseconds per member).
			if os.MkdirAll(filepath.Dir(cache), 0o755) == nil {
				fsx.WriteFileNoSync(cache, append(raw, '\n'), 0o600)
			}
		}
	}
	return at, stopped
}
