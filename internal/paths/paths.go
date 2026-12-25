// SPDX-License-Identifier: GPL-3.0-only

// Package paths resolves file names typed in command lines.
package paths

import (
	"os"
	"path/filepath"
	"strings"
)

// Abs is the file a name refers to: a leading ~/ is in the home directory,
// a relative name in dir.
func Abs(name, dir string) string {
	if rest, ok := strings.CutPrefix(name, "~/"); ok {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, rest)
	}
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(dir, name)
}
