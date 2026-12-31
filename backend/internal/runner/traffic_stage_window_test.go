package runner

import (
	"math"
	"testing"

	"github.com/babelsuite/babelsuite/internal/suites"
)

// reportOf feeds the cannon's counts through the same path a real run takes and
// returns what the step would report.
func reportOf(result *apisixTrafficResult, plan []suites.LoadStage) loadSummary {
	stats := newLoadStats()
	applyAPISIXResult(result, stats, plan)
	return stats.summary()
}

func TestStagePeakRPSIgnoresTheNeighbouringStage(t *testing.T) {
	// A quiet stage then a busy one, meeting at 3.4 s: second 3 holds the end of
	// the first and the start of the second, so neither stage may claim it.
	result := &apisixTrafficResult{
		State: "done", StartedAt: 1000, FinishedAt: 1006,
		Samplers:  map[string]*apisixSamplerResult{"root": {Count: 3600, Buckets: map[string]int{"10": 3600}}},
		PerSecond: map[string]int{"0": 100, "1": 100, "2": 100, "3": 900, "4": 900, "5": 900},
		Stages: []apisixStageResult{
			{Index: 0, Count: 300, StartedAt: 1000, FinishedAt: 1003.4, Buckets: map[string]int{"10": 300}},
			{Index: 1, Count: 2700, StartedAt: 1003.4, FinishedAt: 1006, Buckets: map[string]int{"10": 2700}},
		},
	}
	plan := []suites.LoadStage{{Users: 1}, {Users: 9}}

	summary := reportOf(result, plan)
	if got := summary.Stages[0].PeakRPS; got != 100 {
		t.Errorf("the quiet stage ran at 100/s, its peak says %v", got)
	}
	if got := summary.Stages[1].PeakRPS; got != 900 {
		t.Errorf("the busy stage ran at 900/s, its peak says %v", got)
	}
}

func TestStageRatesCoverTheDrainOfTheLastStage(t *testing.T) {
	// An overloaded open-model run: the stage plans 10 s, but 454 requests only
	// finish over 22 s because the target is slow. The rate they completed at is
	// about 20 a second, and the average may not be higher than the peak.
	perSecond := map[string]int{}
	for second := 0; second < 22; second++ {
		perSecond[itoaTest(second)] = 20
	}
	perSecond["0"] = 34 // the 454 total: 21 seconds of 20 and one of 34
	result := &apisixTrafficResult{
		State: "done", StartedAt: 1000, FinishedAt: 1022, Dropped: 147,
		Samplers:  map[string]*apisixSamplerResult{"root": {Count: 454, Buckets: map[string]int{"1000": 454}}},
		PerSecond: perSecond,
		Stages: []apisixStageResult{
			{Index: 0, Count: 454, StartedAt: 1000, FinishedAt: 1010, Buckets: map[string]int{"1000": 454}},
		},
	}

	stage := reportOf(result, []suites.LoadStage{{}}).Stages[0]
	if stage.AverageRPS > stage.PeakRPS {
		t.Errorf("the average (%.1f) cannot be above the peak (%.1f)", stage.AverageRPS, stage.PeakRPS)
	}
	if math.Abs(stage.AverageRPS-454.0/22) > 0.5 {
		t.Errorf("454 requests completed over 22 s is about 20.6/s, the stage says %.1f/s", stage.AverageRPS)
	}
}

func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for ; n > 0; n /= 10 {
		digits = string(rune('0'+n%10)) + digits
	}
	return digits
}
