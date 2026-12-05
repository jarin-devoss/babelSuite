package agent

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The relay's own HTTP listener refuses anything that does not carry this
// run's own token, which only the gateway it started for this run was given:
// the whole point of giving each run one, rather than reusing the engine's.
func TestMockRelayRefusesAWrongRunToken(t *testing.T) {
	controlPlane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the control plane was reached despite the wrong run token: %s", r.URL.Path)
	}))
	defer controlPlane.Close()

	relay := NewMockRelay(controlPlane.URL, nil, "agent-secret", "agent-1", "127.0.0.1")
	t.Cleanup(func() { relay.Stop("run-1") })

	httpAddr, _, token, err := relay.Start("run-1", MockGateway{})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if token == "" {
		t.Fatal("no run token was issued")
	}

	ask := func(bearer string) int {
		req, _ := http.NewRequest("POST", "http://"+httpAddr+"/internal/mock-data/demo/surface/op", nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}

	if status := ask("not-the-real-token"); status != http.StatusUnauthorized {
		t.Errorf("a wrong token got status %d, want %d", status, http.StatusUnauthorized)
	}
	if status := ask(""); status != http.StatusUnauthorized {
		t.Errorf("no token got status %d, want %d", status, http.StatusUnauthorized)
	}
}

// Starting the same run twice reuses its listeners and token rather than
// opening a second pair: two steps of a run that start together both call
// this.
func TestMockRelayStartIsIdempotentPerRun(t *testing.T) {
	relay := NewMockRelay("http://127.0.0.1:1", nil, "secret", "agent-1", "127.0.0.1")
	t.Cleanup(func() { relay.Stop("run-1") })

	firstHTTP, firstGRPC, firstToken, err := relay.Start("run-1", MockGateway{})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	secondHTTP, secondGRPC, secondToken, err := relay.Start("run-1", MockGateway{})
	if err != nil {
		t.Fatalf("start again: %v", err)
	}
	if firstHTTP != secondHTTP || firstGRPC != secondGRPC || firstToken != secondToken {
		t.Errorf("starting the same run twice gave different addresses or tokens: (%s,%s,%s) vs (%s,%s,%s)",
			firstHTTP, firstGRPC, firstToken, secondHTTP, secondGRPC, secondToken)
	}
}

// Two different runs never share a token: one run's gateway must not be able
// to answer for another's, even on the same host.
func TestMockRelayGivesEachRunItsOwnToken(t *testing.T) {
	relay := NewMockRelay("http://127.0.0.1:1", nil, "secret", "agent-1", "127.0.0.1")
	t.Cleanup(func() { relay.Stop("run-1"); relay.Stop("run-2") })

	_, _, tokenOne, err := relay.Start("run-1", MockGateway{})
	if err != nil {
		t.Fatalf("start run-1: %v", err)
	}
	_, _, tokenTwo, err := relay.Start("run-2", MockGateway{})
	if err != nil {
		t.Fatalf("start run-2: %v", err)
	}
	if tokenOne == tokenTwo {
		t.Fatal("two runs were given the same token")
	}
	if !strings.ContainsAny(tokenOne, "0123456789abcdef") {
		t.Errorf("token %q does not look like a random hex token", tokenOne)
	}
}
