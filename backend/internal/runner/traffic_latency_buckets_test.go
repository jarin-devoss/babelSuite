package runner

import "testing"

// The cannon rounds in Lua and the control plane in Go, and the two have to land
// on the same bucket. These pairs were checked against the cannon's own
// function, run in the sidecar's interpreter.
func TestLatencyBucketsRoundToTheNearestStep(t *testing.T) {
	for ms, want := range map[int]int{
		0: 0, 99: 99, 100: 100, 104: 100, 105: 110, 106: 110,
		194: 190, 195: 200, 196: 200, 199: 200, 200: 200,
		994: 990, 995: 1000, 999: 1000, 1000: 1000, 1049: 1000, 1050: 1100,
		9949: 9900, 9950: 10000, 9999: 10000, 10499: 10000, 10500: 11000, 59760: 60000,
	} {
		if got := bucketLatencyMs(ms); got != want {
			t.Errorf("bucketLatencyMs(%d) = %d, want %d", ms, got, want)
		}
	}
}

func TestAPercentileIsNotReportedBelowTheRequestsThatMadeIt(t *testing.T) {
	// Every request took 199 ms. Rounding down said 190, which no request did.
	var buckets latencyBuckets
	for i := 0; i < 100; i++ {
		buckets.addMs(199)
	}
	if got := buckets.percentile(95); got != 200 {
		t.Errorf("p95 of 199 ms requests = %v, want 200", got)
	}
}
