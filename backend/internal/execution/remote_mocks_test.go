package execution

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/babelsuite/babelsuite/internal/agent"
	"github.com/babelsuite/babelsuite/internal/suites"
)

// A remote agent is given the mock gateway of a run only while the run is live
// and only when the suite has mocks.
func TestTheMockGatewayOfARunningExecution(t *testing.T) {
	service := NewService(suites.NewWorkspaceService())
	defer service.Close()
	suite := &suites.Definition{
		ID:       "hello-api",
		Topology: []suites.TopologyNode{{ID: "weather-mock", Name: "weather-mock", Kind: suites.NodeKindMock}},
		APISurfaces: []suites.APISurface{{ID: "weather", Protocol: "REST", MockHost: "http://weather.mock.internal",
			Operations: []suites.APIOperation{{ID: "forecast", Method: "GET", Name: "/forecast"}}}},
	}
	service.mu.Lock()
	service.executions["run-live"] = &executionState{suite: suite}
	service.executions["run-over"] = &executionState{suite: suite, released: true}
	service.executions["run-without"] = &executionState{suite: &suites.Definition{ID: "plain",
		Topology: []suites.TopologyNode{{ID: "tests", Name: "tests", Kind: "test"}}}}
	service.mu.Unlock()

	gateway, err := service.MockGateway(context.Background(), "run-live")
	if err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{"weather.mock.internal", "weather-mock"} {
		if !slices.Contains(gateway.Aliases, alias) {
			t.Errorf("aliases %v lack %s", gateway.Aliases, alias)
		}
	}
	if !strings.Contains(gateway.Routes, "/forecast") || !strings.Contains(gateway.Routes, "execution: run-live") {
		t.Errorf("routes:\n%s", gateway.Routes)
	}
	if gateway.Config == "" || len(gateway.GRPCSurfaces) != 1 || gateway.GRPCSurfaces[0].ID != "weather" {
		t.Errorf("config %d bytes, surfaces %+v", len(gateway.Config), gateway.GRPCSurfaces)
	}

	for _, executionID := range []string{"run-over", "run-without", "unknown"} {
		if _, err := service.MockGateway(context.Background(), executionID); !errors.Is(err, agent.ErrNoMockGateway) {
			t.Errorf("%s: %v", executionID, err)
		}
	}
}

// The mock relay checks SuiteInScope before an agent's call reaches the
// engine: a live run's own suite and its imports are in scope, and nothing
// else is — not another run's suite, and not a finished run's.
func TestSuiteInScope(t *testing.T) {
	service := NewService(suites.NewWorkspaceService())
	defer service.Close()
	suite := &suites.Definition{ID: "payment-suite", ImportedSuites: []suites.ImportedSuite{{ID: "stripe-mock-lib"}}}
	service.mu.Lock()
	service.executions["run-live"] = &executionState{suite: suite}
	service.executions["run-over"] = &executionState{suite: suite, released: true}
	service.mu.Unlock()

	cases := []struct {
		executionID, suiteID string
		want                 bool
	}{
		{"run-live", "payment-suite", true},
		{"run-live", "stripe-mock-lib", true},
		{"run-live", "some-other-suite", false},
		{"run-over", "payment-suite", false},
		{"unknown-run", "payment-suite", false},
	}
	for _, c := range cases {
		if got := service.SuiteInScope(c.executionID, c.suiteID); got != c.want {
			t.Errorf("SuiteInScope(%q, %q) = %v, want %v", c.executionID, c.suiteID, got, c.want)
		}
	}
}
