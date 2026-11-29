package runner

import (
	"fmt"
	"strings"

	"github.com/babelsuite/babelsuite/internal/logstream"
)

// publishStepReport hands a report to every export the step declares, so it
// shows in the execution view, and, on the Docker backend, writes it into the
// execution's workspace at the export's path, where a later step reads it. It is
// for the steps that run in the control plane, which have no container to write
// a file: without it their exports could never exist.
func publishStepReport(step StepSpec, content []byte, emit func(logstream.Line)) {
	results := make([]ArtifactResult, 0, len(step.ArtifactExports))
	for _, export := range step.ArtifactExports {
		exportPath := strings.TrimSpace(export.Path)
		results = append(results, ArtifactResult{
			Export: exportPath,
			Files:  []ArtifactFile{{Path: exportPath, Content: content}},
		})
	}
	deliverArtifacts(step, results)

	if step.BackendKind == "kubernetes" || step.BackendKind == "remote" {
		emit(line(step, "warn", fmt.Sprintf("[%s] The report was not written to the execution workspace: the control plane cannot write into the volume a %s backend gives its steps.", step.Node.Name, step.BackendKind)))
		return
	}
	for _, export := range step.ArtifactExports {
		if err := writeWorkspaceFile(step.ExecutionID, export.Path, content); err != nil {
			emit(line(step, "warn", fmt.Sprintf("[%s] The report was not written to the execution workspace at %s: %v.", step.Node.Name, export.Path, err)))
		}
	}
}
