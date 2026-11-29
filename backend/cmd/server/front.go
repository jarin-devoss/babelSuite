package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
)

// front answers on the server's address from the first moment: the control plane
// once it runs here, and until then that it does not, so that a load balancer
// sends it nothing and a liveness probe leaves it alone.
type front struct {
	app    atomic.Pointer[http.Handler]
	holder atomic.Pointer[string]
}

// serve hands every request to the control plane from now on.
func (f *front) serve(handler http.Handler) { f.app.Store(&handler) }

// waitingFor records who runs the control plane while this server stands by.
func (f *front) waitingFor(holder string) { f.holder.Store(&holder) }

func (f *front) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if handler := f.app.Load(); handler != nil {
		(*handler).ServeHTTP(w, r)
		return
	}
	holder := ""
	if name := f.holder.Load(); name != nil {
		holder = *name
	}
	state, reason := "starting", "The server is starting."
	if holder != "" {
		state, reason = "standby", "This server is a standby: another control plane is running."
	}

	status, body := http.StatusServiceUnavailable, map[string]string{"error": reason}
	switch path := strings.TrimPrefix(r.URL.Path, "/api/v1/system"); {
	case path == "/healthz":
		status, body = http.StatusOK, map[string]string{"status": "ok", "role": state}
	case path == "/readyz" || strings.HasPrefix(path, "/readyz/"):
		body = map[string]string{"status": state}
		if holder != "" {
			body["leader"] = holder
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
