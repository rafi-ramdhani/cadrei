//go:build !windows

package trust

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/rafi-ramdhani/cadrei/internal/cadreis"
	"github.com/rafi-ramdhani/cadrei/internal/fsx"
)

// Counts are one crew's numbers, changed only by cadrei.
type Counts struct {
	// Written is every line cadrei wrote to the log, whoever answered.
	Written int `json:"written"`
	// Dropped is the lines that went when the log moved aside by size.
	Dropped int `json:"dropped"`
	// Pressed is the answers pressed under trust: it goes up only after
	// a key was pressed for an answer the guard allowed.
	Pressed int `json:"pressed"`
}

type countFile struct {
	Version int               `json:"version"`
	Crews   map[string]Counts `json:"crews"`
}

// CountPath is ~/.cadrei/config/trust-count.json.
func CountPath() string { return cadreis.Config(CountFile) }

func readCountFile() (countFile, error) {
	var f countFile
	if linked(cadreis.ConfigDir(), true) {
		return f, errors.New("the config folder is a link")
	}
	raw, err := fsx.ReadOwn(CountPath(), fileLimit)
	if err != nil {
		return f, err
	}
	if err := strict(raw, &f); err != nil {
		return f, err
	}
	if f.Version != fileVersion {
		return f, errors.New("a version this cadrei doesn't read")
	}
	return f, nil
}

// ReadCounts is crew's counts, and false when they can't be read: no
// file, a broken one, no entry for crew, or a number below zero.
func ReadCounts(crew string) (Counts, bool) {
	f, err := readCountFile()
	if err != nil {
		return Counts{}, false
	}
	c, ok := f.Crews[crew]
	if !ok || c.Written < 0 || c.Dropped < 0 || c.Pressed < 0 {
		return Counts{}, false
	}
	return c, true
}

// errNoCounts: the counts can't be read, so nothing is counted, and
// nothing that needs a count happens.
var errNoCounts = errors.New("the trust counts can't be read")

// changeCounts changes crew's counts in one read and write. The caller
// holds the count file's lock. Counts that can't be read stay as they
// are, and it's an error.
func changeCounts(crew string, change func(c *Counts)) error {
	f, err := readCountFile()
	if err != nil {
		return errNoCounts
	}
	c, ok := f.Crews[crew]
	if !ok || c.Written < 0 || c.Dropped < 0 || c.Pressed < 0 {
		return errNoCounts
	}
	change(&c)
	f.Crews[crew] = c
	return writeJSON(CountPath(), f)
}

// StartCounts makes sure crew's counts can be read, as turning trust on
// does. Counts that read are kept (kept is true), so the log still adds
// up after an off and an on. When they don't read, they start at zero,
// and a log that's there is moved aside first, since none of its lines
// would be counted: LogAside says where.
func StartCounts(crew string) (kept bool, err error) {
	l, err := lock(CountFile)
	if err != nil {
		return false, err
	}
	defer l.Release()
	if _, ok := ReadCounts(crew); ok {
		return true, nil
	}
	f, err := readCountFile()
	if err != nil {
		// A file that doesn't read had no crew's counts anymore.
		f = countFile{}
	}
	f.Version = fileVersion
	if f.Crews == nil {
		f.Crews = map[string]Counts{}
	}
	f.Crews[crew] = Counts{}
	return false, writeJSON(CountPath(), f)
}

func removeCounts(crew string) error {
	if _, err := os.Lstat(CountPath()); err != nil {
		return nil
	}
	l, err := lock(CountFile)
	if err != nil {
		return err
	}
	defer l.Release()
	f, err := readCountFile()
	if err != nil {
		return os.Remove(CountPath())
	}
	delete(f.Crews, crew)
	return writeJSON(CountPath(), f)
}

// Option is one option of a logged question.
type Option struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

// Who gave an answer.
const (
	ByTrust = "trust" // the orchestrator, with no press by the user
	ByUser  = "user"  // the user: a press on the guard's ask, or a line they typed
)

// How an answer ended. A line is written before its key with Pending,
// and gets its ending in place once the key was pressed or wasn't.
const (
	Pending   = "pending"
	Gone      = "pressed and gone"
	StillUp   = "pressed but still on screen"
	notPrefix = "not pressed: "
)

// NotPressed is the ending of an answer cadrei pressed no key for.
func NotPressed(why string) string { return notPrefix + why }

// endedWidth is how wide a line's ending is kept, so it can change in
// place without moving the lines after it.
const endedWidth = 48

// Line is one answer to a covered question while trust is on. Every text
// is whole: a covered question is short by rule.
type Line struct {
	ID       string    `json:"id"`
	T        time.Time `json:"t"`
	Member   string    `json:"member"`
	Mode     string    `json:"mode"` // the member's permission mode
	Code     string    `json:"code"`
	By       string    `json:"by"`
	Question string    `json:"question"`
	Options  []Option  `json:"options"`
	Pick     int       `json:"pick"`
	Ended    string    `json:"ended"`
}

// logLimit is how big the log grows before it moves aside, like the
// prompt log (a variable for tests).
var logLimit int64 = 256 << 10

// LogPath is a crew's trust log in its build folder.
func LogPath(build string) string { return filepath.Join(build, "state", LogFile) }

// NewID is a new line's id.
func NewID() string {
	var b [6]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func marshalLine(l Line) ([]byte, error) {
	ended := strings.TrimRight(l.Ended, " ")
	if len(ended) > endedWidth {
		ended = ended[:endedWidth]
	}
	l.Ended = ended + strings.Repeat(" ", endedWidth-len(ended))
	raw, err := json.Marshal(l)
	return append(raw, '\n'), err
}

// countLines counts the lines a log file holds, whatever they hold.
func countLines(path string) int {
	raw, err := fsx.ReadOwn(path, 8*logLimit)
	if err != nil {
		return 0
	}
	n := 0
	for _, l := range bytes.Split(raw, []byte("\n")) {
		if len(bytes.TrimSpace(l)) > 0 {
			n++
		}
	}
	return n
}

// Append writes l to crew's log in build, and counts it. It's one step
// under the count file's lock, in this order: the log moves aside when
// it's past its size (and the lines that go with the older file are
// counted as dropped), the line is written, then Written goes up. A
// crash between the last two leaves one line more than counted, which
// shows as a line added, never as nothing. Without counts that read, no
// line is written.
//
// The member's lock is never held here, and this lock is never held while
// a member's is taken: the two are always taken one after the other.
func Append(crew, build string, l Line) error {
	lk, err := lock(CountFile)
	if err != nil {
		return err
	}
	defer lk.Release()
	if _, ok := ReadCounts(crew); !ok {
		return errNoCounts
	}
	path := LogPath(build)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if st, err := os.Lstat(path); err == nil && st.Size() > logLimit {
		gone := countLines(path + ".1")
		if err := os.Rename(path, path+".1"); err != nil {
			return err
		}
		if err := changeCounts(crew, func(c *Counts) { c.Dropped += gone }); err != nil {
			return err
		}
	}
	raw, err := marshalLine(l)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if serr := f.Sync(); err == nil {
		err = serr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return changeCounts(crew, func(c *Counts) { c.Written++ })
}

// End writes how the answer with id ended into its line, in place, and
// with pressed counts it as an answer pressed under trust. One step under
// the count file's lock.
func End(crew, build, id, ended string, pressed bool) error {
	lk, err := lock(CountFile)
	if err != nil {
		return err
	}
	defer lk.Release()
	var first error
	if err := endLine(build, id, ended); err != nil {
		first = err
	}
	if pressed {
		if err := changeCounts(crew, func(c *Counts) { c.Pressed++ }); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func endLine(build, id, ended string) error {
	want := []byte(`"id":"` + id + `"`)
	for _, path := range []string{LogPath(build), LogPath(build) + ".1"} {
		raw, err := fsx.ReadOwn(path, 8*logLimit)
		if err != nil {
			continue
		}
		at := 0
		for _, line := range bytes.SplitAfter(raw, []byte("\n")) {
			if !bytes.Contains(line, want) {
				at += len(line)
				continue
			}
			var l Line
			if json.Unmarshal(line, &l) != nil || l.ID != id {
				at += len(line)
				continue
			}
			l.Ended = ended
			next, err := marshalLine(l)
			if err != nil || len(next) != len(line) {
				return errors.New("the log line changed size")
			}
			f, err := os.OpenFile(path, os.O_WRONLY|unix.O_NOFOLLOW, 0)
			if err != nil {
				return err
			}
			_, err = f.WriteAt(next, int64(at))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			return err
		}
	}
	return errors.New("the log line is gone")
}

// ReadLog reads build's log, oldest first: the newer file, and with all
// the older one too. held is how many lines the files read hold, lines
// that don't read as cadrei's among them.
func ReadLog(build string, all bool) (lines []Line, held int) {
	files := []string{LogPath(build)}
	if all {
		files = []string{LogPath(build) + ".1", LogPath(build)}
	}
	for _, p := range files {
		raw, err := fsx.ReadOwn(p, 8*logLimit)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(bytes.NewReader(raw))
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			if len(bytes.TrimSpace(sc.Bytes())) == 0 {
				continue
			}
			held++
			var l Line
			if json.Unmarshal(sc.Bytes(), &l) != nil || l.ID == "" {
				continue
			}
			l.Ended = strings.TrimRight(l.Ended, " ")
			lines = append(lines, l)
		}
	}
	return lines, held
}

// Missing is how many log lines are gone that cadrei didn't drop itself:
// written, minus dropped, minus what both files hold. A line or a file
// removed by hand shows here, never as dropped. Below zero means lines
// cadrei didn't write were added. ok is false when the counts can't be
// read, so nothing can be said.
func Missing(crew, build string) (n int, ok bool) {
	c, ok := ReadCounts(crew)
	if !ok {
		return 0, false
	}
	return c.Written - c.Dropped - (countLines(LogPath(build)) + countLines(LogPath(build)+".1")), true
}

// HasLog reports whether build has a trust log, either file.
func HasLog(build string) bool {
	for _, p := range []string{LogPath(build), LogPath(build) + ".1"} {
		if _, err := os.Lstat(p); err == nil {
			return true
		}
	}
	return false
}

// LogAside moves build's log files out of the log's way, as turning trust
// on does when the counts start again at zero. It returns where they
// went, or nil for none.
func LogAside(build string, now time.Time) []string {
	var moved []string
	for _, p := range []string{LogPath(build), LogPath(build) + ".1"} {
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		to := p + ".before-" + now.UTC().Format("20060102-150405")
		if os.Rename(p, to) == nil {
			moved = append(moved, to)
		}
	}
	return moved
}
