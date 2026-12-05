package mocking

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/babelsuite/babelsuite/internal/httpserver"
)

// relayPrefixes are the request paths a suite's gateway can ask for, in the
// shape babelsuite-mock.lua and the TCP/UDP/async/WebSocket plugins already
// build them: <prefix><suite>/<surface>/<operation>[...]. Only these are
// forwarded on; anything else is refused before it reaches the engine.
var relayPrefixes = []string{"/internal/mock-data/", "/mocks/rest/", "/mocks/grpc/", "/mocks/async/", "/mocks/ws/"}

// suiteFromRelayPath finds the suite id a relayed request names, so
// RegisterRelay can check it is the run's own suite before the request
// reaches the engine.
func suiteFromRelayPath(path string) (string, bool) {
	for _, prefix := range relayPrefixes {
		rest, ok := strings.CutPrefix(path, prefix)
		if !ok {
			continue
		}
		suite, _, found := strings.Cut(strings.TrimPrefix(rest, "/"), "/")
		if found && suite != "" {
			return suite, true
		}
	}
	return "", false
}

// RegisterRelay mounts the same mock endpoints Register does, under
// /api/v1/agent-control/executions/{executionId}/engine/, for a remote
// agent's own relay to call instead of dialling these routes directly with
// the engine's one secret. agentSecret is required and checked on every
// call; authorize is then asked whether the named execution, suite and
// calling agent may be served — the run is live, is this agent's backend,
// and the suite is its own or one it imports.
func (h *Handler) RegisterRelay(mux *http.ServeMux, agentSecret string, authorize func(executionID, suiteID, agentID string) bool) {
	agentSecret = strings.TrimSpace(agentSecret)
	inner := http.NewServeMux()
	httpserver.HandleFunc(inner, "/internal/mock-data/", h.resolveOperation, passthroughMiddleware)
	httpserver.HandleFunc(inner, "/mocks/rest/", h.invokeREST, passthroughMiddleware)
	httpserver.HandleFunc(inner, "POST /mocks/grpc/{suiteId}/{surfaceId}/{operationId}", h.invokeGRPCRelay, passthroughMiddleware)
	httpserver.HandleFunc(inner, "POST /mocks/async/{suiteId}/{surfaceId}/{operationId}", h.invokeAsync, passthroughMiddleware)
	httpserver.HandleFunc(inner, "GET /mocks/ws/{suiteId}/{surfaceId}/{operationId}", h.serveWebSocket, passthroughMiddleware)

	httpserver.HandleFunc(mux, "/api/v1/agent-control/executions/{executionId}/engine/{rest...}",
		func(w http.ResponseWriter, r *http.Request) {
			if agentSecret == "" {
				httpserver.WriteError(w, http.StatusForbidden, "The control plane relays mocks only for agents with AGENT_SHARED_SECRET set.")
				return
			}
			bearer := strings.TrimPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(bearer)), []byte(agentSecret)) != 1 {
				httpserver.WriteError(w, http.StatusUnauthorized, "This request did not carry the agent secret.")
				return
			}
			agentID := strings.TrimSpace(r.Header.Get("X-Babelsuite-Agent-Id"))
			if agentID == "" {
				httpserver.WriteError(w, http.StatusBadRequest, "This request did not say which agent it is from (X-Babelsuite-Agent-Id).")
				return
			}
			executionID := r.PathValue("executionId")
			relayPath := "/" + r.PathValue("rest")
			suiteID, ok := suiteFromRelayPath(relayPath)
			if !ok {
				httpserver.WriteError(w, http.StatusNotFound, "Mock relay route not found.")
				return
			}
			if !authorize(executionID, suiteID, agentID) {
				httpserver.WriteError(w, http.StatusForbidden, "This agent may not relay mocks for this execution.")
				return
			}
			r.URL.Path = relayPath
			r.URL.RawPath = ""
			inner.ServeHTTP(w, r)
		})
}

func passthroughMiddleware(next http.Handler) http.Handler { return next }

// invokeGRPCRelay is invokeGRPC's counterpart for the relay: a mocked gRPC
// answer's Status is a gRPC code (0-16), which writeResult cannot carry as
// an HTTP status line — codes below 100 are not valid ones, and
// http.ResponseWriter.WriteHeader panics rather than send them. The relay's
// own agent, the only caller, reads the code back out of this envelope
// instead of off the wire's status line.
func (h *Handler) invokeGRPCRelay(w http.ResponseWriter, r *http.Request) {
	result, err := h.service.InvokeAdapter(r.Context(), r.PathValue("suiteId"), r.PathValue("surfaceId"), r.PathValue("operationId"), "grpc", r)
	if err != nil {
		h.writeLookupError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(relayedGRPCResult{Status: result.Status, Headers: result.Headers, Body: result.Body})
}

// relayedGRPCResult carries a grpcmock Engine's answer across the relay.
type relayedGRPCResult struct {
	Status  int         `json:"status"`
	Headers http.Header `json:"headers,omitempty"`
	Body    []byte      `json:"body,omitempty"`
}
