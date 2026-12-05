package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/babelsuite/babelsuite/internal/agent"
	"github.com/babelsuite/babelsuite/internal/logstream"
	"github.com/babelsuite/babelsuite/internal/runner"
)

// mockGateways starts, for a run whose suite has mocks, a gateway for them on
// this host, so its steps reach the mocks without reaching the control plane's
// gateway.
type mockGateways struct {
	controlPlane    *agent.ControlPlaneClient
	controlPlaneURL string
	relay           *agent.MockRelay
}

// serve gets the step's run a mock gateway and points the step at it. Only
// steps that start a container are sent to an agent; load, scan and plugin
// steps stay on the control plane and its own gateway.
func (m mockGateways) serve(ctx context.Context, step *runner.StepSpec, emit func(logstream.Line)) error {
	if m.controlPlaneURL == "" || strings.TrimSpace(step.GatewayURL) == "" {
		return nil
	}
	gateway, err := m.controlPlane.MockGateway(ctx, step.ExecutionID)
	switch {
	case errors.Is(err, agent.ErrNoMockGateway):
		return nil
	case errors.Is(err, agent.ErrMockGatewayRefused):
		emit(logstream.Line{Source: step.Node.ID, Level: "warn", Kind: "system",
			Text: fmt.Sprintf("[%s] No mock gateway on this agent: %v. The step is given the control plane's gateway, which it may not reach.", step.Node.Name, err)})
		return nil
	case err != nil:
		return fmt.Errorf("ask the control plane for the run's mock gateway: %w", err)
	}

	engine, grpc, token, err := m.relay.Start(step.ExecutionID, gateway)
	if err != nil {
		return fmt.Errorf("start this run's mock relay: %w", err)
	}
	if err := runner.StartMockGateway(ctx, step.ExecutionID, gateway, engine, grpc, token); err != nil {
		return fmt.Errorf("start the run's mock gateway: %w", err)
	}
	step.GatewayInNetwork = true
	step.StreamMocks = nil
	for _, mock := range gateway.Streams {
		step.StreamMocks = append(step.StreamMocks, runner.StreamMock{
			Surface:   mock.Surface,
			Operation: mock.Operation,
			Transport: mock.Transport,
			Port:      mock.Port,
		})
	}
	return nil
}

// relayHost is where a container on this host reaches this agent's own mock
// relay: the Docker bridge's gateway on Linux, through host.docker.internal,
// and the same name on Docker Desktop, where it already resolves to the host.
func relayHost(agentPublicURL string) (string, error) {
	parsed, err := url.Parse(agentPublicURL)
	if err != nil || parsed.Hostname() == "" {
		return "", fmt.Errorf("AGENT_PUBLIC_URL %q has no host", agentPublicURL)
	}
	host := parsed.Hostname()
	if ip := net.ParseIP(host); strings.EqualFold(host, "localhost") || (ip != nil && ip.IsLoopback()) {
		host = "host.docker.internal"
	}
	return host, nil
}
