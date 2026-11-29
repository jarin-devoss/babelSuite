// Package privatefile keeps the files that hold secrets readable by their owner
// only.
package privatefile

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"runtime"
)

// Mode is the permission of a file that holds secrets.
const Mode fs.FileMode = 0o600

// Write writes data to path, readable by its owner only, whether or not the
// file already existed with wider permissions.
func Write(path string, data []byte) error {
	if err := os.WriteFile(path, data, Mode); err != nil {
		return err
	}
	// The data is written. A file this process may write but not chmod (one
	// another user owns) must not turn every save into a failure.
	if _, err := Tighten(path); err != nil {
		slog.Warn("could not restrict a file that holds secrets", "file", path, "error", err)
	}
	return nil
}

// Secure tightens each file at start, saying which it changed. A failure is only
// reported: a read-only mount has its permissions set from outside.
func Secure(paths ...string) {
	for _, path := range paths {
		changed, err := Tighten(path)
		switch {
		case err != nil:
			slog.Warn("could not restrict a file that holds secrets", "file", path, "error", err)
		case changed:
			slog.Info("restricted a file that holds secrets to its owner", "file", path)
		}
	}
}

// Tighten removes group and other access from a file that has any, and reports
// whether it did. A missing file is left alone. Windows has no such bits.
func Tighten(path string) (bool, error) {
	if runtime.GOOS == "windows" {
		return false, nil
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode().Perm()&0o077 == 0 {
		return false, nil
	}
	return true, os.Chmod(path, Mode)
}
