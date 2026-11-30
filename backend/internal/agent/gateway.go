package agent

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"connectrpc.com/connect"
	"github.com/babelsuite/babelsuite/gen/proto/go/agent/v1/agentv1connect"
	"github.com/babelsuite/babelsuite/internal/auth"
	"github.com/babelsuite/babelsuite/internal/httpserver"
)

func NewGateway(registry *Registry, coordinator *Coordinator, secret string) http.Handler {
	mux := http.NewServeMux()
	RegisterGateway(mux, registry, coordinator, secret)
	return mux
}

// agentSecretValid reports whether the Authorization header carries the
// shared agent secret.
func agentSecretValid(secret, header string) bool {
	bearer := strings.TrimPrefix(strings.TrimSpace(header), "Bearer ")
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(bearer)), []byte(secret)) == 1
}

// agentReadMiddleware guards the agent list, which the settings page reads
// with a user session and an agent reads with the shared secret. Either is
// enough — reading the list changes nothing — whereas register, heartbeat and
// the work endpoints stay behind the secret alone, so a user account cannot
// pose as an agent and report step results.
func agentReadMiddleware(secret string) httpserver.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if secret != "" && !agentSecretValid(secret, r.Header.Get("Authorization")) {
				if _, signedIn := auth.SessionFromContext(r.Context()); !signedIn {
					writeGatewayJSON(w, http.StatusUnauthorized, map[string]string{"error": "agent secret or session required"})
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func agentSecretMiddleware(secret string) httpserver.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if secret != "" {
				bearer := strings.TrimPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ")
				if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(bearer)), []byte(secret)) != 1 {
					writeGatewayJSON(w, http.StatusUnauthorized, map[string]string{"error": "agent secret required"})
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func RegisterGateway(mux *http.ServeMux, registry *Registry, coordinator *Coordinator, secret string) {
	if mux == nil {
		return
	}

	auth := agentSecretMiddleware(secret)

	registerMockGateway(mux, coordinator, secret)

	controlPath, controlHandler := agentv1connect.NewAgentControlServiceHandler(
		&controlServiceServer{coordinator: coordinator},
		connect.WithInterceptors(agentAuthInterceptor(secret)),
	)
	mux.Handle(controlPath, controlHandler)

	registryPath, registryHandler := agentv1connect.NewAgentRegistryServiceHandler(
		&registryServiceServer{registry: registry},
		connect.WithInterceptors(agentAuthInterceptor(secret)),
	)
	mux.Handle(registryPath, registryHandler)
	httpserver.HandleFunc(mux, "GET /api/v1/agents", func(w http.ResponseWriter, _ *http.Request) {
		if registry == nil {
			writeGatewayJSON(w, http.StatusOK, map[string]any{"agents": []Registration{}})
			return
		}
		writeGatewayJSON(w, http.StatusOK, map[string]any{"agents": registry.List()})
	}, agentReadMiddleware(secret))
	httpserver.HandleFunc(mux, "POST /api/v1/agents/register", func(w http.ResponseWriter, r *http.Request) {
		if registry == nil {
			writeGatewayJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "registry unavailable"})
			return
		}
		var request RegisterRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			writeGatewayJSON(w, http.StatusBadRequest, map[string]string{"error": "registration payload is invalid"})
			return
		}
		record, err := registry.Claim(request)
		if errors.Is(err, ErrAgentOnline) {
			writeGatewayJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		writeGatewayJSON(w, http.StatusCreated, record)
	}, auth)
	httpserver.HandleFunc(mux, "POST /api/v1/agents/{agentId}/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		if registry == nil {
			writeGatewayJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "registry unavailable"})
			return
		}
		record, ok := registry.Heartbeat(r.PathValue("agentId"))
		if !ok {
			writeGatewayJSON(w, http.StatusNotFound, map[string]string{"error": "agent not found"})
			return
		}
		writeGatewayJSON(w, http.StatusOK, record)
	}, auth)
	httpserver.HandleFunc(mux, "DELETE /api/v1/agents/{agentId}", func(w http.ResponseWriter, r *http.Request) {
		if registry != nil {
			registry.Unregister(r.PathValue("agentId"))
		}
		writeGatewayJSON(w, http.StatusOK, map[string]string{"status": "removed"})
	}, auth)
	httpserver.HandleFunc(mux, "POST /api/v1/agent-control/claims/next", func(w http.ResponseWriter, r *http.Request) {
		if coordinator == nil {
			writeGatewayJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "coordinator unavailable"})
			return
		}
		var request ClaimRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			writeGatewayJSON(w, http.StatusBadRequest, map[string]string{"error": "claim payload is invalid"})
			return
		}
		assignment, ok := coordinator.Claim(request.AgentID)
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeGatewayJSON(w, http.StatusOK, ClaimResponse{Assignment: assignment})
	}, auth)
	httpserver.HandleFunc(mux, "POST /api/v1/agent-control/jobs/{jobId}/lease", func(w http.ResponseWriter, r *http.Request) {
		if coordinator == nil {
			writeGatewayJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "coordinator unavailable"})
			return
		}
		var request LeaseRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			writeGatewayJSON(w, http.StatusBadRequest, map[string]string{"error": "lease payload is invalid"})
			return
		}
		response, err := coordinator.Extend(r.PathValue("jobId"), request.AgentID)
		if err != nil {
			writeGatewayJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		writeGatewayJSON(w, http.StatusOK, response)
	}, auth)
	httpserver.HandleFunc(mux, "POST /api/v1/agent-control/jobs/{jobId}/state", func(w http.ResponseWriter, r *http.Request) {
		if coordinator == nil {
			writeGatewayJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "coordinator unavailable"})
			return
		}
		var report StateReport
		if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
			writeGatewayJSON(w, http.StatusBadRequest, map[string]string{"error": "state payload is invalid"})
			return
		}
		if err := coordinator.ReportState(r.PathValue("jobId"), report); err != nil {
			writeGatewayJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		writeGatewayJSON(w, http.StatusOK, map[string]string{"status": "recorded"})
	}, auth)
	httpserver.HandleFunc(mux, "POST /api/v1/agent-control/jobs/{jobId}/logs", func(w http.ResponseWriter, r *http.Request) {
		if coordinator == nil {
			writeGatewayJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "coordinator unavailable"})
			return
		}
		var report LogReport
		if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
			writeGatewayJSON(w, http.StatusBadRequest, map[string]string{"error": "log payload is invalid"})
			return
		}
		if err := coordinator.ReportLog(r.PathValue("jobId"), report); err != nil {
			writeGatewayJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		writeGatewayJSON(w, http.StatusOK, map[string]string{"status": "recorded"})
	}, auth)
	httpserver.HandleFunc(mux, "POST /api/v1/agent-control/jobs/{jobId}/artifacts", func(w http.ResponseWriter, r *http.Request) {
		if coordinator == nil {
			writeGatewayJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "coordinator unavailable"})
			return
		}
		var request ReportArtifactRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			writeGatewayJSON(w, http.StatusBadRequest, map[string]string{"error": "artifact payload is invalid"})
			return
		}
		if err := coordinator.ReportArtifact(r.PathValue("jobId"), request.AgentID, request.Result); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, ErrAssignmentNotFound) {
				status = http.StatusNotFound
			}
			writeGatewayJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		writeGatewayJSON(w, http.StatusOK, map[string]string{"status": "recorded"})
	}, auth)
	httpserver.HandleFunc(mux, "POST /api/v1/agent-control/jobs/{jobId}/complete", func(w http.ResponseWriter, r *http.Request) {
		if coordinator == nil {
			writeGatewayJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "coordinator unavailable"})
			return
		}
		var request CompleteRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			writeGatewayJSON(w, http.StatusBadRequest, map[string]string{"error": "complete payload is invalid"})
			return
		}
		if err := coordinator.Complete(r.PathValue("jobId"), request); err != nil {
			writeGatewayJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		writeGatewayJSON(w, http.StatusOK, map[string]string{"status": "completed"})
	}, auth)
}

func writeGatewayJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func agentAuthInterceptor(secret string) connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			if secret != "" && !agentSecretValid(secret, req.Header().Get("Authorization")) {
				// Listing agents is the one read the settings page makes; it
				// may use a user session, like GET /api/v1/agents.
				_, signedIn := auth.SessionFromContext(ctx)
				if !signedIn || req.Spec().Procedure != agentv1connect.AgentRegistryServiceListProcedure {
					return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("agent secret required"))
				}
			}
			return next(ctx, req)
		}
	}
}
