package agent

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
)

type oneRunsMocks struct{}

func (oneRunsMocks) MockGateway(_ context.Context, executionID string) (MockGateway, error) {
	if executionID != "run-1" {
		return MockGateway{}, ErrNoMockGateway
	}
	return MockGateway{Aliases: []string{"weather-mock"}}, nil
}

// Only an agent that holds the shared secret gets a gateway at all, since it
// goes on to relay every mock call through that same secret.
func TestOnlyAnAgentWithTheSecretGetsAMockGateway(t *testing.T) {
	serve := func(secret string) *httptest.Server {
		coordinator := NewCoordinator(NewRegistry(nil), nil)
		t.Cleanup(coordinator.Close)
		coordinator.ConfigureMockGateways(oneRunsMocks{})
		server := httptest.NewServer(NewGateway(NewRegistry(nil), coordinator, secret))
		t.Cleanup(server.Close)
		return server
	}
	ask := func(server *httptest.Server, secret, executionID string) (MockGateway, error) {
		return NewControlPlaneClient(server.URL, nil, secret).MockGateway(context.Background(), executionID)
	}
	secured := serve("agents-only")

	gateway, err := ask(secured, "agents-only", "run-1")
	if err != nil || len(gateway.Aliases) != 1 {
		t.Fatalf("with the secret: %+v, %v", gateway, err)
	}
	if _, err := ask(secured, "agents-only", "another-run"); !errors.Is(err, ErrNoMockGateway) {
		t.Errorf("a run with no mocks: %v", err)
	}
	for _, wrong := range []string{"", "guess"} {
		if _, err := ask(secured, wrong, "run-1"); err == nil {
			t.Errorf("secret %q: want it refused, got %v", wrong, err)
		}
	}
	if _, err := ask(serve(""), "", "run-1"); !errors.Is(err, ErrMockGatewayRefused) {
		t.Errorf("a control plane with no secret: %v", err)
	}
}
