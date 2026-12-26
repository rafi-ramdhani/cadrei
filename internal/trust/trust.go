//go:build !windows

// Package trust keeps the user's standing approval for one thing: the
// orchestrator answering members' routine questions. It holds three files.
//
// ~/.cadrei/config/trust.json says whether trust is on, one entry per
// crew, on this machine only. Only TurnOn, TurnOff and Remove write it,
// so nothing an answer does can write "on" back after the user typed off.
//
// ~/.cadrei/config/trust-count.json holds the counts, one entry per crew:
// lines written to the log, lines dropped when the log moved aside, and
// answers pressed under trust. Each change is one read and write under the
// file's lock.
//
// <crew's build folder>/state/trust.log holds one line per answer to a
// covered question while trust is on.
//
// Every doubt reads as off: a link, a broken file, another machine,
// another path, an item this cadrei doesn't know, a HOME that isn't the
// account's own. And while trust is on, counts that can't be read mean
// trust isn't in effect (InEffect), so nothing is answered under it until
// the user turns it on again.
package trust

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/rafi-ramdhani/cadrei/internal/cadreis"
	"github.com/rafi-ramdhani/cadrei/internal/fsx"
	"github.com/rafi-ramdhani/cadrei/internal/jsonx"
	"github.com/rafi-ramdhani/cadrei/internal/paths"
)

// RoutineQuestions is the one thing trust covers in this version: a
// member's question marked routine.
const RoutineQuestions = "routine-questions"

// known are the kinds this cadrei can cover. An entry that lists any other
// reads as off, and an entry is never widened: a cadrei that knows more
// leaves it as it was written.
var known = map[string]bool{RoutineQuestions: true}

// The file names, which both guards refuse a shell command for naming.
const (
	EntryFile = "trust.json"
	CountFile = "trust-count.json"
	LogFile   = "trust.log"
)

const (
	fileVersion = 1
	fileLimit   = 1 << 20
	lockWait    = 2 * time.Second
)

// Entry is one crew's trust setting.
type Entry struct {
	On      bool      `json:"on"`
	Since   time.Time `json:"since"`
	Version string    `json:"cadrei_version"`
	Covers  []string  `json:"covers"`
	Path    string    `json:"path"`
	Machine string    `json:"machine"`
}

type entryFile struct {
	Version int              `json:"version"`
	Crews   map[string]Entry `json:"crews"`
}

// EntryPath is ~/.cadrei/config/trust.json.
func EntryPath() string { return cadreis.Config(EntryFile) }

// HomeOK reports whether HOME is the account's own home folder, so the
// files read are the user's and not ones a session's HOME points at. A
// development build on a scratch HOME sets its own (it never runs on the
// real one).
var HomeOK = func() bool {
	home, err := accountHome()
	return err == nil && home != "" && os.Getenv("HOME") != "" && paths.Real(os.Getenv("HOME")) == paths.Real(home)
}

// homeDoubt says why HomeOK said no: HOME isn't the account's home, or
// cadrei can't learn the account's home at all (on a system whose
// accounts aren't in its account file, with a build that can only read
// that file).
func homeDoubt() string {
	if _, err := accountHome(); err != nil {
		return "cadrei can't learn your account's home folder on this system, so it can't tell that HOME is yours"
	}
	return "HOME isn't your account's home folder"
}

// linked reports whether path is there and isn't a plain folder or file
// of its kind: a link, most of all.
func linked(path string, dir bool) bool {
	st, err := os.Lstat(path)
	if err != nil {
		return false
	}
	if dir {
		return !st.IsDir()
	}
	return !st.Mode().IsRegular()
}

// strict reads raw into v: one JSON value, no key twice, no field v
// doesn't have.
func strict(raw []byte, v any) error {
	doc, err := jsonx.Parse(raw)
	if err != nil {
		return err
	}
	if k, dup := doc.Duplicate(); dup {
		return fmt.Errorf("the key %q is there twice", k)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("more than one value")
	}
	return nil
}

// readEntries reads trust.json. gone is true when there's no file. A file
// that is a link, isn't the user's, or doesn't read is an error.
func readEntries() (f entryFile, gone bool, err error) {
	if linked(cadreis.ConfigDir(), true) {
		return f, false, errors.New("the config folder is a link")
	}
	raw, err := fsx.ReadOwn(EntryPath(), fileLimit)
	if errors.Is(err, os.ErrNotExist) {
		if linked(EntryPath(), false) {
			return f, false, errors.New(EntryFile + " is a link")
		}
		return f, true, nil
	}
	if err != nil {
		return f, false, err
	}
	if err := strict(raw, &f); err != nil {
		return f, false, err
	}
	if f.Version != fileVersion {
		return f, false, fmt.Errorf("version %d isn't one this cadrei reads", f.Version)
	}
	return f, false, nil
}

// Status is crew's entry, whether it reads as on, and why it reads as off
// when an entry or a file is there that says otherwise ("" for plain off).
// crew is the crew's real path.
func Status(crew string) (e Entry, on bool, why string) {
	// With no file there's nothing to doubt, and nothing more to read.
	if _, err := os.Lstat(EntryPath()); err != nil {
		return Entry{}, false, ""
	}
	if !HomeOK() {
		return Entry{}, false, homeDoubt()
	}
	f, gone, err := readEntries()
	switch {
	case err != nil:
		return Entry{}, false, EntryFile + " can't be read (" + err.Error() + ")"
	case gone:
		return Entry{}, false, ""
	}
	e, ok := f.Crews[crew]
	if !ok || !e.On {
		return e, false, ""
	}
	machine, err := Machine()
	switch {
	case e.Path != crew:
		return e, false, "its entry names another folder"
	case err != nil:
		return e, false, "cadrei can't tell which machine this is"
	case e.Machine != machine:
		return e, false, "its entry is from another machine"
	case len(e.Covers) == 0:
		return e, false, "its entry covers nothing"
	}
	for _, c := range e.Covers {
		if !known[c] {
			return e, false, "its entry lists something this cadrei doesn't know"
		}
	}
	return e, true, ""
}

// On reports whether crew's entry reads as on.
func On(crew string) bool {
	_, on, _ := Status(crew)
	return on
}

// InEffect reports whether answers may go out under trust for crew: its
// entry reads as on, it covers kind, and its counts can be read. Counts
// that are missing or broken are a doubt, so they mean no.
func InEffect(crew, kind string) bool {
	e, on, _ := Status(crew)
	if !on || !slices.Contains(e.Covers, kind) {
		return false
	}
	_, ok := ReadCounts(crew)
	return ok
}

// lock takes the lock of one of the two config files.
func lock(name string) (*fsx.Lock, error) {
	if err := os.MkdirAll(cadreis.ConfigDir(), 0o755); err != nil {
		return nil, err
	}
	return fsx.Acquire(cadreis.Config(name+".lock"), lockWait)
}

func writeJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return fsx.WriteFile(path, append(raw, '\n'), 0o600)
}

// changeEntries reads trust.json and writes it back as change leaves it,
// in one step under its lock. A file that doesn't read starts empty: it
// had every crew off already.
func changeEntries(change func(f *entryFile)) error {
	if linked(cadreis.ConfigDir(), true) {
		return errors.New("the config folder (" + cadreis.Tilde(cadreis.ConfigDir()) + ") is a link, and trust is kept on this machine only")
	}
	if linked(EntryPath(), false) {
		return errors.New(cadreis.Tilde(EntryPath()) + " is a link, and trust is kept on this machine only")
	}
	l, err := lock(EntryFile)
	if err != nil {
		return err
	}
	defer l.Release()
	f, _, err := readEntries()
	if err != nil {
		f = entryFile{}
	}
	f.Version = fileVersion
	if f.Crews == nil {
		f.Crews = map[string]Entry{}
	}
	change(&f)
	return writeJSON(EntryPath(), f)
}

// TurnOn writes crew's entry as on, for this machine, keeping the other
// crews' entries, and makes sure its counts can be read (StartCounts).
// kept is false when the counts started again at zero.
func TurnOn(crew, version string, now time.Time) (kept bool, err error) {
	if !HomeOK() {
		return false, errors.New(homeDoubt())
	}
	machine, err := Machine()
	if err != nil {
		return false, errors.New("cadrei can't tell which machine this is (" + err.Error() + ")")
	}
	if kept, err = StartCounts(crew); err != nil {
		return false, err
	}
	err = changeEntries(func(f *entryFile) {
		f.Crews[crew] = Entry{On: true, Since: now.UTC().Truncate(time.Second), Version: version, Covers: []string{RoutineQuestions}, Path: crew, Machine: machine}
	})
	return kept, err
}

// TurnOff writes crew's entry as off. was says whether it read as on.
func TurnOff(crew string) (was bool, err error) {
	was = On(crew)
	if _, gone, rerr := readEntries(); rerr == nil && gone {
		return was, nil
	}
	return was, changeEntries(func(f *entryFile) {
		if e, ok := f.Crews[crew]; ok {
			e.On = false
			f.Crews[crew] = e
		}
	})
}

// Forget deletes both files, every crew's entry and counts with them, as
// an uninstall or an archive does. The files go even when the config
// folder is a link: what they hold is no longer anyone's approval.
func Forget() {
	for _, name := range []string{EntryFile, CountFile} {
		os.Remove(cadreis.Config(name))
		os.Remove(cadreis.Config(name + ".lock"))
	}
}

// Remove deletes crew's entry and its counts, so nothing brings its trust
// back.
func Remove(crew string) error {
	var first error
	if _, gone, err := readEntries(); err != nil || !gone {
		first = changeEntries(func(f *entryFile) { delete(f.Crews, crew) })
	}
	if err := removeCounts(crew); err != nil && first == nil {
		first = err
	}
	return first
}
