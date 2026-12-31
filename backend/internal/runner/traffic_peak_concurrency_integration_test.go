//go:build integration

package runner

import "testing"

// 20 arrivals a second that each take half a second keep about 10 in flight.
// The open model used to report none.
func TestIntegrationOpenModelReportsItsPeakConcurrency(t *testing.T) {
	client := startSidecar(t)
	target := newCountingTarget(t)

	cfg := baseConfig("it-open-peak", target.url(), apisixStageConfig{DurationS: 4})
	cfg.Model, cfg.Rate = "open", 20
	cfg.Users[0].Tasks[0].Path = "/slow?ms=500"
	result := runToEnd(t, client, cfg)

	if result.PeakUsers < 8 || result.PeakUsers > 13 {
		t.Errorf("20 a second at 500 ms each is about 10 in flight, the run reports a peak of %d", result.PeakUsers)
	}
}
