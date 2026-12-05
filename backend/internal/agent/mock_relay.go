package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"

	"github.com/babelsuite/babelsuite/internal/mocking"
	"github.com/babelsuite/babelsuite/internal/mocking/grpcmock"
	"github.com/babelsuite/babelsuite/internal/suites"
)

// MockRelay runs, on an agent's own host, what a run's mock gateway calls
// instead of the control plane's engine directly: an HTTP relay (REST,
// async, the resolver, WebSocket, all forwarded as-is, upgrades included)
// and a local gRPC front end whose answers it relays the same way. Nothing
// it serves carries the control plane's own mock secret — only this agent's,
// on the one connection it already has, scoped to the run that asked.
type MockRelay struct {
	baseURL     string
	transport   http.RoundTripper
	client      *http.Client
	agentSecret string
	agentID     string
	relayHost   string

	mu  sync.Mutex
	run map[string]*relayedRun
}

type relayedRun struct {
	token       string
	httpServer  *http.Server
	httpAddr    string
	grpcServer  *grpcmock.Server
	grpcAddr    string
}

// NewMockRelay builds the relay. relayHost is the address containers on this
// host reach it at — host.docker.internal on Linux, 127.0.0.1 under Docker
// Desktop — the same resolution the direct-dial design used. transport
// carries whatever certificate trust the agent's own connection to the
// control plane uses (AGENT_CA_FILE); nil keeps Go's default verification.
func NewMockRelay(baseURL string, transport http.RoundTripper, agentSecret, agentID, relayHost string) *MockRelay {
	if transport == nil {
		transport = http.DefaultTransport
	}
	return &MockRelay{
		baseURL:     strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		transport:   transport,
		client:      &http.Client{Transport: transport},
		agentSecret: strings.TrimSpace(agentSecret),
		agentID:     agentID,
		relayHost:   relayHost,
		run:         map[string]*relayedRun{},
	}
}

// Start opens this run's HTTP and gRPC listeners, idempotently, and returns
// their addresses and the token the gateway must present — in place of the
// engine's address, port and token in the old, direct-dial configuration.
func (m *MockRelay) Start(executionID string, gateway MockGateway) (httpAddr, grpcAddr, token string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.run[executionID]; ok {
		return existing.httpAddr, existing.grpcAddr, existing.token, nil
	}

	runToken, err := randomToken()
	if err != nil {
		return "", "", "", fmt.Errorf("make this run's mock relay token: %w", err)
	}

	httpListener, err := net.Listen("tcp", ":0")
	if err != nil {
		return "", "", "", fmt.Errorf("listen for the mock relay: %w", err)
	}
	proxy := m.httpProxy(executionID, runToken)
	httpServer := &http.Server{Handler: proxy}
	go httpServer.Serve(httpListener) //nolint:errcheck

	grpcListener, err := net.Listen("tcp", ":0")
	if err != nil {
		httpServer.Close()      //nolint:errcheck
		httpListener.Close()    //nolint:errcheck
		return "", "", "", fmt.Errorf("listen for the gRPC mock relay: %w", err)
	}
	grpcServer := grpcmock.New(singleSuiteReader{stubSuite(gateway)}, &relayEngine{
		client: m.client, baseURL: m.baseURL, agentSecret: m.agentSecret, agentID: m.agentID, executionID: executionID,
	}, runToken)
	go grpcServer.Serve(grpcListener) //nolint:errcheck

	entry := &relayedRun{
		token:      runToken,
		httpServer: httpServer,
		httpAddr:   m.relayAddr(httpListener),
		grpcServer: grpcServer,
		grpcAddr:   m.relayAddr(grpcListener),
	}
	m.run[executionID] = entry
	return entry.httpAddr, entry.grpcAddr, entry.token, nil
}

// Stop closes this run's listeners and forgets its token, when the execution
// ends.
func (m *MockRelay) Stop(executionID string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	entry, ok := m.run[executionID]
	delete(m.run, executionID)
	m.mu.Unlock()
	if !ok {
		return
	}
	entry.grpcServer.Stop()
	entry.httpServer.Close() //nolint:errcheck
}

func (m *MockRelay) relayAddr(listener net.Listener) string {
	return net.JoinHostPort(m.relayHost, fmt.Sprint(listener.Addr().(*net.TCPAddr).Port))
}

// httpProxy forwards every call the gateway makes to this run's scoped route
// on the control plane, token-gated so nothing else on this host's Docker
// network can use it: WebSocket upgrades are forwarded by ReverseProxy the
// same as any other request, on both legs.
func (m *MockRelay) httpProxy(executionID, runToken string) http.Handler {
	target, _ := url.Parse(m.baseURL)
	proxy := &httputil.ReverseProxy{
		Transport: m.transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = target.Scheme
			pr.Out.URL.Host = target.Host
			pr.Out.URL.Path = "/api/v1/agent-control/executions/" + url.PathEscape(executionID) + "/engine" + pr.In.URL.Path
			pr.Out.Host = target.Host
			pr.Out.Header.Set("Authorization", "Bearer "+m.agentSecret)
			pr.Out.Header.Set("X-Babelsuite-Agent-Id", m.agentID)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bearer := strings.TrimPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ")
		if !mocking.TokenMatches(runToken, "Bearer "+bearer) {
			http.Error(w, "this run's mock gateway did not carry its own token", http.StatusUnauthorized)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}

func randomToken() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// stubSuite is just enough of the run's suite for grpcmock.Build to frame a
// call: which operations are gRPC, and the .proto files that describe them.
// Resolving what to answer stays relayed; this never decides an answer.
func stubSuite(gateway MockGateway) *suites.Definition {
	sources := make([]suites.SourceFile, 0, len(gateway.GRPCProtos))
	for path, content := range gateway.GRPCProtos {
		sources = append(sources, suites.SourceFile{Path: path, Content: content})
	}
	return &suites.Definition{APISurfaces: gateway.GRPCSurfaces, SourceFiles: sources}
}

type singleSuiteReader struct{ suite *suites.Definition }

func (r singleSuiteReader) Get(string) (*suites.Definition, error) { return r.suite, nil }

// relayEngine answers a local gRPC call by asking the control plane's real
// engine, on this run's scoped route, instead of resolving it here.
type relayEngine struct {
	client      *http.Client
	baseURL     string
	agentSecret string
	agentID     string
	executionID string
}

func (e *relayEngine) InvokeAdapter(ctx context.Context, suiteID, surfaceID, operationID, adapter string, request *http.Request) (*mocking.Result, error) {
	target := e.baseURL + "/api/v1/agent-control/executions/" + url.PathEscape(e.executionID) +
		"/engine/mocks/grpc/" + url.PathEscape(suiteID) + "/" + url.PathEscape(surfaceID) + "/" + url.PathEscape(operationID)
	outbound, err := http.NewRequestWithContext(ctx, http.MethodPost, target, request.Body)
	if err != nil {
		return nil, err
	}
	for key, values := range request.Header {
		for _, value := range values {
			outbound.Header.Add(key, value)
		}
	}
	outbound.Header.Set("Authorization", "Bearer "+e.agentSecret)
	outbound.Header.Set("X-Babelsuite-Agent-Id", e.agentID)

	response, err := e.client.Do(outbound)
	if err != nil {
		return nil, fmt.Errorf("relay the call to the control plane: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusUnauthorized {
		return nil, errors.New("the control plane refused this agent's relay for this run")
	}
	if response.StatusCode >= http.StatusBadRequest {
		body, _ := io.ReadAll(response.Body)
		return nil, fmt.Errorf("the control plane's relay answered with status %d: %s", response.StatusCode, body)
	}
	// Carried as a small envelope, not the response's own status line: a
	// mocked gRPC answer's code (0-16) is not a valid HTTP status, and
	// http.ResponseWriter.WriteHeader would panic rather than send it.
	var envelope struct {
		Status  int         `json:"status"`
		Headers http.Header `json:"headers,omitempty"`
		Body    []byte      `json:"body,omitempty"`
	}
	if err := json.NewDecoder(response.Body).Decode(&envelope); err != nil {
		return nil, fmt.Errorf("read the control plane's answer: %w", err)
	}
	return &mocking.Result{Status: envelope.Status, Headers: envelope.Headers, Body: envelope.Body}, nil
}
