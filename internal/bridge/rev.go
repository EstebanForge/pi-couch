// Package bridge reads the installed pi-couch bridge extension's
// revision so diagnostics can flag agents still running old code.
package bridge

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

// InstalledPath is where the bridge extension is symlinked or copied.
func InstalledPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".pi", "agent", "extensions", "pi-couch-bridge.ts"), nil
}

var revPattern = regexp.MustCompile(`(?m)^\s*(?:export\s+)?const\s+BRIDGE_REV\s*=\s*"([^"]+)"`)

// Rev reads BRIDGE_REV from the installed bridge file, following the
// symlink. It does not run or import the extension.
func Rev() (string, error) {
	path, err := InstalledPath()
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	m := revPattern.FindSubmatch(raw)
	if len(m) != 2 {
		return "", errors.New("bridge: BRIDGE_REV not found in " + path)
	}
	return string(m[1]), nil
}
