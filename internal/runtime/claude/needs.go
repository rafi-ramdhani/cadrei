package claude

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rafi-ramdhani/cadrei/internal/paths"
	"github.com/rafi-ramdhani/cadrei/internal/runtime"
)

// Needs checks what a crew needs from Claude Code, by reading files only.
func (Claude) Needs() runtime.NeedOps { return needOps{} }

type needOps struct{}

// Plugin looks name up in Claude Code's own list of installed plugins
// (plugins/installed_plugins.json in its config folder), whose entries
// are "<plugin>@<marketplace>": name matches a whole entry, or the plugin
// part of one. No list means no plugin was ever installed.
func (needOps) Plugin(name string) (bool, string, error) {
	fix := "claude plugin install " + name
	raw, err := os.ReadFile(filepath.Join(ConfigDir(), "plugins", "installed_plugins.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, fix, nil
	}
	if err != nil {
		return false, fix, err
	}
	var list struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return false, fix, errors.New("Claude Code's list of plugins isn't one cadrei can read")
	}
	for entry := range list.Plugins {
		if plugin, _, _ := strings.Cut(entry, "@"); entry == name || plugin == name {
			return true, fix, nil
		}
	}
	return false, fix, nil
}

// chromeExtension is the Claude in Chrome extension's id, the one Claude
// Code's own native messaging host lets in.
const chromeExtension = "fcoeoabgfenejglbffodgkkbkcdhcgfn"

// browserHelp is where Claude Code's docs say how to add the extension.
const browserHelp = "https://code.claude.com/docs/en/chrome"

// browserFolders are where Chrome and Edge keep their profiles, on macOS
// and on Linux. Each profile in one keeps its extensions in
// <profile>/Extensions/<id>.
func browserFolders() []string {
	home := paths.Home()
	var out []string
	for _, b := range []string{"Google/Chrome", "Microsoft Edge"} {
		out = append(out, filepath.Join(home, "Library", "Application Support", b))
	}
	for _, b := range []string{"google-chrome", "microsoft-edge"} {
		out = append(out, filepath.Join(home, ".config", b))
	}
	return out
}

// Browser looks for the extension's folder in any profile of Chrome or
// Edge. It says the extension is installed there, not that it's signed in
// or connected: only /chrome in a session shows that. With no browser
// folder at all it can't tell (the browser isn't installed, or keeps its
// profiles somewhere else).
//
// Not found isn't a firm no: other channels (Beta, Canary), Chromium, a
// snap or flatpak install, a profile folder of the user's own and an
// unpacked extension aren't looked at, and the caller says so.
func (needOps) Browser() (bool, string, error) {
	fix := "Add the Claude in Chrome extension to Chrome: " + browserHelp
	found := false
	for _, dir := range browserFolders() {
		profiles, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		found = true
		for _, p := range profiles {
			if st, err := os.Stat(filepath.Join(dir, p.Name(), "Extensions", chromeExtension)); err == nil && st.IsDir() {
				return true, fix, nil
			}
		}
	}
	if !found {
		return false, fix, errors.New("no Chrome or Edge profile folder was found on this machine")
	}
	return false, fix, nil
}
