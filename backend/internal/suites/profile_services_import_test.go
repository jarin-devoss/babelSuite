package suites

import (
	"strings"
	"testing"
)

// An imported suite runs under its own profile, whose services: are checked
// against its own steps.
func TestImportedSuiteProfileMustNameItsOwnSteps(t *testing.T) {
	t.Parallel()
	child := Definition{
		ID: "child", Title: "Child", Repository: "localhost:5000/testing/child", Version: "1.0.0",
		SuiteStar:   `db = service.run(name="db", image="postgres:16")`,
		Profiles:    []ProfileOption{{FileName: "local.yaml", Default: true}},
		SourceFiles: []SourceFile{{Path: "profiles/local.yaml", Content: "services:\n  database:\n    env:\n      A: b\n"}},
	}
	parent := Definition{
		ID: "parent", Title: "Parent", Repository: "localhost:5000/testing/parent",
		SuiteStar:   `load("@babelsuite/runtime", "suite")` + "\n" + `child = suite.run(ref="child")`,
		SourceFiles: []SourceFile{{Path: "dependencies.yaml", Content: "dependencies:\n  child:\n    ref: localhost:5000/testing/child\n    version: 1.0.0\n"}},
	}

	_, err := ResolveTopology(parent, []Definition{parent, child})
	if err == nil || !strings.Contains(err.Error(), `dependency "child" (suite child): profile local.yaml: services.database names no step`) {
		t.Fatalf("the imported profile's bad name must be reported, got %v", err)
	}
}
