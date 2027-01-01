package runner

import (
	"testing"

	"github.com/babelsuite/babelsuite/internal/suites"
)

func TestRunConfigCarriesTheServersRateLimit(t *testing.T) {
	t.Setenv("BABELSUITE_TRAFFIC_MAX_RPS", "2500")
	spec := &suites.LoadSpec{Variant: "traffic.open_model", ArrivalRate: 400}
	cfg := buildAPISIXConfig(spec, "id", resolvedTarget{URL: "http://t"}, nil)
	if cfg.MaxRate != 2500 {
		t.Errorf("the run must carry the server's limit, got %v", cfg.MaxRate)
	}
}
