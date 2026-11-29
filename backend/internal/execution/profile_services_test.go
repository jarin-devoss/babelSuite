package execution

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/babelsuite/babelsuite/internal/profiles"
	"github.com/babelsuite/babelsuite/internal/suites"
	"gopkg.in/yaml.v3"
)

// servicesSuite is a suite whose one profile is yaml.
func servicesSuite(t *testing.T, star, yaml string) (*profiles.Service, staticSuiteSource) {
	t.Helper()
	source := staticSuiteSource{items: map[string]suites.Definition{
		"services-suite": {
			ID: "services-suite", Title: "Services Suite", Repository: "localhost:5000/testing/services-suite",
			SuiteStar: star,
			Profiles:  []suites.ProfileOption{{FileName: "local.yaml", Label: "Local", Default: true}},
		},
	}}
	service := profiles.NewService(source, profiles.NewMemoryStore())
	if _, err := service.CreateProfile("services-suite", profiles.UpsertRequest{
		Name: "Typo", FileName: "typo.yaml", Description: "test", Scope: "Local", YAML: yaml, ExtendsID: "local",
	}); err != nil {
		t.Fatalf("create profile: %v", err)
	}
	return service, source
}

func TestLaunchFailsOnAServicesNameNoContainerStepHas(t *testing.T) {
	cases := map[string]struct{ name, want string }{
		"a misspelling": {"chekout", "services.chekout names no step that runs a container; those are: checkout"},
		"a mock":        {"stripe", "services.stripe is a mock step, which starts no container"},
		"a log step":    {"note", "services.note is a log step, which starts no container"},
	}
	for label, tc := range cases {
		t.Run(label, func(t *testing.T) {
			profileService, _ := servicesSuite(t, `stripe = mock.api(name="stripe")
note = log.info("hi", name="note")
checkout = test.run(name="checkout", image="busybox", commands=["true"])
`, "services:\n  "+tc.name+":\n    env:\n      A: b\n")
			service := NewService(profileService)
			defer service.Close()

			execution, err := service.CreateExecution(context.Background(), CreateRequest{SuiteID: "services-suite", Profile: "typo.yaml"})
			if err != nil {
				t.Fatalf("create execution: %v", err)
			}
			waitForExecutionTerminal(t, service, execution.ID)
			record, err := service.GetExecution(execution.ID, "")
			if err != nil {
				t.Fatal(err)
			}
			if record.Status != "Failed" {
				t.Fatalf("status = %s, want Failed", record.Status)
			}
			var log strings.Builder
			for _, event := range record.Events {
				log.WriteString(event.Text + "\n")
			}
			if !strings.Contains(log.String(), "profile typo.yaml: "+tc.want) {
				t.Fatalf("the run must say why; events:\n%s", log.String())
			}
		})
	}
}

// A name counts however little the entry under it holds, and a parent's names
// are checked with the child's.
func TestProfileServiceNamesAreCollected(t *testing.T) {
	first, err := parseManagedProfileYAML("services:\n  api:\n    memory: 1Gi\n  empty: {}\n  scalar: nothing\n")
	if err != nil {
		t.Fatal(err)
	}
	got := unionNames(unionNames(nil, first.ServiceNames), []string{"api", "worker"})
	slices.Sort(got)
	if want := []string{"api", "empty", "scalar", "worker"}; !slices.Equal(got, want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
}

func TestContainerEnvPrecedence(t *testing.T) {
	node := topologyNode{ID: "api", Name: "api", RuntimeEnv: map[string]string{"STEP": "suite", "SERVICE": "suite", "SECRET": "suite"}}
	service := &Service{executions: map[string]*executionState{"run": {runtime: executionRuntimeOverlay{
		Env:       map[string]string{"PROFILE": "profile", "STEP": "profile", "SERVICE": "profile", "SECRET": "profile"},
		Services:  map[string]serviceSpec{"api": {Env: map[string]string{"SERVICE": "services", "SECRET": "services"}}},
		SecretEnv: map[string]string{"SECRET": "secret"},
	}}}}

	got := service.resolveNodeRuntimeEnv("run", node)

	for key, want := range map[string]string{"PROFILE": "profile", "STEP": "suite", "SERVICE": "services", "SECRET": "secret"} {
		if got[key] != want {
			t.Errorf("%s = %q, want %q", key, got[key], want)
		}
	}
}

// Every example's profiles configure only steps the suite really starts under
// that profile, so a profile that switches a step off cannot still configure it.
func TestExampleProfilesNameRealSteps(t *testing.T) {
	catalog := exampleCatalog(t)
	checked := 0
	for _, suite := range catalog {
		byID := map[string]string{}
		for _, file := range suite.SourceFiles {
			if dir, name := path.Split(file.Path); dir == "profiles/" && strings.HasSuffix(name, ".yaml") {
				byID[strings.TrimSuffix(name, ".yaml")] = file.Content
			}
		}
		for id := range byID {
			env := map[string]string{}
			var names []string
			// Parents first, as a run merges them.
			var chain []profileRuntimeDocument
			for current := id; current != ""; {
				parsed, err := parseManagedProfileYAML(byID[current])
				if err != nil {
					t.Errorf("%s: profiles/%s.yaml: %v", suite.ID, current, err)
					break
				}
				chain = append([]profileRuntimeDocument{parsed}, chain...)
				current = extendsIDOf(byID[current])
			}
			for _, parsed := range chain {
				env = mergeRuntimeMaps(env, parsed.Env)
				names = unionNames(names, parsed.ServiceNames)
			}
			if len(names) == 0 {
				continue
			}
			resolved, err := suites.ResolveRuntimeWithEnv(suite, catalog, exampleModules, env)
			if err != nil {
				t.Errorf("%s under %s.yaml: %v", suite.ID, id, err)
				continue
			}
			checked++
			if err := suites.CheckProfileServices(id+".yaml", names, resolved.Nodes); err != nil {
				t.Errorf("%s: %v", suite.ID, err)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no example profile with services: was checked")
	}
}

// Tools read these themselves, so no file of a suite has to name them.
var keysReadByTools = map[string]bool{"NO_PROXY": true, "HTTP_PROXY": true, "HTTPS_PROXY": true}

// A setting nothing reads says something the run does not do. Every key of an
// example profile's env:, services.<step>.env and secretRefs, top-level or under
// services.<step>, has to be named by
// a file of its suite.
func TestExampleProfileKeysAreRead(t *testing.T) {
	checked := 0
	for _, suite := range suites.NewWorkspaceService().List() {
		var code strings.Builder
		for _, file := range suite.SourceFiles {
			if !strings.HasPrefix(file.Path, "profiles/") && !strings.HasSuffix(file.Path, ".md") {
				code.WriteString(file.Content + "\n")
			}
		}
		code.WriteString(suite.SuiteStar)
		for _, file := range suite.SourceFiles {
			if !strings.HasPrefix(file.Path, "profiles/") {
				continue
			}
			parsed, err := parseManagedProfileYAML(file.Content)
			if err != nil {
				t.Errorf("%s: %s: %v", suite.ID, file.Path, err)
				continue
			}
			var keys []string
			for key := range parsed.Env {
				keys = append(keys, key)
			}
			for _, service := range parsed.Services {
				for key := range service.Env {
					keys = append(keys, key)
				}
				for _, secret := range service.SecretRefs {
					keys = append(keys, secret.Key)
				}
			}
			for _, secret := range parsed.SecretRefs {
				keys = append(keys, secret.Key)
			}
			slices.Sort(keys)
			for _, key := range keys {
				checked++
				if !keysReadByTools[strings.ToUpper(key)] && !regexp.MustCompile(`\b`+regexp.QuoteMeta(key)+`\b`).MatchString(code.String()) {
					t.Errorf("%s: %s sets %s, which nothing in the suite reads", suite.ID, file.Path, key)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no example profile key was checked")
	}
}

// exampleCatalog is the examples under the repository names their metadata gives
// them, which is how one suite's dependencies.yaml refers to another.
func exampleCatalog(t *testing.T) []suites.Definition {
	t.Helper()
	catalog := suites.NewWorkspaceService().List()
	for index := range catalog {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", "oci-suites", catalog[index].ID, "metadata.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		var metadata struct {
			Spec struct {
				Repository string `yaml:"repository"`
				Version    string `yaml:"version"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal(data, &metadata); err != nil {
			t.Fatalf("%s: metadata.yaml: %v", catalog[index].ID, err)
		}
		if metadata.Spec.Repository == "" {
			t.Fatalf("%s: metadata.yaml names no repository", catalog[index].ID)
		}
		catalog[index].Repository = metadata.Spec.Repository
		if metadata.Spec.Version != "" {
			catalog[index].Version = metadata.Spec.Version
		}
	}
	return catalog
}

// exampleModules reads a module or plugin of the examples from disk.
func exampleModules(name string) (map[string]string, error) {
	files := map[string]string{}
	for _, dir := range []string{"oci-modules", "oci-plugins"} {
		matches, err := filepath.Glob(filepath.Join("..", "..", "..", "examples", dir, name, "*.star"))
		if err != nil {
			return nil, err
		}
		for _, match := range matches {
			data, err := os.ReadFile(match)
			if err != nil {
				return nil, err
			}
			files[filepath.Base(match)] = string(data)
		}
	}
	return files, nil
}

func extendsIDOf(yaml string) string {
	for _, line := range strings.Split(yaml, "\n") {
		if value, ok := strings.CutPrefix(line, "extendsId:"); ok {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
