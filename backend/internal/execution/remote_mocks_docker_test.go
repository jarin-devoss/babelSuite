package execution

import (
	"context"
	"net"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/babelsuite/babelsuite/internal/apisix"
	"github.com/babelsuite/babelsuite/internal/mocking"
	"github.com/babelsuite/babelsuite/internal/mocking/grpcmock"
	"github.com/babelsuite/babelsuite/internal/runner"
	"github.com/babelsuite/babelsuite/internal/suites"
)

// The gateway a remote agent starts serves every protocol to containers on the
// run's network, publishes no port, has none of the other routes, and names its
// run to the engine.
func TestTheAgentsMockGatewayServesEveryProtocol(t *testing.T) {
	requireDocker(t)
	definition := gatewayLabDefinition(t)
	definition.Topology = []suites.TopologyNode{{ID: "shop-mock", Name: "shop-mock", Kind: suites.NodeKindMock}}
	reader := mockSuiteReader{suite: definition}
	const executionID = "remote-lab-run"

	runner.ConfigureSidecarSecrets(gatewayToken)
	t.Cleanup(func() { runner.ConfigureSidecarSecrets("") })

	engine := mocking.NewService(reader)
	engine.RegisterExecution(executionID, definition.ID)
	mux := http.NewServeMux()
	mocking.NewHandler(engine, gatewayToken).Register(mux)
	var mu sync.Mutex
	runs := map[string]bool{} // what each request to the engine said its run was
	httpListener := listenAll(t)
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		runs[r.Header.Get(mocking.HeaderExecution)] = true
		mu.Unlock()
		mux.ServeHTTP(w, r)
	})}
	go func() { _ = server.Serve(httpListener) }()
	t.Cleanup(func() { _ = server.Close() })
	grpcListener := listenAll(t)
	grpcServer := grpcmock.New(reader, engine, gatewayToken)
	go func() { _ = grpcServer.Serve(grpcListener) }()
	t.Cleanup(grpcServer.Stop)
	from := func(listener net.Listener) string {
		return "host.docker.internal:" + strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	}

	service := NewService(suites.NewWorkspaceService())
	defer service.Close()
	service.mu.Lock()
	service.executions[executionID] = &executionState{suite: &definition}
	service.mu.Unlock()
	gateway, err := service.MockGateway(context.Background(), executionID)
	if err != nil {
		t.Fatal(err)
	}

	if err := runner.SetupExecutionNetwork(executionID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runner.RemoveExecutionNetwork(executionID) })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	// Twice, as two steps of a run that start together do.
	for range 2 {
		if err := runner.StartMockGateway(ctx, executionID, gateway, from(httpListener), from(grpcListener)); err != nil {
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
		t.Errorf("the engine was told of runs %v, want only %s", runs, executionID)
	}
}
