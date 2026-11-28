package apisix

import "iter"

// mockOperation is one mock operation the gateway is built for: the suite it
// belongs to, its surface, and the transport it is served on.
type mockOperation struct {
	// Suite is the operation's own suite. For an imported suite it is
	// host-scoped, so its routes answer on hosts of its own.
	Suite     SuiteConfig
	Surface   SurfaceConfig
	Operation OperationConfig
	Transport string
	// Imported is set for an operation of a suite the one being run imports.
	Imported bool
}

// operationsOf yields every operation of one suite with its surface and transport.
func operationsOf(suite SuiteConfig) iter.Seq[mockOperation] {
	return func(yield func(mockOperation) bool) {
		for _, surface := range suite.APISurfaces {
			for _, operation := range surface.Operations {
				op := mockOperation{Suite: suite, Surface: surface, Operation: operation, Transport: transportKind(surface, operation)}
				if !yield(op) {
					return
				}
			}
		}
	}
}

// servedOperations yields the operations of the suite being run, then those of
// each suite it imports, host-scoped and marked Imported.
func servedOperations(suite SuiteConfig) iter.Seq[mockOperation] {
	return func(yield func(mockOperation) bool) {
		for op := range operationsOf(suite) {
			if !yield(op) {
				return
			}
		}
		for _, imported := range suite.Imported {
			scoped := imported
			scoped.hostScoped = true
			for op := range operationsOf(scoped) {
				op.Imported = true
				if !yield(op) {
					return
				}
			}
		}
	}
}

// servedForImport reports whether an imported suite's mock on this transport is
// served: only the HTTP family and WebSocket are, because the gRPC front end,
// stream ports and the publisher are set up for the suite being run.
func servedForImport(transport string) bool {
	return isHTTPCompatibleTransport(transport) || transport == "websocket"
}
