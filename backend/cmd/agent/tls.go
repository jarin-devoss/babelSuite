package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"os"
	"strings"
)

// controlPlaneTransport is how this agent reaches the control plane: Go
// verifies its certificate by default, as for any https URL, with no way to
// turn that off here. AGENT_CA_FILE adds a private CA to the usual system
// trust store, for a control plane behind one; it does not replace it.
func controlPlaneTransport() (http.RoundTripper, error) {
	caFile := strings.TrimSpace(os.Getenv("AGENT_CA_FILE"))
	if caFile == "" {
		return http.DefaultTransport, nil
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("read AGENT_CA_FILE %q: %w", caFile, err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("AGENT_CA_FILE %q has no usable certificate", caFile)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: pool}
	return transport, nil
}
