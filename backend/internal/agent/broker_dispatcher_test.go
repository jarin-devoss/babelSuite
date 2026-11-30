package agent

import (
	"context"
	"errors"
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

// Dispatch checks only the one agent this backend is served by. Another
// agent declaring the device must not let the step through: the device is
// on a host this run never reaches.
func TestBrokerDispatcherChecksOnlyItsOwnBackendsAgent(t *testing.T) {
	registry := NewRegistry(nil)
	registry.Register(RegisterRequest{AgentID: "worker-1", Capabilities: []string{"service", "task"}})
	registry.Register(RegisterRequest{AgentID: "worker-2", Capabilities: DeviceCapabilities([]string{"gpu"})})
	coordinator := NewCoordinator(registry, nil)
	defer coordinator.Close()
	dispatcher := NewBrokerDispatcher("worker-1", registry, coordinator)

	err := dispatcher.Dispatch(context.Background(), StepRequest{
		JobID: "run-1:tests", ExecutionID: "run-1", BackendID: "worker-1",
		Node: StepNode{ID: "tests", Name: "tests", Kind: "test", Devices: []string{"gpu"}},
	}, func(logstream.Line) {}, nil)
	if err == nil {
		t.Fatal("dispatch succeeded, want it refused: worker-2's gpu is not reachable from the worker-1 backend")
	}
}

// gpu:2 is declared by the same capability as plain "gpu": a step may ask
// for a count, the agent declares having the device at all.
func TestBrokerDispatcherDeviceCountMatchesTheAgentsPlainCapability(t *testing.T) {
	registry := NewRegistry(nil)
	registry.Register(RegisterRequest{AgentID: "worker-1", Capabilities: DeviceCapabilities([]string{"gpu"})})
	coordinator := NewCoordinator(registry, nil)
	defer coordinator.Close()
	dispatcher := NewBrokerDispatcher("worker-1", registry, coordinator)

	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	err := dispatcher.Dispatch(ctx, StepRequest{
		JobID: "run-1:tests", ExecutionID: "run-1", BackendID: "worker-1",
		Node: StepNode{ID: "tests", Name: "tests", Kind: "test", Devices: []string{"gpu:2"}},
	}, func(logstream.Line) {}, nil)
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("dispatch = %v, want it to pass the device check and time out waiting for a claim", err)
	}
}

// A device the agent never declared is refused before the job is even
// submitted, regardless of what else it does declare.
func TestBrokerDispatcherRefusesAnUndeclaredDevice(t *testing.T) {
	registry := NewRegistry(nil)
	registry.Register(RegisterRequest{AgentID: "worker-1", Capabilities: DeviceCapabilities([]string{"gpu"})})
	coordinator := NewCoordinator(registry, nil)
	defer coordinator.Close()
	dispatcher := NewBrokerDispatcher("worker-1", registry, coordinator)

	err := dispatcher.Dispatch(context.Background(), StepRequest{
		JobID: "run-1:tests", ExecutionID: "run-1", BackendID: "worker-1",
		Node: StepNode{ID: "tests", Name: "tests", Kind: "test", Devices: []string{"gpu", "/dev/ttyUSB0"}},
	}, func(logstream.Line) {}, nil)
	if err == nil {
		t.Fatal("dispatch succeeded, want it refused: /dev/ttyUSB0 was never declared")
	}
}
