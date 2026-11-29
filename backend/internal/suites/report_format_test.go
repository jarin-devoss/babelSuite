package suites

import (
	"strings"
	"testing"
)

// A traffic or security step exports its own JSON, so there is no test or
// coverage format to read it as.
func TestControlPlaneStepsTakeNoReportFormat(t *testing.T) {
	t.Parallel()
	for call, body := range map[string]string{
		"traffic.baseline": `traffic.baseline(name="t", target="http://x.example.test", exports=[{"path": "load.json", "format": "junit"}])`,
		"security.headers": `security.headers(name="t", target="http://x.example.test", exports=[{"path": "scan.json", "format": "ctrf"}])`,
	} {
		suite := Definition{ID: "s", SuiteStar: `load("@babelsuite/runtime", "security", "traffic")` + "\n" + body}
		_, err := ResolveTopology(suite, []Definition{suite})
		if err == nil || !strings.Contains(err.Error(), "its report is JSON, so an export takes no format") || !strings.Contains(err.Error(), call+"(t)") {
			t.Errorf("%s: expected the format to be refused, got %v", call, err)
		}
	}
}
