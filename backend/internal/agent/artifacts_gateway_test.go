package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The ControlPlaneClient's ReportArtifact, used through the real gateway
// route, reaches the coordinator and the result is there to collect — the
// same path a remote agent's upload takes.
func TestControlPlaneClientReportsAnArtifactThroughTheGateway(t *testing.T) {
	registry := NewRegistry(nil)
	coordinator := NewCoordinator(registry, nil)
	server := httptest.NewServer(NewGateway(registry, coordinator, "agents-only"))
	defer server.Close()

	submitted, err := coordinator.Submit(StepRequest{
		JobID: "run-1:tests", ExecutionID: "run-1", BackendID: "worker-1", LeaseTTL: 2 * time.Second,
		Node:            StepNode{ID: "tests", Name: "tests", Kind: "test"},
		ArtifactExports: []ArtifactExport{{Path: "reports/junit.xml"}},
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if _, ok := coordinator.Claim("worker-1"); !ok {
		t.Fatal("claim failed")
	}

	client := NewControlPlaneClient(server.URL, server.Client(), "agents-only")
	if err := client.ReportArtifact(context.Background(), submitted.JobID, "worker-1", ArtifactResult{
		Export: "reports/junit.xml",
		Files:  []ArtifactFile{{Path: "reports/junit.xml", Content: []byte("<testsuite/>")}},
	}); err != nil {
		t.Fatalf("report artifact: %v", err)
	}

	results := coordinator.Artifacts(submitted.JobID)
	if len(results) != 1 || results[0].Export != "reports/junit.xml" || string(results[0].Files[0].Content) != "<testsuite/>" {
		t.Fatalf("results = %+v", results)
	}
}

// Without the agent's shared secret, the route refuses the upload the same
// way every other job route does — it never trusts a bare job id and agent
// id alone.
func TestReportArtifactRouteRequiresTheAgentSecret(t *testing.T) {
	registry := NewRegistry(nil)
	coordinator := NewCoordinator(registry, nil)
	server := httptest.NewServer(NewGateway(registry, coordinator, "agents-only"))
	defer server.Close()

	submitted, err := coordinator.Submit(StepRequest{
		JobID: "run-1:tests", ExecutionID: "run-1", BackendID: "worker-1", LeaseTTL: 2 * time.Second,
		Node:            StepNode{ID: "tests", Name: "tests", Kind: "test"},
		ArtifactExports: []ArtifactExport{{Path: "reports/junit.xml"}},
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if _, ok := coordinator.Claim("worker-1"); !ok {
		t.Fatal("claim failed")
	}

	client := NewControlPlaneClient(server.URL, server.Client(), "") // no secret
	err = client.ReportArtifact(context.Background(), submitted.JobID, "worker-1", ArtifactResult{Export: "reports/junit.xml"})
	if err == nil {
		t.Fatal("the upload was accepted with no secret")
	}
	if len(coordinator.Artifacts(submitted.JobID)) != 0 {
		t.Fatal("an unauthenticated upload was kept")
	}
}

// A payload for an export the step never declared is a 400, not a 404 —
// distinct from a job that genuinely does not exist.
func TestReportArtifactRouteRejectsAnUndeclaredExportWithBadRequest(t *testing.T) {
	registry := NewRegistry(nil)
	coordinator := NewCoordinator(registry, nil)
	server := httptest.NewServer(NewGateway(registry, coordinator, ""))
	defer server.Close()

	submitted, err := coordinator.Submit(StepRequest{
		JobID: "run-1:tests", ExecutionID: "run-1", BackendID: "worker-1", LeaseTTL: 2 * time.Second,
		Node:            StepNode{ID: "tests", Name: "tests", Kind: "test"},
		ArtifactExports: []ArtifactExport{{Path: "reports/junit.xml"}},
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if _, ok := coordinator.Claim("worker-1"); !ok {
		t.Fatal("claim failed")
	}

	body, err := json.Marshal(ReportArtifactRequest{AgentID: "worker-1", Result: ArtifactResult{Export: "not-declared.json"}})
	if err != nil {
		t.Fatal(err)
	}
	response, err := server.Client().Post(server.URL+"/api/v1/agent-control/jobs/"+submitted.JobID+"/artifacts", "application/json",
		bytes.NewReader(body))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.StatusCode)
	}
}
