package runner

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// A run's workspace is a folder shared by every step's container, mounted
// read-write into each. A step can make a symlink in it — to a file anywhere
// on the host, or to a parent folder — and nothing stops its container from
// doing so. These helpers read and write that folder through os.Root, which
// refuses any path, including one reached through such a link, that would
// leave the folder; they return the same error a step's own container would
// hit trying to reach outside its own filesystem.

// openWorkspaceRoot opens dir so every read and write through it is confined
// to dir, even across a symlink a step's container left there.
func openWorkspaceRoot(dir string) (*os.Root, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open workspace: %w", err)
	}
	return root, nil
}

// cleanWorkspacePath turns a path as a suite or step declares it (which may
// carry a leading slash, backslashes, or "..") into the form os.Root accepts:
// cleaned as an absolute path first, so it can never climb above the
// workspace by its own "..", then made relative and given the OS's own
// separators. "" means the workspace itself, which no caller may address.
func cleanWorkspacePath(raw string) string {
	cleaned := path.Clean("/" + strings.TrimSpace(raw))
	return filepath.FromSlash(strings.TrimPrefix(cleaned, "/"))
}

// readWorkspaceFile reads name through root within the given budget, the same
// way os.ReadFile would, but refusing a path a symlink carries out of root.
func readWorkspaceFile(root *os.Root, name string, budget *int64) ([]byte, bool, error) {
	file, err := root.Open(name)
	if err != nil {
		return nil, false, err
	}
	defer file.Close()

	limit := int64(maxArtifactBytes)
	if *budget < limit {
		limit = *budget
	}
	content, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(content)) > limit {
		return nil, true, nil
	}
	*budget -= int64(len(content))
	return content, false, nil
}

// replaceWorkspaceFile writes content as a new regular file at name, through
// root. Whatever was at that exact path before — another run's leftover, or a
// link a step planted to redirect this write — is removed first, so this call
// always produces a fresh file and never writes through an existing link,
// inside the workspace or out of it.
func replaceWorkspaceFile(root *os.Root, name string, content []byte, perm fs.FileMode) error {
	if dir := filepath.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(content)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}
