package suites

import (
	"gopkg.in/yaml.v3"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const returnsCreateReturn = `# How one mocked call answers. The answers are in create-return.cue.
babelsuite: mock/v1
call: create-return
contract: api/openapi/returns.yaml
service: returns-api
speaks: rest
answers: create-return.cue
runtimeUrl: /mocks/rest/returns-control-plane/returns-api/returns?scenario=approved
delay: 120ms
checks:
  - query: scenario
    required: true
    pattern: ^(approved|manual-review)$
  - header: x-suite-profile
    forward: true
otherwise:
  mode: static
  status: '422'
  mediaType: application/json
  body: '{"code": "UNKNOWN_RETURN_SCENARIO"}'
  headers:
    - name: x-mock-fallback
      value: create
state:
  mutationKeyTemplate: return:{{ response.body.returnId }}
  defaults:
    status: created
  transitions:
    - onExample: approved-standard
      set:
        status: approved
      increment:
        attempts: 1
`

const returnsContract = `openapi: 3.1.0
info:
  title: Returns
paths:
  /returns:
    post:
      operationId: create-return
`

func TestAMockFileInTheNewShapeLoadsItsOperation(t *testing.T) {
	surfaces, err := SurfacesFromFiles(map[string]string{"mock/returns/create-return.metadata.yaml": returnsCreateReturn, "api/openapi/returns.yaml": returnsContract})
	if err != nil {
		t.Fatal(err)
	}
	if len(surfaces) != 1 || surfaces[0].ID != "returns-api" || len(surfaces[0].Operations) != 1 {
		t.Fatalf("surfaces = %+v, want one surface returns-api with one operation", surfaces)
	}
	operation := surfaces[0].Operations[0]
	metadata := operation.MockMetadata
	if operation.ContractPath != "api/openapi/returns.yaml" || operation.Method != "POST" || operation.Name != "/returns" {
		t.Errorf("contract %q, %s %s: want it matched to api/openapi/returns.yaml, POST /returns", operation.ContractPath, operation.Method, operation.Name)
	}
	if operation.ID != "create-return" || operation.MockPath != "mock/returns/create-return.cue" {
		t.Errorf("operation = %q answered from %q", operation.ID, operation.MockPath)
	}
	if metadata.Adapter != "rest" || metadata.DelayMillis != 120 || metadata.MetadataPath != "mock/returns/create-return.metadata.yaml" {
		t.Errorf("metadata = %+v", metadata)
	}
	if !strings.HasPrefix(metadata.RuntimeURL, "/mocks/rest/returns-control-plane/returns-api/returns") {
		t.Errorf("runtimeUrl = %q", metadata.RuntimeURL)
	}
	if len(metadata.ParameterConstraints) != 2 ||
		metadata.ParameterConstraints[0] != (ParameterConstraint{Name: "scenario", Source: "query", Required: true, Pattern: "^(approved|manual-review)$"}) ||
		metadata.ParameterConstraints[1] != (ParameterConstraint{Name: "x-suite-profile", Source: "header", Forward: true}) {
		t.Errorf("checks = %+v", metadata.ParameterConstraints)
	}
	if metadata.Fallback == nil || metadata.Fallback.Status != "422" || len(metadata.Fallback.Headers) != 1 || metadata.Fallback.Headers[0].Value != "create" {
		t.Errorf("otherwise = %+v", metadata.Fallback)
	}
	if metadata.State == nil || metadata.State.MutationKeyTemplate != "return:{{ response.body.returnId }}" ||
		metadata.State.Defaults["status"] != "created" || len(metadata.State.Transitions) != 1 ||
		metadata.State.Transitions[0].OnExample != "approved-standard" || metadata.State.Transitions[0].Increment["attempts"] != 1 {
		t.Errorf("state = %+v", metadata.State)
	}
}

func TestAMockFileWrittenFromAnOperationReadsBackTheSame(t *testing.T) {
	path := "mock/returns/create-return.metadata.yaml"
	first, err := ParseMockFile(path, returnsCreateReturn)
	if err != nil {
		t.Fatal(err)
	}
	surfaces, err := SurfacesFromFiles(map[string]string{path: returnsCreateReturn, "api/openapi/returns.yaml": returnsContract})
	if err != nil {
		t.Fatal(err)
	}
	written := MockFileOf("returns-api", surfaces[0].Operations[0], surfaces[0].Operations[0].MockPath)
	second, err := ParseMockFile(path, marshalForTest(t, written))
	if err != nil {
		t.Fatal(err)
	}
	if marshalForTest(t, first) != marshalForTest(t, second) {
		t.Fatalf("written and read back differ:\n%s\n---\n%s", marshalForTest(t, first), marshalForTest(t, second))
	}
}

func TestAMockFileThatIsNotTheNewShapeIsRefusedWithAMessageNamingIt(t *testing.T) {
	old := "apiVersion: mocks.babelsuite.io/v1alpha1\nkind: MockOperation\nmetadata:\n  operationId: x\nspec:\n  adapter: rest\n"
	cases := map[string]string{
		"old shape":         old,
		"no first line":     "call: x\nservice: y\n",
		"wrong version":     "babelsuite: mock/v9\ncall: x\nservice: y\n",
		"empty":             "",
		"no call":           "babelsuite: mock/v1\nservice: y\n",
		"no service":        "babelsuite: mock/v1\ncall: x\n",
		"misspelt key":      "babelsuite: mock/v1\ncall: x\ncontract: api/openapi/x.yaml\nservice: y\ndelays: 1s\n",
		"state key by case": "babelsuite: mock/v1\ncall: x\ncontract: api/openapi/x.yaml\nservice: y\nstate:\n  lookupkeytemplate: a\n",
		"bad delay":         "babelsuite: mock/v1\ncall: x\ncontract: api/openapi/x.yaml\nservice: y\ndelay: soon\n",
		"check names two":   "babelsuite: mock/v1\ncall: x\ncontract: api/openapi/x.yaml\nservice: y\nchecks:\n  - query: a\n    header: b\n",
		"check names none":  "babelsuite: mock/v1\ncall: x\ncontract: api/openapi/x.yaml\nservice: y\nchecks:\n  - required: true\n",
		"answers escapes":   "babelsuite: mock/v1\ncall: x\ncontract: api/openapi/x.yaml\nservice: y\nanswers: ../other.cue\n",
	}
	for name, content := range cases {
		_, err := ParseMockFile("mock/y/x.metadata.yaml", content)
		if err == nil {
			t.Errorf("%s: want an error", name)
			continue
		}
		if !strings.Contains(err.Error(), "mock/y/x.metadata.yaml") {
			t.Errorf("%s: error %q does not name the file", name, err)
		}
	}
	_, err := ParseMockFile("mock/y/x.metadata.yaml", old)
	if err == nil || !strings.Contains(err.Error(), "babelsuite: mock/v1") {
		t.Errorf("the old shape's error = %v, want it to say what the first line must be", err)
	}
}

func TestOneBrokenMockFileIsNamedAndTheOthersStillLoad(t *testing.T) {
	surfaces, err := SurfacesFromFiles(map[string]string{
		"mock/a/good.metadata.yaml": "babelsuite: mock/v1\ncall: good\ncontract: api/openapi/good.yaml\nservice: a\nspeaks: rest\n",
		"api/openapi/good.yaml":     "paths:\n  /g:\n    get:\n      operationId: good\n",
		"mock/b/bad.metadata.yaml":  "apiVersion: mocks.babelsuite.io/v1alpha1\n",
	})
	if err == nil || !strings.Contains(err.Error(), "mock/b/bad.metadata.yaml") {
		t.Fatalf("error = %v, want it to name mock/b/bad.metadata.yaml", err)
	}
	if len(surfaces) != 1 || surfaces[0].ID != "a" {
		t.Fatalf("surfaces = %+v, want the good file's surface", surfaces)
	}
}

// Every mock rules file in the examples, the tutorial and the e2e suites is in the new shape and loads.
func TestEveryShippedMockFileIsInTheNewShape(t *testing.T) {
	roots := []string{
		filepath.Join("..", "..", "..", "examples", "oci-suites"),
		filepath.Join("..", "..", "..", "docs", "tutorial"),
		filepath.Join("..", "..", "..", "e2e"),
		filepath.Join("..", "..", "cli", "ctl", "createcmd", "template"),
	}
	checked := 0
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil || entry.IsDir() || !strings.HasSuffix(path, ".metadata.yaml") || !strings.Contains(filepath.ToSlash(path), "/mock/") {
				return walkErr
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if _, err := ParseMockFile(filepath.ToSlash(path), string(content)); err != nil {
				t.Error(err)
			}
			checked++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked < 25 {
		t.Fatalf("checked only %d mock files; the roots are wrong", checked)
	}
}

func marshalForTest(t *testing.T, value any) string {
	t.Helper()
	body, err := yaml.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}
