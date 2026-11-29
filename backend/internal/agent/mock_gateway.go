package agent

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/babelsuite/babelsuite/internal/httpserver"
)

// MockGateway is what an agent needs to run a suite's mocks next to a run's
// steps: a gateway that answers only mocks, calling the control plane's engine.
type MockGateway struct {
	Image           string `json:"image"`
	ConfigMountPath string `json:"configMountPath"`
	Config          string `json:"config"`
	Routes          string `json:"routes"`
	// Token is the secret the engine requires of a gateway.
	Token string `json:"token"`
	// EnginePort and GRPCPort are where the control plane's engine listens.
	EnginePort string `json:"enginePort"`
	GRPCPort   string `json:"grpcPort"`
	// Aliases are the mock host names a step calls.
	Aliases []string           `json:"aliases,omitempty"`
	Streams []MockStreamTarget `json:"streams,omitempty"`
}

// MockStreamTarget is a TCP or UDP mock and the port the gateway answers it on.
type MockStreamTarget struct {
	Surface   string `json:"surface"`
	Operation string `json:"operation"`
	Transport string `json:"transport"`
	Port      int    `json:"port"`
}

// ErrNoMockGateway is returned for a run that has no mocks to serve.
var ErrNoMockGateway = errors.New("this run has no mocks to serve")

// ErrMockGatewayRefused is returned when the control plane does not hand out
// mock gateways, which it only does to agents that hold a shared secret.
var ErrMockGatewayRefused = errors.New("the control plane gives mock gateways only to agents with AGENT_SHARED_SECRET set")

// MockGatewaySource says how to serve a running execution's mocks.
type MockGatewaySource interface {
	MockGateway(ctx context.Context, executionID string) (MockGateway, error)
}

// ConfigureMockGateways says where the coordinator gets the mock gateway of a
// running execution.
func (c *Coordinator) ConfigureMockGateways(source MockGatewaySource) {
	c.mu.Lock()
	c.mocks = source
	c.mu.Unlock()
}

func (c *Coordinator) mockGatewaySource() MockGatewaySource {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mocks
}

func registerMockGateway(mux *http.ServeMux, coordinator *Coordinator, secret string) {
	httpserver.HandleFunc(mux, "GET /api/v1/agent-control/executions/{executionId}/mock-gateway", func(w http.ResponseWriter, r *http.Request) {
		// The reply carries the engine's token, so there is no open variant.
		if strings.TrimSpace(secret) == "" {
			writeGatewayJSON(w, http.StatusForbidden, map[string]string{"error": ErrMockGatewayRefused.Error()})
			return
		}
		source := coordinator.mockGatewaySource()
		if source == nil {
			writeGatewayJSON(w, http.StatusNotFound, map[string]string{"error": ErrNoMockGateway.Error()})
			return
		}
		gateway, err := source.MockGateway(r.Context(), r.PathValue("executionId"))
		switch {
		case errors.Is(err, ErrNoMockGateway):
			writeGatewayJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		case err != nil:
			writeGatewayJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		default:
			w.Header().Set("Cache-Control", "no-store")
			writeGatewayJSON(w, http.StatusOK, gateway)
		}
	}, agentSecretMiddleware(secret))
}
