package suites

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// moduleResolver serves the example modules under examples/oci-modules by
// name, every file of each, the way the registry hands a module over.
func moduleResolver(t *testing.T, names ...string) ModuleResolver {
	t.Helper()
	modules := map[string]map[string]string{}
	for _, name := range names {
		dir := filepath.Join("..", "..", "..", "examples", "oci-modules", name)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		files := map[string]string{}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".star") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
			if err != nil {
				t.Fatalf("read %s: %v", entry.Name(), err)
			}
			files[entry.Name()] = string(data)
		}
		modules[name] = files
	}
	return func(name string) (map[string]string, error) {
		return modules[name], nil
	}
}

func TestMockModelModuleBuildsServerReadyAndCheckSteps(t *testing.T) {
	suiteStar := `
load("@babelsuite/runtime", "test")
load("@babelsuite/mock-model", "mock_model", "mock_model_url", "expect_model_requests")

fake = mock_model(name = "fake-llm", rules = [
    {"contains": "refund", "reply": {"tool_calls": [{"name": "issue_refund", "arguments": {"order_id": 1001}}]}},
    {"after_tool": "issue_refund", "reply": {"text": "Refunded."}},
])
app = test.run(name = "app", image = "alpine:3.19", env = {"MODEL_URL": mock_model_url(fake, api = "anthropic")}, after = [fake])
check = expect_model_requests(model = fake, expect = [{"contains": "refund", "count": 1}], after = [app])
`
	nodes, err := evalStarlarkTopology(suiteStar, moduleResolver(t, "mock-model"))
	if err != nil {
		t.Fatalf("evalStarlarkTopology: %v", err)
	}
	byName := map[string]rawTopologyNode{}
	for _, n := range nodes {
		byName[n.Name] = n
	}

	server, ok := byName["fake-llm"]
	if !ok {
		t.Fatalf("no fake-llm service; nodes: %v", nodeNames(nodes))
	}
	// The rules reach the server as a Python literal it reads with
	// ast.literal_eval: the Starlark repr of the list.
	if rules := server.Env["MOCK_MODEL_RULES"]; !strings.Contains(rules, `"after_tool": "issue_refund"`) {
		t.Errorf("MOCK_MODEL_RULES = %q, want the rules' repr", rules)
	}
	if !strings.Contains(server.Env["MOCK_MODEL_SERVER"], "ThreadingHTTPServer") {
		t.Error("the server's source is not in MOCK_MODEL_SERVER")
	}

	ready, ok := byName["fake-llm-ready"]
	if !ok || len(ready.DependsOn) != 1 || ready.DependsOn[0] != "fake-llm" {
		t.Fatalf("fake-llm-ready = %+v, want a step after fake-llm", ready)
	}
	if got := byName["app"].Env["MODEL_URL"]; got != "http://fake-llm:8080/v1/messages" {
		t.Errorf("mock_model_url = %q, want http://fake-llm:8080/v1/messages", got)
	}

	check, ok := byName["fake-llm-requests"]
	if !ok {
		t.Fatalf("no fake-llm-requests check; nodes: %v", nodeNames(nodes))
	}
	if check.Env["MOCK_MODEL_BASE"] != "http://fake-llm:8080" {
		t.Errorf("check reads %q, want http://fake-llm:8080", check.Env["MOCK_MODEL_BASE"])
	}
	if len(check.Exports) != 1 || check.Exports[0].Format != "junit" {
		t.Errorf("check exports = %+v, want one junit report", check.Exports)
	}
}

// A misspelled key would otherwise give a rule that never matches, and a run
// whose model answers 404 for no visible reason.
func TestMockModelModuleRefusesAnUnknownRuleKey(t *testing.T) {
	suiteStar := `
load("@babelsuite/mock-model", "mock_model")
fake = mock_model(rules = [{"contain": "refund", "reply": {"text": "ok"}}])
`
	_, err := evalStarlarkTopology(suiteStar, moduleResolver(t, "mock-model"))
	if err == nil || !strings.Contains(err.Error(), `unknown key "contain"`) {
		t.Fatalf("err = %v, want a refusal naming the key", err)
	}
}

func nodeNames(nodes []rawTopologyNode) []string {
	var names []string
	for _, n := range nodes {
		names = append(names, n.Name)
	}
	return names
}
