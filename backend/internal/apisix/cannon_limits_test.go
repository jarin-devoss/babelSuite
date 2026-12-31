package apisix

import (
	"fmt"
	"strings"
	"testing"

	"github.com/babelsuite/babelsuite/internal/suites/plan"
)

// The control plane sends its limit with every run, so the cannon's own figure
// only matters when a run arrives without one. It must still be the same figure,
// or a direct call would be held to a different limit than the server's.
func TestCannonDefaultRateMatchesTheServersDefault(t *testing.T) {
	want := fmt.Sprintf("local MAX_RATE    = %.0f ", plan.DefaultMaxLoadRequestRate)
	if !strings.Contains(TrafficCannonLua, want) {
		t.Fatalf("the cannon's default rate limit must be %.0f (plan.DefaultMaxLoadRequestRate); looked for %q", plan.DefaultMaxLoadRequestRate, want)
	}
}
