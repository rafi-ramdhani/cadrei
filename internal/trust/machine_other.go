//go:build !windows && !darwin

package trust

import (
	"errors"
	"os"
)

// systemID is the id systemd or dbus gave this installation.
func systemID() (string, error) {
	for _, p := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		if raw, err := os.ReadFile(p); err == nil && len(raw) > 0 {
			return string(raw), nil
		}
	}
	return "", errors.New("no machine id file")
}
