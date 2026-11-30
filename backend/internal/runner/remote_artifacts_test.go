package runner

import (
	"context"
	"testing"

	"github.com/babelsuite/babelsuite/internal/agent"
	"github.com/babelsuite/babelsuite/internal/logstream"
)

// reportingDispatcher stands in for an agent: it calls onArtifact with the
// results it is configured to report, exactly as BrokerDispatcher does once
// the real agent has sent them, and runs no step of its own.
type reportingDispatcher struct {
	reports []agent.ArtifactResult
}

func (d *reportingDispatcher) IsAvailable(context.Context) bool { return true }

func (d *reportingDispatcher) Dispatch(_ context.Context, _ agent.StepRequest, _ func(logstream.Line), onArtifact func(agent.ArtifactResult)) error {
	for _, result := range d.reports {
		onArtifact(result)
	}
	return nil
}

// Every export the agent reported is delivered as that report, masked and
// summarised exactly as the local backend's own reports are; an export the
// agent never mentions falls back to "not collected" rather than being
// silently left out.
func TestRemoteDeliversWhatTheAgentReportedAndNotCollectedForTheRest(t *testing.T) {
	t.Parallel()

	dispatcher := &reportingDispatcher{reports: []agent.ArtifactResult{
		{Export: "reports/junit.xml", Files: []agent.ArtifactFile{{Path: "reports/junit.xml", Content: []byte("<testsuite/>")}}},
	}}
	remote := NewRemote(RemoteConfig{BackendConfig: BackendConfig{ID: "remote-agent"}, Dispatcher: dispatcher})

	var delivered []ArtifactResult
	step := StepSpec{
		ExecutionID: "run-1",
		Node:        StepNode{ID: "tests", Name: "tests", Kind: "test", Image: "alpine", Commands: []string{"true"}},
		ArtifactExports: []ArtifactExport{
			{Path: "reports/junit.xml"},
			{Path: "reports/coverage.xml"},
		},
		OnArtifact: func(result ArtifactResult) { delivered = append(delivered, result) },
	}
	if err := remote.Run(context.Background(), step, func(logstream.Line) {}); err != nil {
		t.Fatalf("run: %v", err)
	}

	if len(delivered) != 2 {
		t.Fatalf("delivered = %+v, want 2 results", delivered)
	}
	byExport := map[string]ArtifactResult{}
	for _, result := range delivered {
		byExport[result.Export] = result
	}
	reported, ok := byExport["reports/junit.xml"]
	if !ok || len(reported.Files) != 1 || string(reported.Files[0].Content) != "<testsuite/>" {
		t.Fatalf("the reported export was not delivered as reported: %+v", reported)
	}
	unreported, ok := byExport["reports/coverage.xml"]
	if !ok || unreported.NotCollected == "" {
		t.Fatalf("the export the agent never mentioned must fall back to not collected, got %+v", unreported)
	}
}

// An agent that reports nothing at all — the behaviour of one from before
// this feature existed — still gets every export marked not collected, the
// same as today, rather than Dispatch failing or delivering nothing.
func TestRemoteFallsBackToNotCollectedWhenTheAgentReportsNothing(t *testing.T) {
	t.Parallel()

	dispatcher := &reportingDispatcher{}
	remote := NewRemote(RemoteConfig{BackendConfig: BackendConfig{ID: "remote-agent"}, Dispatcher: dispatcher})

	var delivered []ArtifactResult
	step := StepSpec{
		ExecutionID:     "run-1",
		Node:            StepNode{ID: "tests", Name: "tests", Kind: "test", Image: "alpine", Commands: []string{"true"}},
		ArtifactExports: []ArtifactExport{{Path: "reports/junit.xml"}},
		OnArtifact:      func(result ArtifactResult) { delivered = append(delivered, result) },
	}
	if err := remote.Run(context.Background(), step, func(logstream.Line) {}); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(delivered) != 1 || delivered[0].NotCollected == "" {
		t.Fatalf("delivered = %+v, want one not-collected result", delivered)
	}
}
