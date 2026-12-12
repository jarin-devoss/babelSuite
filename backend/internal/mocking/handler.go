package mocking

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/babelsuite/babelsuite/internal/httpserver"
	"github.com/babelsuite/babelsuite/internal/suites"
)

type Handler struct {
	service *Service
	secret  string
}

// NewHandler serves the mock engine's endpoints. token is the secret every call
// must present (see GatewayToken): the endpoints are called by a suite's
// gateway, never directly, and with no token configured they refuse every call
// instead of being open.
func NewHandler(service *Service, token string) *Handler {
	return &Handler{service: service, secret: strings.TrimSpace(token)}
}

func (h *Handler) mockAuthMiddleware() httpserver.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !TokenMatches(h.secret, r.Header.Get("Authorization")) {
				httpserver.WriteError(w, http.StatusUnauthorized, "Mock endpoints are called through the suite's gateway; this request did not carry its token.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// TokenMatches reports whether an Authorization header carries the token, in
// constant time. An empty token matches nothing.
func TokenMatches(token, authorization string) bool {
	token = strings.TrimSpace(token)
	if token == "" {
		return false
	}
	presented := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(authorization), "Bearer "))
	return subtle.ConstantTimeCompare([]byte(presented), []byte(token)) == 1
}

func (h *Handler) Register(mux *http.ServeMux) {
	h.registerRoutes(mux, h.mockAuthMiddleware())
}

// registerRoutes mounts the mock engine's endpoints with the given auth, so
// RegisterRelay can mount the same handlers again under a different prefix
// and a different check, for a remote agent that no longer holds secret.
func (h *Handler) registerRoutes(mux *http.ServeMux, auth httpserver.Middleware) {
	httpserver.HandleFunc(mux, "/internal/mock-data/", h.resolveOperation, auth)
	httpserver.HandleFunc(mux, "/mocks/rest/", h.invokeREST, auth)
	httpserver.HandleFunc(mux, "POST /mocks/grpc/{suiteId}/{surfaceId}/{operationId}", h.invokeGRPC, auth)
	httpserver.HandleFunc(mux, "POST /mocks/async/{suiteId}/{surfaceId}/{operationId}", h.invokeAsync, auth)
	httpserver.HandleFunc(mux, "GET /mocks/ws/{suiteId}/{surfaceId}/{operationId}", h.serveWebSocket, auth)
}

func (h *Handler) resolveOperation(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/internal/mock-data/")
	parts := strings.SplitN(strings.Trim(trimmed, "/"), "/", 3)
	if len(parts) < 3 {
		httpserver.WriteError(w, http.StatusNotFound, "Mock resolver route not found.")
		return
	}

	result, err := h.service.ResolveOperation(r.Context(), parts[0], parts[1], parts[2], r)
	if err != nil {
		h.writeLookupError(w, err)
		return
	}
	writeResolverEnvelope(w, result)
}

func (h *Handler) invokeREST(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/mocks/rest/")
	parts := strings.SplitN(strings.Trim(trimmed, "/"), "/", 3)
	if len(parts) < 3 {
		httpserver.WriteError(w, http.StatusNotFound, "Mock route not found.")
		return
	}

	result, err := h.service.InvokeREST(r.Context(), parts[0], parts[1], "/"+parts[2], r)
	if err != nil {
		h.writeLookupError(w, err)
		return
	}
	writeResult(w, result)
}

func (h *Handler) invokeGRPC(w http.ResponseWriter, r *http.Request) {
	result, err := h.service.InvokeAdapter(r.Context(), r.PathValue("suiteId"), r.PathValue("surfaceId"), r.PathValue("operationId"), "grpc", r)
	if err != nil {
		h.writeLookupError(w, err)
		return
	}
	writeResult(w, result)
}

func (h *Handler) invokeAsync(w http.ResponseWriter, r *http.Request) {
	result, err := h.service.InvokeAdapter(r.Context(), r.PathValue("suiteId"), r.PathValue("surfaceId"), r.PathValue("operationId"), "async", r)
	if err != nil {
		h.writeLookupError(w, err)
		return
	}
	writeResult(w, result)
}

func (h *Handler) writeLookupError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, suites.ErrNotFound):
		httpserver.WriteError(w, http.StatusNotFound, "Suite not found.")
	case errors.Is(err, ErrSurfaceNotFound):
		httpserver.WriteError(w, http.StatusNotFound, "Mock surface not found.")
	case errors.Is(err, ErrOperationNotFound):
		httpserver.WriteError(w, http.StatusNotFound, "Mock operation not found.")
	default:
		httpserver.WriteError(w, http.StatusInternalServerError, "Could not process mock invocation.")
	}
}

func writeResult(w http.ResponseWriter, result *Result) {
	if result == nil {
		httpserver.WriteError(w, http.StatusInternalServerError, "Mock result was empty.")
		return
	}

	for key, values := range result.Headers {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	if strings.TrimSpace(result.MediaType) != "" {
		w.Header().Set("Content-Type", result.MediaType)
	}
	if strings.TrimSpace(result.RuntimeURL) != "" {
		w.Header().Set("X-Babelsuite-Runtime-Url", result.RuntimeURL)
	}
	if strings.TrimSpace(result.Adapter) != "" {
		w.Header().Set("X-Babelsuite-Mock-Adapter", result.Adapter)
	}
	if strings.TrimSpace(result.Dispatcher) != "" {
		w.Header().Set("X-Babelsuite-Dispatcher", result.Dispatcher)
	}
	if strings.TrimSpace(result.ResolverURL) != "" {
		w.Header().Set("X-Babelsuite-Resolver-Url", result.ResolverURL)
	}
	if strings.TrimSpace(result.MatchedExample) != "" {
		w.Header().Set("X-Babelsuite-Mock-Example", result.MatchedExample)
	}
	if result.StateScope != "" {
		w.Header().Set(HeaderStateScope, result.StateScope)
	}
	// What a mock answers is whatever its suite wrote, markup included. These two
	// keep a browser that is sent to one from running it as a page of this server: the
	// type is taken as given, and the document gets an opaque origin with no scripts.
	// A client that is not a browser does not look at either.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.WriteHeader(result.Status)
	_, _ = w.Write(result.Body)
}

func writeResolverEnvelope(w http.ResponseWriter, result *Result) {
	if result == nil {
		httpserver.WriteError(w, http.StatusInternalServerError, "Mock result was empty.")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	envelope := map[string]any{
		"status":         result.Status,
		"mediaType":      result.MediaType,
		"headers":        result.Headers,
		"body":           string(result.Body),
		"adapter":        result.Adapter,
		"dispatcher":     result.Dispatcher,
		"resolverUrl":    result.ResolverURL,
		"runtimeUrl":     result.RuntimeURL,
		"matchedExample": result.MatchedExample,
		"stateScope":     result.StateScope,
	}
	_ = json.NewEncoder(w).Encode(envelope)
}

