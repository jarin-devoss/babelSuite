package runner

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

const (
	// maxArtifactBytes is the most one artifact file may hold. A larger file is
	// reported as truncated and not read, so nothing parses half a document.
	maxArtifactBytes = 10 * 1024 * 1024
	// maxArtifactFiles is how many files one glob export collects.
	maxArtifactFiles = 50
	// maxStepArtifactBytes is the most a step's exports may hold in all.
	maxStepArtifactBytes = 50 * 1024 * 1024
)

// MaxArtifactBytes mirrors maxArtifactBytes, exported so another package —
// the HTTP body limit on the agent's artifact-report route, in particular —
// can size itself to match it without duplicating the number.
const MaxArtifactBytes = maxArtifactBytes

// ArtifactFile is one file a step's export matched.
type ArtifactFile struct {
	Path    string
	Content []byte
	// Truncated is set when the file, or the step's budget, was too large to
	// read. Content is then empty.
	Truncated bool
}

// ArtifactResult is what a backend found for one declared export after the
// step's container finished. Every declared export is reported, whether or not
// its on= trigger matches: the control plane decides what to keep once it knows
// the step's final status, which a log check can change after the container
// has exited.
type ArtifactResult struct {
	// Export is the path or glob as the suite declared it.
	Export string
	// Files are the matched files in lexical order. Empty when Missing, Err or
	// NotCollected is set.
	Files []ArtifactFile
	// Missing is set when no file matched.
	Missing bool
	// Err is a read error other than a file that does not exist.
	Err error
	// NotCollected is set by a backend that cannot read files from where the
	// step ran, and says why.
	NotCollected string
}

// collectMountArtifacts reads every declared export from the host-side mount of
// the step's workspace. A path is cleaned and checked to stay inside the mount;
// glob patterns (*, ?, [) match every file, up to the limits above.
func collectMountArtifacts(mountDir string, exports []ArtifactExport) []ArtifactResult {
	results := make([]ArtifactResult, 0, len(exports))
	budget := int64(maxStepArtifactBytes)
	for _, export := range exports {
		results = append(results, collectMountArtifact(mountDir, strings.TrimSpace(export.Path), &budget))
	}
	return results
}

func collectMountArtifact(mountDir, exportPath string, budget *int64) ArtifactResult {
	result := ArtifactResult{Export: exportPath}

	relative := cleanWorkspacePath(exportPath)
	if relative == "" || relative == "." {
		result.Err = fmt.Errorf("artifact path %q is the workspace itself", exportPath)
		return result
	}

	root, err := openWorkspaceRoot(mountDir)
	if err != nil {
		result.Err = err
		return result
	}
	defer root.Close()

	// Glob only lists directory entries under mountDir; it never opens or
	// reads one, so it needs no root. Every match it finds is then read back
	// through root, which is what refuses one a step's symlink carries
	// outside the workspace.
	pattern := filepath.Join(mountDir, relative)
	prefix := filepath.Clean(mountDir) + string(filepath.Separator)
	matches := []string{pattern}
	if strings.ContainsAny(exportPath, "*?[") {
		found, err := filepath.Glob(pattern)
		if err != nil {
			result.Err = fmt.Errorf("artifact glob %q: %w", exportPath, err)
			return result
		}
		matches = found
	}

	for _, match := range matches {
		if !strings.HasPrefix(match+string(filepath.Separator), prefix) {
			result.Err = fmt.Errorf("artifact glob match %q escapes the workspace", match)
			return result
		}
		matchRelative := strings.TrimPrefix(match, prefix)
		name := filepath.ToSlash(matchRelative)

		info, err := root.Stat(matchRelative)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			// A link this match carries outside the workspace, or enough
			// ".."s to do the same: never followed, and reported as what it
			// is rather than as a file that simply is not there.
			result.Err = fmt.Errorf("artifact path %q: %w", exportPath, err)
			return result
		}
		if info.IsDir() {
			if !strings.ContainsAny(exportPath, "*?[") {
				result.Err = fmt.Errorf("artifact path %q is a directory, not a file", exportPath)
				return result
			}
			continue
		}

		if len(result.Files) >= maxArtifactFiles {
			result.Files = append(result.Files, ArtifactFile{Path: name, Truncated: true})
			continue
		}
		content, truncated, err := readWorkspaceFile(root, matchRelative, budget)
		if err != nil {
			result.Err = err
			result.Files = nil
			return result
		}
		result.Files = append(result.Files, ArtifactFile{Path: name, Content: content, Truncated: truncated})
	}

	if len(result.Files) == 0 {
		result.Missing = true
	}
	return result
}

// notCollectedResults reports every declared export as one a backend could not
// read, for backends whose steps run where the control plane cannot see files.
func notCollectedResults(exports []ArtifactExport, reason string) []ArtifactResult {
	results := make([]ArtifactResult, 0, len(exports))
	for _, export := range exports {
		results = append(results, ArtifactResult{Export: strings.TrimSpace(export.Path), NotCollected: reason})
	}
	return results
}

// deliverArtifacts hands each result to the step's OnArtifact callback.
func deliverArtifacts(step StepSpec, results []ArtifactResult) {
	if step.OnArtifact == nil {
		return
	}
	for _, result := range results {
		step.OnArtifact(result)
	}
}
