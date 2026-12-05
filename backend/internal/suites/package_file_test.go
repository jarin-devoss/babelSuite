package suites

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const kafkaModuleFile = `babelsuite: module/v1
id: stdlib-kafka
title: '@babelsuite/kafka'
repository: localhost:5000/babelsuite/kafka
provider: Stdlib
version: 1.2.3
entrypoint: module.star
tags: [1.2.3, 1.2.2, latest]
description: A Kafka module.
pullCommand: load("@babelsuite/kafka", ...)
forkCommand: babelctl fork localhost:5000/babelsuite/kafka:1.2.3 ./stdlib-kafka
`

const spanDemoFile = `babelsuite: suite/v1
id: plugin-span-demo
title: Plugin Span Demo
repository: localhost:5000/qa/plugin-span-demo
owner: Platform Engineering
version: v1.0.0
tags: [v1.0.0, latest]
description: Two plugin steps.
labels:
  team: platform
`

func TestASuiteFileInTheNewShapeLoads(t *testing.T) {
	file, err := ParseSuiteFile("metadata.yaml", spanDemoFile)
	if err != nil {
		t.Fatal(err)
	}
	if file.ID != "plugin-span-demo" || file.Title != "Plugin Span Demo" || file.Owner != "Platform Engineering" ||
		file.Version != "v1.0.0" || file.Repository != "localhost:5000/qa/plugin-span-demo" ||
		len(file.Tags) != 2 || file.Tags[1] != "latest" || file.Labels["team"] != "platform" {
		t.Fatalf("file = %+v", file)
	}
}

func TestAModuleFileInTheNewShapeLoads(t *testing.T) {
	file, err := ParseModuleFile("module.yaml", kafkaModuleFile)
	if err != nil {
		t.Fatal(err)
	}
	if file.ID != "stdlib-kafka" || file.Provider != "Stdlib" || file.Entrypoint != "module.star" ||
		len(file.Tags) != 3 || !strings.HasPrefix(file.PullCommand, `load("@babelsuite/kafka"`) {
		t.Fatalf("file = %+v", file)
	}
}

func TestASuiteOrModuleFileInAnotherShapeIsRefusedNamingTheFileAndTheFirstLine(t *testing.T) {
	oldSuite := "kind: OCIExampleSuite\nmetadata:\n  id: x\nspec:\n  repository: localhost:5000/a/x\n  tags:\n    - v1\n"
	oldModule := "kind: OCIExampleModule\nmetadata:\n  id: x\nspec:\n  repository: localhost:5000/a/x\n"
	suiteCases := map[string]string{
		"old shape":           oldSuite,
		"a module's file":     kafkaModuleFile,
		"empty":               "",
		"no id":               "babelsuite: suite/v1\nrepository: localhost:5000/a/x\ntags: [v1]\n",
		"no repository":       "babelsuite: suite/v1\nid: x\ntags: [v1]\n",
		"no tags":             "babelsuite: suite/v1\nid: x\nrepository: localhost:5000/a/x\n",
		"misspelt key":        "babelsuite: suite/v1\nid: x\nrepository: localhost:5000/a/x\ntags: [v1]\nowners: me\n",
		"a module-only key":   "babelsuite: suite/v1\nid: x\nrepository: localhost:5000/a/x\ntags: [v1]\nprovider: me\n",
		"tags that are blank": "babelsuite: suite/v1\nid: x\nrepository: localhost:5000/a/x\ntags: ['']\n",
	}
	for name, content := range suiteCases {
		_, err := ParseSuiteFile("my-suite/metadata.yaml", content)
		if err == nil {
			t.Errorf("suite, %s: want an error", name)
		} else if !strings.Contains(err.Error(), "my-suite/metadata.yaml") {
			t.Errorf("suite, %s: error %q does not name the file", name, err)
		}
	}
	if _, err := ParseSuiteFile("metadata.yaml", oldSuite); err == nil || !strings.Contains(err.Error(), "babelsuite: suite/v1") {
		t.Errorf("the old suite shape's error = %v, want it to say what the first line must be", err)
	}
	if _, err := ParseModuleFile("module.yaml", oldModule); err == nil || !strings.Contains(err.Error(), "babelsuite: module/v1") {
		t.Errorf("the old module shape's error = %v, want it to say what the first line must be", err)
	}
	if _, err := ParseModuleFile("module.yaml", spanDemoFile); err == nil {
		t.Error("a suite's file read as a module's must be refused")
	}
}

// Every metadata.yaml and module.yaml shipped with the examples, the tutorial, the
// e2e suites and the quick-start template is in the new shape and loads.
func TestEveryShippedSuiteAndModuleFileIsInTheNewShape(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	roots := []string{
		filepath.Join(root, "examples"),
		filepath.Join(root, "docs", "tutorial"),
		filepath.Join(root, "e2e"),
		filepath.Join(root, "backend", "cli", "ctl", "createcmd", "template"),
	}
	suitesChecked, modulesChecked := 0, 0
	for _, dir := range roots {
		err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil || entry.IsDir() {
				return walkErr
			}
			name := entry.Name()
			if name != "metadata.yaml" && name != "module.yaml" {
				return nil
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			slash := filepath.ToSlash(path)
			if name == "module.yaml" {
				if _, err := ParseModuleFile(slash, string(content)); err != nil {
					t.Error(err)
				}
				modulesChecked++
				return nil
			}
			// Only a suite's own metadata.yaml: the mock rules files end .metadata.yaml, not this name.
			if _, err := ParseSuiteFile(slash, string(content)); err != nil {
				t.Error(err)
			}
			suitesChecked++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if suitesChecked < 20 || modulesChecked < 5 {
		t.Fatalf("checked %d suite files and %d module files; the roots are wrong", suitesChecked, modulesChecked)
	}
}
