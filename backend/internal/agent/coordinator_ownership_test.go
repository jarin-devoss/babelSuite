package agent

import "testing"

// AgentOwnsExecution is what the mock relay checks so a request reaches only
// the execution its own agent is running: the agent that claimed one of its
// steps owns it, another agent does not, and completing every step forgets
// it, as it does for a run nobody ever claimed.
func TestAgentOwnsExecution(t *testing.T) {
	coordinator := NewCoordinator(NewRegistry(nil), nil)
	defer coordinator.Close()

	submitted, err := coordinator.Submit(StepRequest{JobID: "run-1:service", ExecutionID: "run-1", BackendID: "worker-1"})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if coordinator.AgentOwnsExecution("worker-1", "run-1") {
		t.Fatal("an unclaimed step must not already be owned")
	}
	if _, ok := coordinator.Claim("worker-1"); !ok {
		t.Fatal("claim failed")
	}

	if !coordinator.AgentOwnsExecution("worker-1", "run-1") {
		t.Error("the agent that claimed the step should own its execution")
	}
	if coordinator.AgentOwnsExecution("worker-2", "run-1") {
		t.Error("another agent must not own this execution")
	}
	if coordinator.AgentOwnsExecution("worker-1", "run-2") {
		t.Error("the agent owns this execution only, not another one")
	}

	if err := coordinator.Complete(submitted.JobID, CompleteRequest{AgentID: "worker-1"}); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if coordinator.AgentOwnsExecution("worker-1", "run-1") {
		t.Error("a completed step's execution is no longer owned")
	}
}
