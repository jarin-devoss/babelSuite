package agent

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/babelsuite/babelsuite/internal/httpserver"
	"github.com/babelsuite/babelsuite/internal/suites"
)

// MockGateway is what an agent needs to run a suite's mocks next to a run's
// steps: a gateway that answers only mocks, relaying every call to the
// control plane over the agent's own authenticated connection rather than
// dialling the engine directly with a secret of its own. See RegisterRelay.
type MockGateway struct {
	Image           string `json:"image"`
	ConfigMountPath string `json:"configMountPath"`
	Config          string `json:"config"`
	Routes          string `json:"routes"`
	// GRPCSurfaces and GRPCProtos are what the agent's own gRPC front end
	// needs to frame a call (which operation a method is, and the message
	// types to decode it with) — never to resolve one, which stays relayed.
	GRPCSurfaces []suites.APISurface `json:"grpcSurfaces,omitempty"`
	GRPCProtos   map[string]string   `json:"grpcProtos,omitempty"`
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
		// Only an agent that holds the shared secret gets a gateway at all:
		// it still relays every call through that same secret, so this is
		// not merely cosmetic.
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
