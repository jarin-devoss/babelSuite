//go:build integration

package runner

import (
	"context"
	"strings"
	"testing"
)

// A rate above the old 100 a second runs, and arrives at the rate it asked for.
func TestIntegrationOpenModelRunsAboveTheOldCap(t *testing.T) {
	client := startSidecar(t)
	target := newCountingTarget(t)

	cfg := baseConfig("it-open-300", target.url(), apisixStageConfig{DurationS: 4})
	cfg.Model, cfg.Rate, cfg.MaxRate = "open", 300, 1000
	count, failures := total(runToEnd(t, client, cfg))
	if failures != 0 || count < 1100 || count > 1300 {
		t.Errorf("300 a second for 4 s should send about 1200 requests, got %d (%d failed)", count, failures)
	}
	if int64(count) != target.hits.Load() {
		t.Errorf("the cannon sent %d, the target received %d", count, target.hits.Load())
	}
}

// The limit the control plane sends is the one the cannon enforces.
func TestIntegrationCannonRefusesARateAboveTheLimitItWasGiven(t *testing.T) {
	client := startSidecar(t)
	target := newCountingTarget(t)

	cfg := baseConfig("it-open-over", target.url(), apisixStageConfig{DurationS: 2})
	cfg.Model, cfg.Rate, cfg.MaxRate = "open", 500, 200
	err := client.start(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "at most 200") {
		t.Fatalf("a rate of 500 against a limit of 200 must be refused, got %v", err)
	}
}
