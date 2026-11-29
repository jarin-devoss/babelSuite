package runner

import (
	"encoding/json"
	"fmt"

	"github.com/babelsuite/babelsuite/internal/logstream"
)

// loadReport is the JSON a traffic step exports. A load run reports the figures
// of the run at the top level; a scalability run has no single run, so it
// reports each of its probes and the load it sustained.
type loadReport struct {
	Step    string `json:"step"`
	Variant string `json:"variant"`
	Target  string `json:"target"`
	*LoadFigures
	SustainedUsers *int          `json:"sustained_users,omitempty"`
	Probes         []LoadFigures `json:"probes,omitempty"`
}

// LoadFigures is what one load run measured.
type LoadFigures struct {
	Requests        int                   `json:"requests"`
	Failures        int                   `json:"failures"`
	ErrorRate       float64               `json:"error_rate"`
	Dropped         int                   `json:"dropped"`
	PeakUsers       int                   `json:"peak_users"`
	DurationSeconds float64               `json:"duration_seconds"`
	AverageRPS      float64               `json:"average_rps"`
	PeakRPS         float64               `json:"peak_rps"`
	LatencyMs       loadLatencyReport     `json:"latency_ms"`
	Stages          []loadStageReport     `json:"stages"`
	Samplers        []loadSamplerReport   `json:"samplers"`
	Thresholds      []loadThresholdResult `json:"thresholds"`
}

type loadLatencyReport struct {
	Min float64 `json:"min"`
	Avg float64 `json:"avg"`
	Max float64 `json:"max"`
	P50 float64 `json:"p50"`
	P90 float64 `json:"p90"`
	P95 float64 `json:"p95"`
	P99 float64 `json:"p99"`
}

type loadStageReport struct {
	Stage           int               `json:"stage"`
	Users           int               `json:"users"`
	SpawnRate       float64           `json:"spawn_rate"`
	DurationSeconds float64           `json:"duration_seconds"`
	Requests        int               `json:"requests"`
	Failures        int               `json:"failures"`
	ErrorRate       float64           `json:"error_rate"`
	AverageRPS      float64           `json:"average_rps"`
	PeakRPS         float64           `json:"peak_rps"`
	LatencyMs       loadLatencyReport `json:"latency_ms"`
}

type loadSamplerReport struct {
	Name      string            `json:"name"`
	Requests  int               `json:"requests"`
	Failures  int               `json:"failures"`
	ErrorRate float64           `json:"error_rate"`
	LatencyMs loadLatencyReport `json:"latency_ms"`
}

// loadThresholdResult is one threshold a run was held to. Actual is missing when
// there was nothing to measure it from.
type loadThresholdResult struct {
	Metric  string   `json:"metric"`
	Sampler string   `json:"sampler,omitempty"`
	Op      string   `json:"op"`
	Value   float64  `json:"value"`
	Actual  *float64 `json:"actual,omitempty"`
	Passed  bool     `json:"passed"`
}

func newLoadReport(step StepSpec) loadReport {
	return loadReport{Step: step.Node.Name, Variant: step.Load.Variant, Target: step.Load.Target}
}

func newLoadFigures(summary loadSummary, thresholds []loadThresholdResult) LoadFigures {
	latency := func(l loadLatencySummary) loadLatencyReport {
		return loadLatencyReport{Min: l.MinMillis, Avg: l.AvgMillis, Max: l.MaxMillis, P50: l.P50Millis, P90: l.P90Millis, P95: l.P95Millis, P99: l.P99Millis}
	}
	report := LoadFigures{
		Requests:        summary.Requests,
		Failures:        summary.Failures,
		ErrorRate:       summary.ErrorRate,
		Dropped:         summary.Dropped,
		PeakUsers:       summary.PeakUsers,
		DurationSeconds: summary.ActualDuration.Seconds(),
		AverageRPS:      summary.AverageRPS,
		PeakRPS:         summary.PeakRPS,
		LatencyMs:       latency(summary.Latency),
		Stages:          make([]loadStageReport, 0, len(summary.Stages)),
		Samplers:        make([]loadSamplerReport, 0, len(summary.Samplers)),
		Thresholds:      append([]loadThresholdResult{}, thresholds...),
	}
	for _, stage := range summary.Stages {
		report.Stages = append(report.Stages, loadStageReport{
			Stage: stage.Index + 1, Users: stage.Users, SpawnRate: stage.SpawnRate,
			DurationSeconds: stage.ActualDuration.Seconds(), Requests: stage.Requests, Failures: stage.Failures,
			ErrorRate: stage.ErrorRate, AverageRPS: stage.AverageRPS, PeakRPS: stage.PeakRPS, LatencyMs: latency(stage.Latency),
		})
	}
	for _, sampler := range summary.Samplers {
		report.Samplers = append(report.Samplers, loadSamplerReport{
			Name: sampler.Name, Requests: sampler.Count, Failures: sampler.Failures,
			ErrorRate: sampler.ErrorRate, LatencyMs: latency(sampler.Latency),
		})
	}
	return report
}

func publishLoadReport(step StepSpec, report loadReport, emit func(logstream.Line)) {
	if len(step.ArtifactExports) == 0 {
		return
	}
	content, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		emit(line(step, "warn", fmt.Sprintf("[%s] The report could not be encoded: %v.", step.Node.Name, err)))
		return
	}
	publishStepReport(step, content, emit)
}
