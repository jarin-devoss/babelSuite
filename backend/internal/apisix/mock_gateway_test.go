package apisix

import (
	"strings"
	"testing"
)

// A gateway on an agent's host answers mocks and nothing else, and says which
// run it serves on every request to the engine.
func TestTheMockGatewayOnlyAnswersMocksForOneRun(t *testing.T) {
	suite := SuiteConfig{
		ID:            "hello-api",
		Harden:        true,
		CustomPlugins: []CustomPluginConfig{{Name: "pii-scanner", Trigger: "/_babelsuite/plugins/pii", Lua: "return {}"}},
		APISurfaces: []SurfaceConfig{
			{ID: "weather-mock", Protocol: "REST", MockHost: "http://weather-mock", Operations: []OperationConfig{
				{ID: "get-forecast", Method: "GET", Name: "/forecast"},
			}},
			{ID: "pricing", Protocol: "gRPC", Operations: []OperationConfig{{ID: "quote", Method: "POST", Name: "/Pricing/Quote", MockMetadata: OperationMetadataConfig{Adapter: "grpc"}}}},
			{ID: "ticker", Protocol: "WebSocket", Operations: []OperationConfig{{ID: "live", Method: "GET", Name: "/live"}}},
			{ID: "ledger", Protocol: "TCP", Operations: []OperationConfig{{ID: "balance", Name: "balance"}}},
		},
	}
	got := RenderMockGateway(suite, "run-abc")

	for _, unwanted := range []string{"/_babelsuite/", TrafficCannonPluginName, AttackScannerPluginName, AsyncMockPluginName, "pii-scanner", "global_rules"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("the mock gateway has %q:\n%s", unwanted, got)
		}
	}
	for _, wanted := range []string{"/forecast", "execution: run-abc", ExecutionHeader + ": run-abc", MockPluginName} {
		if !strings.Contains(got, wanted) {
			t.Errorf("the mock gateway lacks %q:\n%s", wanted, got)
		}
	}
	// The HTTP mock, the gRPC check and the TCP mock tell the engine the run in
	// their plugin; the WebSocket, gRPC and gRPC-Web routes in a header.
	if got, want := strings.Count(got, "execution: run-abc"), 3; got != want {
		t.Errorf("%d plugins name the run, want %d", got, want)
	}
	if got, want := strings.Count(got, ExecutionHeader+": run-abc"), 3; got != want {
		t.Errorf("%d routes set the run's header, want %d", got, want)
	}
	// The suite's own gateway is unchanged.
	if own := RenderStandaloneConfig(suite); strings.Contains(own, "run-abc") || !strings.Contains(own, "/_babelsuite/") {
		t.Error("rendering the mock gateway changed the suite's own gateway")
	}
}
