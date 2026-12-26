package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The inputs here are written by hand, after Claude Code's own definition
// of AskUserQuestion: no real hook input was recorded yet (print mode has
// no such tool). The live gate records one first.
const exactAsk = `{"questions":[{"question":"Run the tests again?","header":"Routine","options":[{"label":"Yes","description":"Run go test once more"},{"label":"No","description":"Go on without them"}],"multiSelect":false}]}`

// R3, P6: a question is exact only when cadrei knows every field of it,
// none is there twice, and no text of it is cut or changed.
func TestAnExactQuestion(t *testing.T) {
	r := request("AskUserQuestion", json.RawMessage(exactAsk))
	if !r.Exact || r.Header != "Routine" || !reflect.DeepEqual(r.Descriptions, []string{"Run go test once more", "Go on without them"}) {
		t.Fatalf("the plain question: %+v", r)
	}
	long := func(n int) string { return strings.Repeat("a", n) }
	for name, in := range map[string]string{
		"a top-level field":        strings.Replace(exactAsk, `{"questions"`, `{"metadata":{"source":"x"},"questions"`, 1),
		"answers at the top":       strings.Replace(exactAsk, `{"questions"`, `{"answers":{},"questions"`, 1),
		"a field in the question":  strings.Replace(exactAsk, `"header":"Routine"`, `"header":"Routine","default":1`, 1),
		"a preview":                strings.Replace(exactAsk, `"label":"Yes"`, `"label":"Yes","preview":"x"`, 1),
		"questions twice":          strings.Replace(exactAsk, `{"questions"`, `{"questions":[],"questions"`, 1),
		"a label twice":            strings.Replace(exactAsk, `"label":"Yes"`, `"label":"No","label":"Yes"`, 1),
		"no header":                strings.Replace(exactAsk, `"header":"Routine",`, ``, 1),
		"a header that isn't text": strings.Replace(exactAsk, `"header":"Routine"`, `"header":["Routine"]`, 1),
		"multi-select":             strings.Replace(exactAsk, `"multiSelect":false`, `"multiSelect":true`, 1),
		"multiSelect that's text":  strings.Replace(exactAsk, `"multiSelect":false`, `"multiSelect":"false"`, 1),
		"two questions":            strings.Replace(exactAsk, `"multiSelect":false}`, `"multiSelect":false},{"question":"B?","header":"Routine","options":[{"label":"x"}]}`, 1),
		"no options":               strings.Replace(exactAsk, `[{"label":"Yes","description":"Run go test once more"},{"label":"No","description":"Go on without them"}]`, `[]`, 1),
		"an option that isn't one": strings.Replace(exactAsk, `{"label":"No","description":"Go on without them"}`, `"No"`, 1),
		"a description not text":   strings.Replace(exactAsk, `"description":"Go on without them"`, `"description":7`, 1),
		"an empty question":        strings.Replace(exactAsk, `Run the tests again?`, ``, 1),
		"an empty label":           strings.Replace(exactAsk, `"label":"No"`, `"label":""`, 1),
		"a question of 301":        strings.Replace(exactAsk, `Run the tests again?`, long(301), 1),
		"a description of 301":     strings.Replace(exactAsk, `Go on without them`, long(301), 1),
		"a label of 81":            strings.Replace(exactAsk, `"label":"No"`, `"label":"`+long(81)+`"`, 1),
		"a line break":             strings.Replace(exactAsk, `Run the tests`, `Run\nthe tests`, 1),
		"a carriage return":        strings.Replace(exactAsk, `Run the tests`, `Run\rthe tests`, 1),
		"a tab":                    strings.Replace(exactAsk, `Run the tests`, `Run\tthe tests`, 1),
		"an escape":                strings.Replace(exactAsk, `Go on`, `Go\u001b[2J on`, 1),
		"a zero-width space":       strings.Replace(exactAsk, `"label":"Yes"`, `"label":"Yes\u200b"`, 1),
		"a right-to-left override": strings.Replace(exactAsk, `Go on`, `Go\u202e on`, 1),
		"a no-break space":         strings.Replace(exactAsk, `Go on`, `Go\u00a0on`, 1),
		"the line-break mark":      strings.Replace(exactAsk, `Go on`, `Go ⏎ on`, 1),
		"seven options":            strings.Replace(exactAsk, `{"label":"No","description":"Go on without them"}`, `{"label":"a"},{"label":"b"},{"label":"c"},{"label":"d"},{"label":"e"},{"label":"f"}`, 1),
		// Characters that draw as nothing, though they're no control or
		// format character (the review's L2).
		"a variation selector":        strings.Replace(exactAsk, `Go on`, `Go\ufe0f on`, 1),
		"another variation selector":  strings.Replace(exactAsk, `Go on`, `Go\ufe00 on`, 1),
		"a combining grapheme joiner": strings.Replace(exactAsk, `Go on`, `Go\u034f on`, 1),
		"a Hangul filler":             strings.Replace(exactAsk, `Go on`, `Go\u3164on`, 1),
		"a Braille blank":             strings.Replace(exactAsk, `Go on`, `Go\u2800on`, 1),
		"a run of combining marks":    strings.Replace(exactAsk, `Go on`, `Go\u0301\u0302\u0303 on`, 1),
		"not an object":               `[]`,
		"not JSON":                    `{"questions":`,
		"two values":                  exactAsk + exactAsk,
	} {
		if in == exactAsk {
			t.Fatalf("%s: the input didn't change", name)
		}
		if got := request("AskUserQuestion", json.RawMessage(in)); got.Exact {
			t.Errorf("%s is exact: %+v", name, got)
		}
	}
	// The limits themselves, and a description left out, are exact.
	for name, in := range map[string]string{
		"a question of 300":                          strings.Replace(exactAsk, `Run the tests again?`, long(300), 1),
		"a description of 300":                       strings.Replace(exactAsk, `Go on without them`, long(300), 1),
		"a label of 80":                              strings.Replace(exactAsk, `"label":"No"`, `"label":"`+long(80)+`"`, 1),
		"no description":                             strings.Replace(exactAsk, `,"description":"Go on without them"`, ``, 1),
		"no multiSelect":                             strings.Replace(exactAsk, `,"multiSelect":false`, ``, 1),
		"letters with marks":                         strings.Replace(exactAsk, `Go on`, `Allez-y, déjà`, 1),
		"two stacked marks":                          strings.Replace(exactAsk, `Go on`, `Go\u0301\u0302 on`, 1),
		"spaces around the JSON":                     " " + exactAsk + "\n",
		"six options":                                strings.Replace(exactAsk, `{"label":"No","description":"Go on without them"}`, `{"label":"a"},{"label":"b"},{"label":"c"},{"label":"d"},{"label":"e"}`, 1),
		"another header (exact, though not routine)": strings.Replace(exactAsk, `"header":"Routine"`, `"header":"Upload"`, 1),
	} {
		if got := request("AskUserQuestion", json.RawMessage(in)); !got.Exact {
			t.Errorf("%s isn't exact: %+v", name, got)
		}
	}
}

// C10, N1, P7: the running session's version is read from the end of its
// own transcript, never run for, and only a version the allow was checked
// on is known.
func TestAllowKnownReadsTheRunningVersion(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	os.Unsetenv("CLAUDE_CONFIG_DIR")
	dir := filepath.Join(ConfigDir(), "projects", "-x")
	os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "s.jsonl")
	write := func(lines ...string) string {
		os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
		return path
	}
	v := func(version string) string { return `{"type":"user","version":"` + version + `"}` }
	for version, want := range map[string]bool{"2.1.358": true, "2.1.359": true, "2.2.0": true, "3.0.0": true, "2.1.1000": true,
		"2.1.357": false, "2.1.316": false, "2.0.999": false, "1.9.9": false, "": false, "latest": false, "2.1": false, "2.1.358-beta": false, "v2.1.358": false, "2.1.358 ": false} {
		if got := (sessions{}).AllowKnown(write(`{"type":"session-owner"}`, v(version), `{"type":"last-prompt"}`)); got != want {
			t.Errorf("%q: known %v, want %v", version, got, want)
		}
	}
	// The last line that names one wins: a chat resumed on another version.
	if (sessions{}).AllowKnown(write(v("2.1.358"), v("2.1.300"), `{"type":"cost-state"}`)) {
		t.Error("an older version after a newer one is taken as known")
	}
	if !(sessions{}).AllowKnown(write(v("2.1.300"), v("2.1.358"))) {
		t.Error("a newer version after an older one isn't taken")
	}
	if (sessions{}).AllowKnown(write(`{"type":"session-owner"}`, `not json`)) {
		t.Error("a transcript that names none is known")
	}
	// Only Claude Code's own files, and never through a link.
	write(v("2.1.358"))
	outside := filepath.Join(home, "elsewhere.jsonl")
	os.WriteFile(outside, []byte(v("2.1.358")+"\n"), 0o600)
	link := filepath.Join(dir, "link.jsonl")
	os.Symlink(outside, link)
	for name, p := range map[string]string{"a file outside its folder": outside, "a link to one": link, "a folder": dir, "no file": filepath.Join(dir, "none.jsonl"), "a relative path": "s.jsonl", "nothing": ""} {
		if (sessions{}).AllowKnown(p) {
			t.Errorf("%s is known", name)
		}
	}
	// A long transcript: only its end is read, and its first line there is cut.
	big := strings.Repeat(v("2.1.100")+"\n", 20000)
	os.WriteFile(path, []byte(big+v("2.1.358")+"\n"), 0o600)
	if !(sessions{}).AllowKnown(path) {
		t.Error("the end of a long transcript isn't read")
	}
	// OwnTranscript goes by the session Claude Code names to what it runs.
	t.Setenv("CLAUDE_CODE_SESSION_ID", "11111111-1111-4111-8111-111111111111")
	own := filepath.Join(ConfigDir(), "projects", projectFolder(home), "11111111-1111-4111-8111-111111111111.jsonl")
	os.MkdirAll(filepath.Dir(own), 0o755)
	os.WriteFile(own, []byte(v("2.1.358")+"\n"), 0o600)
	if got := (sessions{}).OwnTranscript(home); got != own {
		t.Errorf("own transcript: %q, want %q", got, own)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "not-an-id")
	if got := (sessions{}).OwnTranscript(home); got != "" {
		t.Errorf("with no session id: %q", got)
	}
}
