package agent

import (
	"errors"
	"testing"
)

func submittedAndClaimed(t *testing.T, coordinator *Coordinator, exports ...ArtifactExport) StepRequest {
	t.Helper()
	submitted, err := coordinator.Submit(StepRequest{JobID: "run-1:report", ExecutionID: "run-1", BackendID: "vm-agent", ArtifactExports: exports})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if _, ok := coordinator.Claim("vm-agent"); !ok {
		t.Fatal("claim failed")
	}
	return submitted
}

func TestReportArtifactRefusesWhatIsNotTheClaimingAgent(t *testing.T) {
	coordinator := NewCoordinator(NewRegistry(nil), nil)
	defer coordinator.Close()
	submitted := submittedAndClaimed(t, coordinator, ArtifactExport{Path: "r.xml"})

	err := coordinator.ReportArtifact(submitted.JobID, "someone-else", ArtifactResult{Export: "r.xml"})
	if !errors.Is(err, ErrAssignmentClaimed) {
		t.Fatalf("err = %v, want ErrAssignmentClaimed", err)
	}
	if len(coordinator.Artifacts(submitted.JobID)) != 0 {
		t.Fatal("a report from the wrong agent was kept")
	}
}

func TestReportArtifactRefusesAJobNobodyClaimed(t *testing.T) {
	coordinator := NewCoordinator(NewRegistry(nil), nil)
	defer coordinator.Close()

	err := coordinator.ReportArtifact("no-such-job", "vm-agent", ArtifactResult{Export: "r.xml"})
	if !errors.Is(err, ErrAssignmentNotFound) {
		t.Fatalf("err = %v, want ErrAssignmentNotFound", err)
	}
}

func TestReportArtifactRefusesAnExportTheStepNeverDeclared(t *testing.T) {
	coordinator := NewCoordinator(NewRegistry(nil), nil)
	defer coordinator.Close()
	submitted := submittedAndClaimed(t, coordinator, ArtifactExport{Path: "r.xml"})

	err := coordinator.ReportArtifact(submitted.JobID, "vm-agent", ArtifactResult{Export: "other.json"})
	if !errors.Is(err, ErrArtifactNotDeclared) {
		t.Fatalf("err = %v, want ErrArtifactNotDeclared", err)
	}
}

func TestReportArtifactRefusesAFileOverTheLimit(t *testing.T) {
	coordinator := NewCoordinator(NewRegistry(nil), nil)
	defer coordinator.Close()
	submitted := submittedAndClaimed(t, coordinator, ArtifactExport{Path: "r.xml"})

	big := make([]byte, maxArtifactFileBytes+1)
	err := coordinator.ReportArtifact(submitted.JobID, "vm-agent", ArtifactResult{Export: "r.xml", Files: []ArtifactFile{{Path: "r.xml", Content: big}}})
	if !errors.Is(err, ErrArtifactTooLarge) {
		t.Fatalf("err = %v, want ErrArtifactTooLarge", err)
	}
}

func TestReportArtifactRefusesTheStepsExportsTogetherOverTheBudget(t *testing.T) {
	coordinator := NewCoordinator(NewRegistry(nil), nil)
	defer coordinator.Close()
	submitted := submittedAndClaimed(t, coordinator, ArtifactExport{Path: "a.xml"}, ArtifactExport{Path: "b.xml"}, ArtifactExport{Path: "c.xml"}, ArtifactExport{Path: "d.xml"})

	// a, b and c each report one file at the per-file limit — 30MB in all,
	// none of it individually too large.
	chunk := make([]byte, maxArtifactFileBytes)
	for _, export := range []string{"a.xml", "b.xml", "c.xml"} {
		if err := coordinator.ReportArtifact(submitted.JobID, "vm-agent", ArtifactResult{Export: export, Files: []ArtifactFile{{Path: export, Content: chunk}}}); err != nil {
			t.Fatalf("%s: %v", export, err)
		}
	}
	// d's own files are each within the per-file limit too (a glob export can
	// have several), but together with a/b/c they push the step 1 byte past
	// its 50MB total.
	err := coordinator.ReportArtifact(submitted.JobID, "vm-agent", ArtifactResult{Export: "d.xml", Files: []ArtifactFile{
		{Path: "d1", Content: chunk},
		{Path: "d2", Content: chunk},
		{Path: "d3", Content: []byte("x")},
	}})
	if !errors.Is(err, ErrArtifactBudgetExceeded) {
		t.Fatalf("err = %v, want ErrArtifactBudgetExceeded", err)
	}
}

func TestReportArtifactRefusesAfterTheJobIsComplete(t *testing.T) {
	coordinator := NewCoordinator(NewRegistry(nil), nil)
	defer coordinator.Close()
	submitted := submittedAndClaimed(t, coordinator, ArtifactExport{Path: "r.xml"})

	if err := coordinator.Complete(submitted.JobID, CompleteRequest{AgentID: "vm-agent"}); err != nil {
		t.Fatalf("complete: %v", err)
	}
	err := coordinator.ReportArtifact(submitted.JobID, "vm-agent", ArtifactResult{Export: "r.xml"})
	if !errors.Is(err, ErrAssignmentClosed) {
		t.Fatalf("err = %v, want ErrAssignmentClosed", err)
	}
}

// A report sent again for the same export replaces the one before it, rather
// than counting twice against the step's budget — an agent may retry a call
// the network dropped the reply to.
func TestReportArtifactReplacesARetriedExportRatherThanDoublingIt(t *testing.T) {
	coordinator := NewCoordinator(NewRegistry(nil), nil)
	defer coordinator.Close()
	submitted := submittedAndClaimed(t, coordinator, ArtifactExport{Path: "r.xml"})

	first := make([]byte, maxArtifactFileBytes)
	if err := coordinator.ReportArtifact(submitted.JobID, "vm-agent", ArtifactResult{Export: "r.xml", Files: []ArtifactFile{{Path: "r.xml", Content: first}}}); err != nil {
		t.Fatalf("first report: %v", err)
	}
	second := []byte("<testsuite/>")
	if err := coordinator.ReportArtifact(submitted.JobID, "vm-agent", ArtifactResult{Export: "r.xml", Files: []ArtifactFile{{Path: "r.xml", Content: second}}}); err != nil {
		t.Fatalf("retried report: %v", err)
	}
	results := coordinator.Artifacts(submitted.JobID)
	if len(results) != 1 || string(results[0].Files[0].Content) != string(second) {
		t.Fatalf("the retry did not replace the first report: %+v", results)
	}
}

// Artifacts returns one result per export, in order, once reported — exactly
// what the dispatcher hands to onArtifact before Cleanup removes the job.
func TestArtifactsReturnsEveryReportedExportInOrder(t *testing.T) {
	coordinator := NewCoordinator(NewRegistry(nil), nil)
	defer coordinator.Close()
	submitted := submittedAndClaimed(t, coordinator, ArtifactExport{Path: "b.xml"}, ArtifactExport{Path: "a.xml"})

	if err := coordinator.ReportArtifact(submitted.JobID, "vm-agent", ArtifactResult{Export: "b.xml", Missing: true}); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.ReportArtifact(submitted.JobID, "vm-agent", ArtifactResult{Export: "a.xml", Files: []ArtifactFile{{Path: "a.xml", Content: []byte("x")}}}); err != nil {
		t.Fatal(err)
	}
	results := coordinator.Artifacts(submitted.JobID)
	if len(results) != 2 || results[0].Export != "a.xml" || results[1].Export != "b.xml" {
		t.Fatalf("results = %+v", results)
	}

	coordinator.Cleanup(submitted.JobID)
	if got := coordinator.Artifacts(submitted.JobID); len(got) != 0 {
		t.Fatalf("Artifacts after Cleanup = %+v, want none", got)
	}
}

// A job with no reports at all, the only case an old agent — one that never
// calls ReportArtifact because it predates this feature — ever produces,
// returns nothing to deliver, not an error.
func TestArtifactsOfAJobWithNoReportsIsEmpty(t *testing.T) {
	coordinator := NewCoordinator(NewRegistry(nil), nil)
	defer coordinator.Close()
	submitted := submittedAndClaimed(t, coordinator, ArtifactExport{Path: "r.xml"})

	if got := coordinator.Artifacts(submitted.JobID); len(got) != 0 {
		t.Fatalf("Artifacts = %+v, want none", got)
	}
}
