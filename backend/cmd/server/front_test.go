package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAServerThatDoesNotRunTheControlPlaneSaysSo(t *testing.T) {
	server := &front{}
	get := func(path string) (int, string) {
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		return response.Code, strings.TrimSpace(response.Body.String())
	}
	check := func(when, path string, code int, want string) {
		t.Helper()
		if got, body := get(path); got != code || !strings.Contains(body, want) {
			t.Errorf("%s: GET %s = %d %s, want %d with %q", when, path, got, body, code, want)
		}
	}

	check("starting", "/healthz", 200, `"role":"starting"`)
	check("starting", "/readyz", 503, `"status":"starting"`)

	server.waitingFor("host-a-1234")
	check("standby", "/healthz", 200, `"role":"standby"`)
	check("standby", "/api/v1/system/healthz", 200, `"role":"standby"`)
	check("standby", "/readyz", 503, `"leader":"host-a-1234"`)
	check("standby", "/readyz/catalog", 503, `"status":"standby"`)
	check("standby", "/api/v1/executions", 503, "standby")

	server.serve(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	check("running", "/readyz", http.StatusTeapot, "")
	check("running", "/healthz", http.StatusTeapot, "")
}
