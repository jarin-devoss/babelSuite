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
	if gateway.Config == "" || gateway.EnginePort != "8090" || gateway.GRPCPort == "" {
		t.Errorf("config %d bytes, ports %q and %q", len(gateway.Config), gateway.EnginePort, gateway.GRPCPort)
	}

	for _, executionID := range []string{"run-over", "run-without", "unknown"} {
		if _, err := service.MockGateway(context.Background(), executionID); !errors.Is(err, agent.ErrNoMockGateway) {
			t.Errorf("%s: %v", executionID, err)
		}
	}
}
