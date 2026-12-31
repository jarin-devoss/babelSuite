package plan

import (
	"strings"
	"testing"

	"github.com/babelsuite/babelsuite/internal/suites/model"
)

func openSpec(rate float64) *model.LoadSpec {
	return &model.LoadSpec{Variant: "traffic.open_model", Target: "http://svc:8080", ArrivalRate: rate}
}

func TestRateLimitDefaultsWhenTheServerSetsNone(t *testing.T) {
	t.Setenv(TrafficMaxRPSEnv, "")
	if got := MaxLoadRequestRate(); got != DefaultMaxLoadRequestRate {
		t.Fatalf("limit = %v, want the default %v", got, DefaultMaxLoadRequestRate)
	}
	if err := Validate(openSpec(DefaultMaxLoadRequestRate)); err != nil {
		t.Errorf("a rate at the limit must be allowed: %v", err)
	}
	if err := Validate(openSpec(DefaultMaxLoadRequestRate + 1)); err == nil {
		t.Error("a rate above the limit must be refused")
	}
}

func TestRateLimitIsRaisedByTheServerSetting(t *testing.T) {
	t.Setenv(TrafficMaxRPSEnv, "5000")
	if got := MaxLoadRequestRate(); got != 5000 {
		t.Fatalf("limit = %v, want 5000", got)
	}
	if err := Validate(openSpec(3000)); err != nil {
		t.Errorf("3000/s is under the server's limit of 5000: %v", err)
	}
	err := Validate(openSpec(6000))
	if err == nil || !strings.Contains(err.Error(), "5000") || !strings.Contains(err.Error(), TrafficMaxRPSEnv) {
		t.Errorf("a refusal must name the limit and the setting that changes it, got %v", err)
	}
}

func TestRateLimitIgnoresASettingItCannotUse(t *testing.T) {
	for _, raw := range []string{"abc", "0", "-5", "NaN"} {
		t.Setenv(TrafficMaxRPSEnv, raw)
		if got := MaxLoadRequestRate(); got != DefaultMaxLoadRequestRate {
			t.Errorf("%q: limit = %v, want the default %v", raw, got, DefaultMaxLoadRequestRate)
		}
	}
}
