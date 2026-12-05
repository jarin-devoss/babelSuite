package main

import "testing"

func TestWhereTheMockRelayListens(t *testing.T) {
	for _, test := range []struct{ publicURL, host string }{
		{"http://worker.lan:8091", "worker.lan"},
		{"http://127.0.0.1:8091", "host.docker.internal"},
		{"http://localhost:8091", "host.docker.internal"},
		{"https://worker.example.com", "worker.example.com"},
	} {
		host, err := relayHost(test.publicURL)
		if err != nil || host != test.host {
			t.Errorf("%s: %q %v, want %q", test.publicURL, host, err, test.host)
		}
	}
	if _, err := relayHost("not a url"); err == nil {
		t.Error("a URL with no host was accepted")
	}
}
