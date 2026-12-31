//go:build integration

package runner

import "testing"

// A request that takes 196 ms is a 200 ms request, not a 190 ms one.
func TestIntegrationLatencyBucketsRoundToTheNearestStep(t *testing.T) {
	client := startSidecar(t)
	target := newCountingTarget(t)

	cfg := baseConfig("it-round", target.url(), apisixStageConfig{Users: 1, SpawnRate: 1, DurationS: 3})
	cfg.Users[0].Tasks[0].Path = "/slow?ms=196"
	result := runToEnd(t, client, cfg)

	buckets := result.Samplers["root"].Buckets
	if buckets["200"] == 0 {
		t.Fatalf("196 ms requests belong in the 200 ms bucket, got %v", buckets)
	}
	if buckets["190"] != 0 {
		t.Errorf("no request was as quick as 190 ms, but the 190 ms bucket holds %d: %v", buckets["190"], buckets)
	}
}
