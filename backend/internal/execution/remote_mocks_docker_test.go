package execution

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/babelsuite/babelsuite/internal/agent"
	"github.com/babelsuite/babelsuite/internal/apisix"
	"github.com/babelsuite/babelsuite/internal/mocking"
	"github.com/babelsuite/babelsuite/internal/runner"
	"github.com/babelsuite/babelsuite/internal/suites"
)

// The gateway a remote agent starts serves every protocol to containers on the
// run's network, publishes no port, has none of the other routes, and relays
// every call through the agent's own secret — never the engine's — to the
// control plane's scoped route, which names its run and nothing else.
func TestTheAgentsMockGatewayServesEveryProtocol(t *testing.T) {
	requireDocker(t)
	definition := gatewayLabDefinition(t)
	definition.Topology = []suites.TopologyNode{{ID: "shop-mock", Name: "shop-mock", Kind: suites.NodeKindMock}}
	reader := mockSuiteReader{suite: definition}
	const executionID = "remote-lab-run"
	const agentSecret = "the-agents-shared-secret"
	const agentID = "lab-agent"

	runner.ConfigureSidecarSecrets(gatewayToken)
	t.Cleanup(func() { runner.ConfigureSidecarSecrets("") })

	engine := mocking.NewService(reader)
	engine.RegisterExecution(executionID, definition.ID)

	var mu sync.Mutex
	runs := map[string]bool{} // what each call relayed to the control plane said its run was
	mux := http.NewServeMux()
	mockingHandler := mocking.NewHandler(engine, gatewayToken)
	mockingHandler.RegisterRelay(mux, agentSecret, func(execID, suiteID, callerAgentID string) bool {
		if callerAgentID != agentID {
			return false
		}
		mu.Lock()
		runs[execID] = true
		mu.Unlock()
		return execID == executionID
	})
	controlPlane := httptest.NewServer(mux)
	t.Cleanup(controlPlane.Close)

	service := NewService(suites.NewWorkspaceService())
	defer service.Close()
	service.mu.Lock()
	service.executions[executionID] = &executionState{suite: &definition}
	service.mu.Unlock()
	gateway, err := service.MockGateway(context.Background(), executionID)
	if err != nil {
		t.Fatal(err)
	}

	relay := agent.NewMockRelay(controlPlane.URL, nil, agentSecret, agentID, "host.docker.internal")
	t.Cleanup(func() { relay.Stop(executionID) })

	if err := runner.SetupExecutionNetwork(executionID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runner.RemoveExecutionNetwork(executionID) })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	// Twice, as two steps of a run that start together do.
	for range 2 {
		httpAddr, grpcAddr, token, err := relay.Start(executionID, gateway)
		if err != nil {
			t.Fatal(err)
		}
		if err := runner.StartMockGateway(ctx, executionID, gateway, httpAddr, grpcAddr, token); err != nil {
			t.Fatal(err)
		}
	}

	name := "babel-mocks-" + executionID
	if published, err := exec.Command("docker", "port", name).CombinedOutput(); err != nil || strings.TrimSpace(string(published)) != "" {
		t.Errorf("published ports %q, %v", published, err)
	}

	onRunNetwork := func(image string, args ...string) string {
		command := append([]string{"run", "--rm", "-i", "--network", runner.ExecutionNetworkName(executionID), image}, args...)
		out, _ := exec.CommandContext(ctx, "docker", command...).CombinedOutput()
		return string(out)
	}
	shell := func(script string) string { return onRunNetwork("busybox", "sh", "-c", script) }
	expect := func(what, got, want string) {
		t.Helper()
		if !strings.Contains(got, want) {
			t.Errorf("%s: %q lacks %q", what, got, want)
		}
	}

	expect("REST by the mock's name", shell("wget -qO- http://shop-mock:9080/items"), `{"items":["a"]}`)
	expect("REST by the mock's host", shell("wget -qO- http://shop.mock.internal:9080/items"), `{"items":["a"]}`)
	expect("WebSocket", shell(`{ printf 'GET /ticker HTTP/1.1\r\nHost: live.mock.internal\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n'; sleep 3; } | nc live.mock.internal 9080`), "tick-1")
	expect("TCP", shell(`(printf 'QUOTE\n'; sleep 2) | nc babelsuite-gateway 9100`), "PRICE 42")
	expect("UDP", shell(`(printf lookup; sleep 2) | nc -u -w 3 babelsuite-gateway 9200`), "10.0.0.7")
	grpcurl := func(method string) string {
		return onRunNetwork("fullstorydev/grpcurl:v1.9.1", "-plaintext", "-d", `{"order":"o1"}`, "babelsuite-gateway:9080", method)
	}
	expect("gRPC", grpcurl("demo.v1.Pricing/QuoteRefund"), `"q1"`)
	expect("a gRPC error", grpcurl("demo.v1.Pricing/Refuse"), "no such order")
	for _, route := range []string{apisix.TrafficCannonRoutePrefix + "status", apisix.AsyncPublishRoute, apisix.AttackScannerTriggerRoute} {
		expect(route, shell("wget -S -qO- --post-data={} http://babelsuite-gateway:9080"+route+" 2>&1"), "404")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(runs) != 1 || !runs[executionID] {
		t.Errorf("the control plane's relay route was asked about runs %v, want only %s", runs, executionID)
	}
}
