package execution

import (
	"context"
	"strings"

	"github.com/babelsuite/babelsuite/internal/agent"
	"github.com/babelsuite/babelsuite/internal/apisix"
	"github.com/babelsuite/babelsuite/internal/mocking/grpcmock"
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

	gateway := agent.MockGateway{
		Image:           image,
		ConfigMountPath: configMountPath,
		Config:          apisix.SidecarConfig(config),
		Routes:          apisix.RenderMockGateway(config, executionID),
		GRPCSurfaces:    suite.APISurfaces,
		GRPCProtos:      grpcmock.ProtoSources(suite),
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

// SuiteInScope reports whether executionID is a live run whose suite is
// suiteID, or imports it: the one thing the mock relay lets a remote agent
// ask for, instead of the engine's one secret reaching every suite.
func (s *Service) SuiteInScope(executionID, suiteID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	item := s.executions[executionID]
	if item == nil || item.released || item.suite == nil {
		return false
	}
	if strings.EqualFold(item.suite.ID, suiteID) {
		return true
	}
	for _, imported := range item.suite.ImportedSuites {
		if strings.EqualFold(imported.ID, suiteID) {
			return true
		}
	}
	return false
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
