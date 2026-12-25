//go:build !windows

package trust

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Machine is this machine's own id, as an entry names it: a digest of the
// system's id, so the id itself is in no file of cadrei's. An entry copied
// to another machine (a synced folder, a dotfiles repo) doesn't match.
var Machine = func() (string, error) {
	raw, err := systemID()
	raw = strings.TrimSpace(raw)
	if err != nil || raw == "" {
		return "", errors.New("no machine id")
	}
	sum := sha256.Sum256([]byte("cadrei trust\x00" + raw))
	return hex.EncodeToString(sum[:16]), nil
}

// accountHome is the home folder the system has for this user, whatever
// HOME says. Go's own lookup reads the account files; on a Mac, where
// users aren't in them, a build without cgo asks id, by its full path.
var accountHome = func() (string, error) {
	uid := strconv.Itoa(os.Getuid())
	if u, err := user.LookupId(uid); err == nil && u.HomeDir != "" {
		return u.HomeDir, nil
	}
	if runtime.GOOS != "darwin" {
		return "", errors.New("no account for this user")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/id", "-P", uid)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	// name:password:uid:gid:class:change:expire:gecos:home:shell
	f := strings.Split(strings.TrimSpace(string(out)), ":")
	if len(f) < 10 || f[2] != uid || !strings.HasPrefix(f[len(f)-2], "/") {
		return "", errors.New("no account for this user")
	}
	return f[len(f)-2], nil
}
