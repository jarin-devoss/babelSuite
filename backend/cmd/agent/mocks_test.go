package main

import "testing"

func TestWhereTheMockGatewayCallsTheEngine(t *testing.T) {
	for _, test := range []struct{ url, engine, grpc string }{
		{"http://control.lan:8090", "control.lan:8090", "control.lan:8095"},
		{"http://10.0.2.2:9000/", "10.0.2.2:9000", "10.0.2.2:8095"},
		{"http://control.lan", "control.lan:80", "control.lan:8095"},
		// TLS ends in front of the control plane; the engine is spoken to plain.
		{"https://babelsuite.example.com", "babelsuite.example.com:8090", "babelsuite.example.com:8095"},
		{"http://127.0.0.1:8090", "host.docker.internal:8090", "host.docker.internal:8095"},
		{"http://localhost:8090", "host.docker.internal:8090", "host.docker.internal:8095"},
	} {
		engine, grpc, err := mockEngineAddresses(test.url, "8090", "8095")
		if err != nil || engine != test.engine || grpc != test.grpc {
			t.Errorf("%s: %q %q %v, want %q %q", test.url, engine, grpc, err, test.engine, test.grpc)
		}
	}
	if _, _, err := mockEngineAddresses("control", "8090", "8095"); err == nil {
		t.Error("a URL with no host was accepted")
	}
}
