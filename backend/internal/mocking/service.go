package mocking

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/babelsuite/babelsuite/internal/strutil"
	"github.com/babelsuite/babelsuite/internal/suites"
)

// safeDialContext dials and rejects connections whose resolved IP is private or
// reserved, defeating DNS-rebinding attacks that would bypass pre-flight checks.
var safeDialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("proxy: invalid address %q: %w", addr, err)
	}
	ips, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("proxy: could not resolve %q: %w", host, err)
	}
	for _, raw := range ips {
		ip := net.ParseIP(raw)
		if ip != nil && isBlockedIP(ip) {
			return nil, fmt.Errorf("proxy: target %q resolves to a private or reserved address", host)
		}
	}
	d := &net.Dialer{Timeout: 10 * time.Second}
	return d.DialContext(ctx, network, net.JoinHostPort(ips[0], port))
}

var proxyHTTPClient = &http.Client{
	Timeout: 30 * time.Second,
	Transport: &http.Transport{
		DialContext:           safeDialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		MaxIdleConns:          10,
		IdleConnTimeout:       30 * time.Second,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if err := validateProxyTarget(req.URL.String()); err != nil {
			return err
		}
		if len(via) >= 5 {
			return fmt.Errorf("too many redirects")
		}
		return nil
	},
}

func NewService(suiteService suiteReader) *Service {
	return &Service{
		suites:     suiteService,
		signals:    newMockingSignals(),
		state:   make(map[string]map[string]map[string]string),
		runs:    make(map[string]map[string]struct{}),
		ingress: make(map[string]string),
	}
}

func (s *Service) InvokeREST(ctx context.Context, suiteID, surfaceID, requestPath string, request *http.Request) (*Result, error) {
	suite, surface, operation, pathParams, err := s.lookupRESTOperation(suiteID, surfaceID, request.Method, requestPath)
	if err != nil {
		return nil, err
	}
	return s.resolve(ctx, suite, surface, operation, pathParams, request, "rest")
}

func (s *Service) InvokeAdapter(ctx context.Context, suiteID, surfaceID, operationID, adapter string, request *http.Request) (*Result, error) {
	suite, err := s.suites.Get(suiteID)
	if err != nil {
		return nil, err
	}

	surface, operation, err := findOperationByID(*suite, surfaceID, operationID)
	if err != nil {
		return nil, err
	}

	return s.resolve(ctx, suite, surface, operation, map[string]string{}, request, strings.ToLower(strings.TrimSpace(adapter)))
}

func (s *Service) ResolveOperation(ctx context.Context, suiteID, surfaceID, operationID string, request *http.Request) (*Result, error) {
	suite, err := s.suites.Get(suiteID)
	if err != nil {
		return nil, err
	}

	surface, operation, err := findOperationByID(*suite, surfaceID, operationID)
	if err != nil {
		return nil, err
	}

	adapter := strings.ToLower(strings.TrimSpace(operation.MockMetadata.Adapter))
	originalPath := resolverOriginalPath(request, operation)
	pathParams := map[string]string{}
	if strings.EqualFold(adapter, "rest") {
		if params, ok := matchOperationPath(operation.Name, originalPath); ok {
			pathParams = params
		}
	}

	resolverRequest := cloneResolverRequest(ctx, request, operation, originalPath)
	return s.resolve(ctx, suite, surface, operation, pathParams, resolverRequest, adapter)
}

func (s *Service) lookupRESTOperation(suiteID, surfaceID, method, requestPath string) (*suites.Definition, suites.APISurface, suites.APIOperation, map[string]string, error) {
	suite, err := s.suites.Get(suiteID)
	if err != nil {
		return nil, suites.APISurface{}, suites.APIOperation{}, nil, err
	}

	for _, surface := range suite.APISurfaces {
		if surface.ID != strings.TrimSpace(surfaceID) {
			continue
		}
		for _, operation := range surface.Operations {
			if !servesOverHTTP(operation.MockMetadata.Adapter) && !strings.EqualFold(surface.Protocol, "REST") {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(operation.Method), strings.TrimSpace(method)) {
				continue
			}
			params, ok := matchOperationPath(operation.Name, requestPath)
			if !ok {
				continue
			}
			return suite, surface, operation, params, nil
		}
		return nil, suites.APISurface{}, suites.APIOperation{}, nil, ErrOperationNotFound
	}

	return nil, suites.APISurface{}, suites.APIOperation{}, nil, ErrSurfaceNotFound
}

// servesOverHTTP says whether an adapter's calls arrive on the REST route: a SOAP
// mock is an HTTP POST with an XML body, answered the same way.
func servesOverHTTP(adapter string) bool {
	return strings.EqualFold(adapter, "rest") || strings.EqualFold(adapter, "soap")
}

func findOperationByID(suite suites.Definition, surfaceID, operationID string) (suites.APISurface, suites.APIOperation, error) {
	for _, surface := range suite.APISurfaces {
		if surface.ID != strings.TrimSpace(surfaceID) {
			continue
		}
		for _, operation := range surface.Operations {
			if operation.ID == strings.TrimSpace(operationID) {
				return surface, operation, nil
			}
		}
		return suites.APISurface{}, suites.APIOperation{}, ErrOperationNotFound
	}
	return suites.APISurface{}, suites.APIOperation{}, ErrSurfaceNotFound
}

func (s *Service) resolve(ctx context.Context, suite *suites.Definition, surface suites.APISurface, operation suites.APIOperation, pathParams map[string]string, request *http.Request, adapter string) (*Result, error) {
	spanCtx, span := s.signals.start(ctx, suite.ID, surface.ID, operation.ID, adapter)
	result, err := s.resolveInner(spanCtx, suite, surface, operation, pathParams, request, adapter)
	s.signals.finish(spanCtx, span, result, err)
	return result, err
}

func (s *Service) resolveInner(ctx context.Context, suite *suites.Definition, surface suites.APISurface, operation suites.APIOperation, pathParams map[string]string, request *http.Request, adapter string) (*Result, error) {
	requestBody, bodyJSON, bodyObject, err := readRequestBody(request)
	if err != nil {
		return withOperationMetadata(errorResult(http.StatusBadRequest, "application/json", `{"error":"Could not read request body."}`), operation, adapter), nil //nolint:nilerr // read error becomes a 400 response; no server-level error to propagate
	}

	snapshot := requestSnapshot{
		Method:     request.Method,
		Query:      flattenValues(request.URL.Query()),
		Headers:    flattenHeader(request.Header),
		Path:       pathParams,
		BodyRaw:    requestBody,
		BodyJSON:   bodyJSON,
		BodyObject: bodyObject,
	}

	if result := validateConstraints(operation.MockMetadata.ParameterConstraints, snapshot); result != nil {
		return withOperationMetadata(result, operation, adapter), nil
	}

	stateKey := ""
	scope := s.scopeFor(suite.ID, request)
	if operation.MockMetadata.State != nil {
		stateKey = renderTemplate(operation.MockMetadata.State.LookupKeyTemplate, buildTemplateContext(*suite, surface, operation, snapshot, nil, nil, ""))
	}
	state := s.loadState(scope, stateKey, operation.MockMetadata.State)
	schemaExamples := loadSchemaExamples(*suite, operation)
	contextMap := buildTemplateContext(*suite, surface, operation, snapshot, state, nil, "")

	schemaExample, matchedSchema, schemaValidation := matchSchemaExample(schemaExamples, snapshot)
	if schemaValidation != nil {
		return withOperationMetadata(schemaValidation, operation, adapter), nil
	}
	if matchedSchema {
		if operation.MockMetadata.DelayMillis > 0 {
			select {
			case <-time.After(time.Duration(operation.MockMetadata.DelayMillis) * time.Millisecond):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		result := buildSchemaResult(*suite, surface, operation, snapshot, state, adapter, schemaExample)
		s.applyStateTransition(operation.MockMetadata.State, scope, stateKey, schemaExample.Name, *suite, surface, operation, snapshot, state, result)
		return result, nil
	}

	example, ok := matchExample(operation, snapshot)
	if !ok {
		result, err := s.resolveFallback(ctx, *suite, surface, operation, snapshot, state, request, schemaExamples)
		return withOperationMetadata(result, operation, adapter), err
	}

	if operation.MockMetadata.DelayMillis > 0 {
		select {
		case <-time.After(time.Duration(operation.MockMetadata.DelayMillis) * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	responseHeaders := make(http.Header)
	for _, header := range example.ResponseHeaders {
		responseHeaders.Set(header.Name, renderTemplate(header.Value, contextMap))
	}
	applyRecopiedConstraintHeaders(responseHeaders, operation.MockMetadata.ParameterConstraints, snapshot)

	renderedBody := renderTemplate(example.ResponseBody, contextMap)
	responseStatus := parseStatusCode(example.ResponseStatus, http.StatusOK)
	result := &Result{
		Status:         responseStatus,
		MediaType:      strutil.FirstNonEmpty(example.ResponseMediaType, inferredMediaType(renderedBody)),
		Headers:        responseHeaders,
		Body:           []byte(renderedBody),
		Adapter:        adapter,
		Dispatcher:     strutil.FirstNonEmpty(operation.Dispatcher, operation.MockMetadata.Dispatcher),
		ResolverURL:    operation.MockMetadata.ResolverURL,
		RuntimeURL:     operation.MockMetadata.RuntimeURL,
		MatchedExample: example.Name,
	}

	s.applyStateTransition(operation.MockMetadata.State, scope, stateKey, example.Name, *suite, surface, operation, snapshot, state, result)
	return result, nil
}

func (s *Service) resolveFallback(ctx context.Context, suite suites.Definition, surface suites.APISurface, operation suites.APIOperation, snapshot requestSnapshot, state map[string]string, request *http.Request, schemaExamples []schemaBackedExample) (*Result, error) {
	fallback := operation.MockMetadata.Fallback
	if fallback == nil {
		return errorResult(http.StatusNotFound, "application/json", `{"error":"No matching mock exchange was found."}`), nil
	}

	switch strings.ToLower(strings.TrimSpace(fallback.Mode)) {
	case "example":
		for _, example := range schemaExamples {
			if example.Name != fallback.ExampleName {
				continue
			}
			return buildSchemaResult(suite, surface, operation, snapshot, state, operation.MockMetadata.Adapter, example), nil
		}
		for _, example := range operation.Exchanges {
			if example.Name != fallback.ExampleName {
				continue
			}
			contextMap := buildTemplateContext(suite, surface, operation, snapshot, state, nil, example.Name)
			headers := make(http.Header)
			for _, header := range example.ResponseHeaders {
				headers.Set(header.Name, renderTemplate(header.Value, contextMap))
			}
			applyRecopiedConstraintHeaders(headers, operation.MockMetadata.ParameterConstraints, snapshot)
			return &Result{
				Status:         parseStatusCode(example.ResponseStatus, http.StatusOK),
				MediaType:      strutil.FirstNonEmpty(example.ResponseMediaType, inferredMediaType(example.ResponseBody)),
				Headers:        headers,
				Body:           []byte(renderTemplate(example.ResponseBody, contextMap)),
				Adapter:        operation.MockMetadata.Adapter,
				Dispatcher:     strutil.FirstNonEmpty(operation.Dispatcher, operation.MockMetadata.Dispatcher),
				ResolverURL:    operation.MockMetadata.ResolverURL,
				RuntimeURL:     operation.MockMetadata.RuntimeURL,
				MatchedExample: example.Name,
			}, nil
		}
	case "proxy":
		return proxyFallback(ctx, request, fallback, strutil.FirstNonEmpty(operation.Dispatcher, operation.MockMetadata.Dispatcher), operation.MockMetadata.ResolverURL, operation.MockMetadata.RuntimeURL)
	default:
		contextMap := buildTemplateContext(suite, surface, operation, snapshot, state, nil, "")
		headers := make(http.Header)
		for _, header := range fallback.Headers {
			headers.Set(header.Name, renderTemplate(header.Value, contextMap))
		}
		applyRecopiedConstraintHeaders(headers, operation.MockMetadata.ParameterConstraints, snapshot)
		return &Result{
			Status:      parseStatusCode(fallback.Status, http.StatusBadRequest),
			MediaType:   strutil.FirstNonEmpty(fallback.MediaType, inferredMediaType(fallback.Body)),
			Headers:     headers,
			Body:        []byte(renderTemplate(fallback.Body, contextMap)),
			Adapter:     operation.MockMetadata.Adapter,
			Dispatcher:  strutil.FirstNonEmpty(operation.Dispatcher, operation.MockMetadata.Dispatcher),
			ResolverURL: operation.MockMetadata.ResolverURL,
			RuntimeURL:  operation.MockMetadata.RuntimeURL,
		}, nil
	}

	return errorResult(http.StatusNotFound, "application/json", `{"error":"Fallback example was not found."}`), nil
}

func proxyFallback(ctx context.Context, original *http.Request, fallback *suites.MockFallback, dispatcher, resolverURL, runtimeURL string) (*Result, error) {
	target := strings.TrimSpace(fallback.ProxyURL)
	if target == "" {
		return errorResult(http.StatusBadGateway, "application/json", `{"error":"Fallback proxy URL is not configured."}`), nil
	}
	if err := validateProxyTarget(target); err != nil {
		return errorResult(http.StatusBadGateway, "application/json", jsonErrorBody(err.Error())), nil
	}

	body, _, _, err := readRequestBody(original)
	if err != nil {
		return errorResult(http.StatusBadRequest, "application/json", `{"error":"Could not replay request body for fallback proxy."}`), nil
	}

	req, err := http.NewRequestWithContext(ctx, original.Method, target, bytes.NewReader([]byte(body)))
	if err != nil {
		return nil, err
	}
	req.Header = original.Header.Clone()
	response, err := proxyHTTPClient.Do(req)
	if err != nil {
		return errorResult(http.StatusBadGateway, "application/json", jsonErrorBody(err.Error())), nil
	}
	defer response.Body.Close()

	responseBody, _ := io.ReadAll(io.LimitReader(response.Body, maxMockRequestBodyBytes))
	headers := response.Header.Clone()
	headers.Set("X-Babelsuite-Fallback", "proxy")
	headers.Set("X-Babelsuite-Runtime-Url", runtimeURL)
	return &Result{
		Status:      response.StatusCode,
		MediaType:   response.Header.Get("Content-Type"),
		Headers:     headers,
		Body:        responseBody,
		Adapter:     "proxy",
		Dispatcher:  dispatcher,
		ResolverURL: resolverURL,
		RuntimeURL:  runtimeURL,
	}, nil
}
