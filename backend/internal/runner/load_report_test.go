package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/babelsuite/babelsuite/internal/logstream"
	"github.com/babelsuite/babelsuite/internal/suites"
)

// loadReportStep is a traffic step with one export, and where its report lands.
func loadReportStep(t *testing.T, delivered *[]ArtifactResult) StepSpec {
	t.Helper()
	executionID := "load-report-" + filepath.Base(t.TempDir())
	t.Cleanup(func() { _ = os.RemoveAll(ExecutionWorkspaceDir(executionID)) })
	return StepSpec{
		ExecutionID:     executionID,
		Node:            StepNode{ID: "load", Name: "checkout-load", Kind: "traffic", Variant: "traffic.baseline"},
		Load:            &suites.LoadSpec{Variant: "traffic.baseline", Target: "http://api:8080"},
		ArtifactExports: []ArtifactExport{{Path: "reports/load.json", On: "always"}},
		OnArtifact:      func(result ArtifactResult) { *delivered = append(*delivered, result) },
	}
}

func recordedStats(failed int) *loadStats {
	stats := newLoadStats()
	for i := range 10 {
		stats.recordResult("pay", 20+i, i < failed, 0, time.Now())
	}
	stats.FinishedAt = stats.StartedAt.Add(2 * time.Second)
	return stats
}

func decodeLoadReport(t *testing.T, content []byte) loadReport {
	t.Helper()
	var report loadReport
	if err := json.Unmarshal(content, &report); err != nil {
		t.Fatalf("the report is not JSON: %v\n%s", err, content)
	}
	if report.LoadFigures == nil {
		t.Fatalf("the report has no run figures:\n%s", content)
	}
	return report
}

func TestTrafficStepExportsItsLoadReport(t *testing.T) {
	var delivered []ArtifactResult
	step := loadReportStep(t, &delivered)

	if err := finalizeLoadStep(step, func(logstream.Line) {}, recordedStats(0)); err != nil {
		t.Fatalf("a run with no failures must pass: %v", err)
	}

	if len(delivered) != 1 || delivered[0].Export != "reports/load.json" || len(delivered[0].Files) != 1 {
		t.Fatalf("delivered = %+v", delivered)
	}
	report := decodeLoadReport(t, delivered[0].Files[0].Content)
	if report.Step != "checkout-load" || report.Target != "http://api:8080" || report.Requests != 10 || report.Failures != 0 {
		t.Fatalf("report = %+v", report)
	}
	if len(report.Samplers) != 1 || report.Samplers[0].Name != "pay" || report.Samplers[0].Requests != 10 || report.LatencyMs.Max <= 0 {
		t.Fatalf("samplers or latency are missing: %+v", report.LoadFigures)
	}
	if len(report.Thresholds) != 1 || report.Thresholds[0].Metric != "http.error_rate" || !report.Thresholds[0].Passed {
		t.Fatalf("thresholds = %+v", report.Thresholds)
	}
	written, err := os.ReadFile(filepath.Join(ExecutionWorkspaceDir(step.ExecutionID), "reports", "load.json"))
	if err != nil || len(written) == 0 {
		t.Fatalf("the report must be in the workspace for later steps: %v", err)
	}
}

// A run that misses its threshold is the one whose figures are wanted most.
func TestTrafficReportIsExportedWhenAThresholdFails(t *testing.T) {
	var delivered []ArtifactResult
	step := loadReportStep(t, &delivered)
	step.Load.Thresholds = []suites.LoadThreshold{
		{Metric: "http.p95_ms", Op: "<=", Value: 1},
		{Metric: "http.p95_ms", Op: "<=", Value: 5, Sampler: "never-sent"},
	}

	if err := finalizeLoadStep(step, func(logstream.Line) {}, recordedStats(3)); err == nil {
		t.Fatal("a missed threshold must fail the step")
	}

	if len(delivered) != 1 {
		t.Fatalf("delivered = %+v", delivered)
	}
	report := decodeLoadReport(t, delivered[0].Files[0].Content)
	byKey := map[string]loadThresholdResult{}
	for _, threshold := range report.Thresholds {
		byKey[threshold.Metric+"/"+threshold.Sampler] = threshold
	}
	if got := byKey["http.p95_ms/"]; got.Passed || got.Actual == nil || *got.Actual <= 1 {
		t.Fatalf("the missed latency threshold must show what was measured: %+v", got)
	}
	if got := byKey["http.p95_ms/never-sent"]; got.Passed || got.Actual != nil {
		t.Fatalf("a threshold with nothing to measure must not pass or invent a value: %+v", got)
	}
	if got := byKey["http.error_rate/"]; got.Passed || got.Actual == nil || *got.Actual != 0.3 {
		t.Fatalf("error rate = %+v", got)
	}
}
