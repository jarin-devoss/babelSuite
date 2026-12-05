package mocking

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/babelsuite/babelsuite/internal/suites"
)

func buildRelayMux(agentSecret string, authorize func(executionID, suiteID, agentID string) bool) *http.ServeMux {
	service := NewService(staticSuiteReader{suite: suites.Definition{ID: "demo-suite"}})
	mux := http.NewServeMux()
	NewHandler(service, "irrelevant-engine-token").RegisterRelay(mux, agentSecret, authorize)
	return mux
}

func relayRequest(method, path, bearer, agentID string) *http.Request {
	req := httptest.NewRequest(method, path, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if agentID != "" {
		req.Header.Set("X-Babelsuite-Agent-Id", agentID)
	}
	return req
}

// With no agent secret configured, the relay refuses every call: an empty
// secret must never mean "open", the way a shared mock token never does.
func TestRegisterRelayRequiresTheAgentSecretToBeConfigured(t *testing.T) {
	mux := buildRelayMux("", func(string, string, string) bool { return true })
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, relayRequest("POST", "/api/v1/agent-control/executions/run-1/engine/mocks/rest/demo-suite/s/op", "", "agent-1"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

// A bearer that is not the configured secret is refused, in constant time
// the same way the shared mock token is.
func TestRegisterRelayRefusesTheWrongBearer(t *testing.T) {
	mux := buildRelayMux("the-real-secret", func(string, string, string) bool { return true })
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, relayRequest("POST", "/api/v1/agent-control/executions/run-1/engine/mocks/rest/demo-suite/s/op", "a-guess", "agent-1"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

// Every call must say which agent it is from: the secret alone does not
// disambiguate agents, and the authorize check needs an id to check.
func TestRegisterRelayRequiresTheAgentIDHeader(t *testing.T) {
	mux := buildRelayMux("secret", func(string, string, string) bool { return true })
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, relayRequest("POST", "/api/v1/agent-control/executions/run-1/engine/mocks/rest/demo-suite/s/op", "secret", ""))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

// The execution, suite and agent named by the request reach authorize
// unchanged, so it can refuse another agent's run, a finished run, or a
// suite the run does not own or import.
func TestRegisterRelayAsksAuthorizeBeforeServing(t *testing.T) {
	var gotExecution, gotSuite, gotAgent string
	mux := buildRelayMux("secret", func(executionID, suiteID, agentID string) bool {
		gotExecution, gotSuite, gotAgent = executionID, suiteID, agentID
		return false
	})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, relayRequest("POST", "/api/v1/agent-control/executions/run-9/engine/mocks/rest/demo-suite/surface/op", "secret", "agent-9"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
	if gotExecution != "run-9" || gotSuite != "demo-suite" || gotAgent != "agent-9" {
		t.Errorf("authorize saw (%q, %q, %q), want (run-9, demo-suite, agent-9)", gotExecution, gotSuite, gotAgent)
	}
}

// Once authorize allows it, the call reaches the engine's own dispatch — a
// suite the engine does not have answers 404 the same way the direct,
// non-relayed route would, not with the relay's own refusal.
func TestRegisterRelayServesAnAuthorizedCall(t *testing.T) {
	called := false
	mux := buildRelayMux("secret", func(string, string, string) bool { called = true; return true })
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, relayRequest("POST", "/api/v1/agent-control/executions/run-1/engine/mocks/rest/demo-suite/missing-surface/op", "secret", "agent-1"))
	if !called {
		t.Fatal("authorize was never asked")
	}
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d (the engine's own lookup failure, not the relay's)", rec.Code, http.StatusNotFound)
	}
}

// A path that is none of the five mock routes is refused before authorize
// is even asked: there is nothing legitimate it could name.
func TestRegisterRelayRefusesAnUnknownRouteWithoutAsking(t *testing.T) {
	asked := false
	mux := buildRelayMux("secret", func(string, string, string) bool { asked = true; return true })
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, relayRequest("GET", "/api/v1/agent-control/executions/run-1/engine/not-a-mock-route", "secret", "agent-1"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if asked {
		t.Error("authorize was asked about a route that names no suite")
	}
}

func TestSuiteFromRelayPath(t *testing.T) {
	for _, test := range []struct {
		path, suite string
		ok          bool
	}{
		{"/internal/mock-data/demo/surface/op", "demo", true},
		{"/mocks/rest/demo/some/deep/path", "demo", true},
		{"/mocks/grpc/demo/surface/op", "demo", true},
		{"/mocks/async/demo/surface/op", "demo", true},
		{"/mocks/ws/demo/surface/op", "demo", true},
		{"/mocks/rest/", "", false},
		{"/not-a-mock-route", "", false},
	} {
		suite, ok := suiteFromRelayPath(test.path)
		if suite != test.suite || ok != test.ok {
			t.Errorf("%s: %q, %v, want %q, %v", test.path, suite, ok, test.suite, test.ok)
		}
	}
}
