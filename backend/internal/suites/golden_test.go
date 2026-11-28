package suites

import (
	"encoding/json"
	"github.com/babelsuite/babelsuite/internal/suites/plan"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Golden files pin what the evaluator produces: the resolved step graph of every
// example suite, and the traffic plan of every plan file. The evaluator is refactored behind them, so a
// diff in a golden file is a behaviour change. UPDATE_GOLDEN=1 rewrites them.

const goldenDir = "testdata/golden"

func checkGolden(t *testing.T, name string, value any) {
	t.Helper()
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	path := filepath.Join(goldenDir, name+".json")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no golden file %s: run with UPDATE_GOLDEN=1", path)
	}
	if strings.ReplaceAll(string(want), "\r\n", "\n") != string(data) {
		t.Errorf("%s differs from its golden file; run with UPDATE_GOLDEN=1 only if the change is intended", path)
	}
}

type goldenGraph struct {
	Error        string
	Topology     []TopologyNode
	Dependencies []ResolvedDependency
}

func TestStepGraphGolden(t *testing.T) {
	catalog := NewWorkspaceService().List()
	for _, suite := range catalog {
		suite := suite
		t.Run(suite.ID, func(t *testing.T) {
			resolved, err := ResolveRuntimeWithEnv(suite, catalog, docsModuleResolver, defaultProfileEnv(suite))
			graph := goldenGraph{Topology: resolved.Nodes, Dependencies: resolved.Dependencies}
			if err != nil {
				graph.Error = err.Error()
			}
			checkGolden(t, "graph/"+suite.ID, graph)
		})
	}

}

type goldenPlan struct {
	Error string
	Spec  *LoadSpec
}

func TestPlanGolden(t *testing.T) {
	// Every traffic/*.star of the examples.
	plans, _ := filepath.Glob(filepath.Join(examplesRoot, "*", "traffic", "*.star"))
	if len(plans) == 0 {
		t.Fatal("no example traffic plans found")
	}
	for _, planFile := range plans {
		data, err := os.ReadFile(planFile)
		if err != nil {
			t.Fatal(err)
		}
		suite := filepath.Base(filepath.Dir(filepath.Dir(planFile)))
		spec, err := plan.Parse(&LoadSpec{Variant: "traffic.baseline", Target: "http://target"}, strings.ReplaceAll(string(data), "\r\n", "\n"), nil)
		out := goldenPlan{Spec: spec}
		if err != nil {
			out.Error = err.Error()
		}
		checkGolden(t, "plan/"+suite+"-"+strings.TrimSuffix(filepath.Base(planFile), ".star"), out)
	}

}
