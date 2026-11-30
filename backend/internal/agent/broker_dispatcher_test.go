package agent

import (
	"context"
	"testing"
	"time"

	"github.com/babelsuite/babelsuite/internal/logstream"
)

// Dispatch hands onArtifact one result per export the agent reported, before
// it returns — fetched while the job still exists, ahead of the Cleanup it
// defers.
func TestBrokerDispatcherDeliversWhatTheAgentReported(t *testing.T) {
	registry := NewRegistry(nil)
	coordinator := NewCoordinator(registry, nil)
	defer coordinator.Close()
	dispatcher := NewBrokerDispatcher("worker-1", registry, coordinator)

	go func() {
		for {
			if assignment, ok := coordinator.Claim("worker-1"); ok {
				_ = coordinator.ReportArtifact(assignment.JobID, "worker-1", ArtifactResult{
					Export: "reports/junit.xml",
					Files:  []ArtifactFile{{Path: "reports/junit.xml", Content: []byte("<testsuite/>")}},
				})
				_ = coordinator.Complete(assignment.JobID, CompleteRequest{AgentID: "worker-1"})
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()

	var delivered []ArtifactResult
	err := dispatcher.Dispatch(context.Background(), StepRequest{
		JobID: "run-1:tests", ExecutionID: "run-1", BackendID: "worker-1",
		Node:            StepNode{ID: "tests", Name: "tests", Kind: "test"},
		ArtifactExports: []ArtifactExport{{Path: "reports/junit.xml"}},
	}, func(logstream.Line) {}, func(result ArtifactResult) {
		delivered = append(delivered, result)
	})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if len(delivered) != 1 || delivered[0].Export != "reports/junit.xml" || string(delivered[0].Files[0].Content) != "<testsuite/>" {
		t.Fatalf("delivered = %+v", delivered)
	}
}

// An agent that completes a job without ever calling ReportArtifact — an
// older agent that predates this feature, or simply one with nothing to
// report — leaves onArtifact uncalled: Dispatch has nothing to deliver, and
// says so by calling it zero times rather than with an empty placeholder.
func TestBrokerDispatcherCallsNoArtifactWhenTheAgentReportedNone(t *testing.T) {
	registry := NewRegistry(nil)
	coordinator := NewCoordinator(registry, nil)
	defer coordinator.Close()
	dispatcher := NewBrokerDispatcher("worker-1", registry, coordinator)

	go func() {
		for {
			if assignment, ok := coordinator.Claim("worker-1"); ok {
				_ = coordinator.Complete(assignment.JobID, CompleteRequest{AgentID: "worker-1"})
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()

	calls := 0
	err := dispatcher.Dispatch(context.Background(), StepRequest{
		JobID: "run-1:tests", ExecutionID: "run-1", BackendID: "worker-1",
		Node:            StepNode{ID: "tests", Name: "tests", Kind: "test"},
		ArtifactExports: []ArtifactExport{{Path: "reports/junit.xml"}},
	}, func(logstream.Line) {}, func(ArtifactResult) {
		calls++
	})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	if calls != 0 {
		t.Fatalf("onArtifact was called %d times, want 0", calls)
	}
}
