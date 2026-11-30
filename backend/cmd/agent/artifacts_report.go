package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/babelsuite/babelsuite/internal/agent"
	"github.com/babelsuite/babelsuite/internal/logstream"
	"github.com/babelsuite/babelsuite/internal/runner"
)

// reportArtifact uploads one declared export's result to the control plane.
// A failure is logged, never failed back to the step: the step's own work
// passed or failed on its own merits, and the control plane shows the export
// as not collected when nothing of it arrives.
func reportArtifact(ctx context.Context, controlPlane *agent.ControlPlaneClient, jobID, agentID string, result runner.ArtifactResult, emit func(logstream.Line), stepName string) {
	if err := controlPlane.ReportArtifact(ctx, jobID, agentID, artifactResultToAgent(result)); err != nil {
		slog.Error("report artifact failed", "jobID", jobID, "export", result.Export, "error", err)
		emit(logstream.Line{Source: stepName, Level: "warn", Kind: "system",
			Text: fmt.Sprintf("[%s] Could not report %s to the control plane: %v.", stepName, result.Export, err)})
	}
}

// artifactResultToAgent turns the local backend's collected result into the
// shape ReportArtifact sends: the same fields, with the error as a string,
// since this crosses the wire.
func artifactResultToAgent(result runner.ArtifactResult) agent.ArtifactResult {
	out := agent.ArtifactResult{
		Export:       result.Export,
		Missing:      result.Missing,
		NotCollected: result.NotCollected,
	}
	if result.Err != nil {
		out.Err = result.Err.Error()
	}
	for _, file := range result.Files {
		out.Files = append(out.Files, agent.ArtifactFile{
			Path:      file.Path,
			Content:   file.Content,
			Truncated: file.Truncated,
		})
	}
	return out
}
