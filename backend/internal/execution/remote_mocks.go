package execution

import (
	"context"

	"github.com/babelsuite/babelsuite/internal/agent"
	"github.com/babelsuite/babelsuite/internal/apisix"
	"github.com/babelsuite/babelsuite/internal/runner"
	"github.com/babelsuite/babelsuite/internal/suites"
)

// MockGateway says how to serve a running execution's mocks on another host,
// for a remote agent to start that gateway next to the run's steps.
func (s *Service) MockGateway(_ context.Context, executionID string) (agent.MockGateway, error) {
	s.mu.Lock()
	var suite *suites.Definition
	if item := s.executions[executionID]; item != nil && !item.released {
		suite = item.suite
	}
	s.mu.Unlock()
	if !hasMockNode(suite) {
		return agent.MockGateway{}, agent.ErrNoMockGateway
	}

	settings, err := s.loadPlatformSettings()
	if err != nil {
		return agent.MockGateway{}, err
	}
	image, configMountPath := sidecarImageOf(settings)
	config := suiteSidecarConfig(suite)

	enginePort, grpcPort := runner.SidecarEnginePorts()
	gateway := agent.MockGateway{
		Image:           image,
		ConfigMountPath: configMountPath,
		Config:          apisix.SidecarConfig(config),
		Routes:          apisix.RenderMockGateway(config, executionID),
		Token:           runner.SidecarMockToken(),
		EnginePort:      enginePort,
		GRPCPort:        grpcPort,
		Aliases:         append(suiteMockHosts(suite), suiteMockNames(suite)...),
	}
	for _, mock := range streamMocksOf(suite) {
		gateway.Streams = append(gateway.Streams, agent.MockStreamTarget{
			Surface:   mock.Surface,
			Operation: mock.Operation,
			Transport: mock.Transport,
			Port:      mock.Port,
		})
	}
	return gateway, nil
}

func hasMockNode(suite *suites.Definition) bool {
	if suite == nil {
		return false
	}
	for _, node := range suite.Topology {
		if node.Kind == suites.NodeKindMock {
			return true
		}
	}
	return false
}
