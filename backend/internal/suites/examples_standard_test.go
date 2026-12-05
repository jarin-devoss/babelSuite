package suites

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/format"
	"cuelang.org/go/cue/parser"
	"gopkg.in/yaml.v3"
)

// One standard for what a suite holds under api/ and mock/, kept by this test over
// every suite BabelSuite ships: the examples, the tutorial, the quick-start
// template and the e2e suites. It is the audit that found the drift, turned into a
// check, so the drift cannot come back unnoticed:
//
//   - a mock's answers are CUE as CUE's own formatter writes it, with no \uXXXX escape;
//   - a mock's files are named after its operation: mock/<service>/<call>.cue and .metadata.yaml;
//   - the operation is defined by its contract, by exactly that name;
//   - the adapter fits the contract: .wsdl is soap, .proto is grpc, OpenAPI is rest;
//   - every file under mock/ belongs to a mock, and every .proto under api/ to a gRPC mock;
//   - api/ has one layout: api/openapi/, api/proto/, api/wsdl/;
//   - a .proto's fields are lower_snake_case, as BabelSuite's own protos are linted;
//   - the facts an answers file repeats from its rules file agree with it.

var uXXXX = regexp.MustCompile(`\\u[0-9a-fA-F]{4}`)
var protoFieldName = regexp.MustCompile(`(?m)^\s*(?:repeated\s+|optional\s+)?[A-Za-z_][\w.]*\s+(\w+)\s*=\s*\d+\s*;`)
var snakeCase = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// standardSuites is every directory that holds a suite.star, with its files.
func standardSuites(t *testing.T) map[string]map[string]string {
	t.Helper()
	root := filepath.Join("..", "..", "..")
	var bases []string
	collect := func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.IsDir() {
				bases = append(bases, filepath.Join(dir, entry.Name()))
			}
		}
	}
	collect(filepath.Join(root, "examples", "oci-suites"))
	collect(filepath.Join(root, "e2e", "suites"))
	collect(filepath.Join(root, "e2e", "load", "suites"))
	bases = append(bases, filepath.Join(root, "docs", "tutorial", "hello-api"), filepath.Join(root, "backend", "cli", "ctl", "createcmd", "template"))

	suites := map[string]map[string]string{}
	for _, base := range bases {
		if _, err := os.Stat(filepath.Join(base, "metadata.yaml")); err != nil {
			continue
		}
		files := map[string]string{}
		err := filepath.WalkDir(base, func(file string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, readErr := os.ReadFile(file)
			if readErr != nil {
				return readErr
			}
			rel, _ := filepath.Rel(base, file)
			files[filepath.ToSlash(rel)] = strings.ReplaceAll(string(data), "\r\n", "\n")
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		suites[filepath.ToSlash(base)] = files
	}
	if len(suites) < 30 {
		t.Fatalf("found %d suites; the roots are wrong", len(suites))
	}
	return suites
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func TestEverySuitesApiAndMockFilesKeepTheStandard(t *testing.T) {
	mocksChecked := 0
	for _, base := range sortedKeys(standardSuites(t)) {
		files := standardSuites(t)[base]
		suiteFile, err := ParseSuiteFile("metadata.yaml", files["metadata.yaml"])
		if err != nil {
			t.Errorf("%s: %v", base, err)
			continue
		}
		name := base + ": "

		// api/ has one layout, and the extension agrees with the folder.
		for _, file := range sortedKeys(files) {
			if !strings.HasPrefix(file, "api/") {
				continue
			}
			folder, ext := path.Dir(file), strings.ToLower(path.Ext(file))
			switch {
			case folder == "api/openapi" && (ext == ".yaml" || ext == ".yml"):
			case folder == "api/proto" && ext == ".proto":
			case folder == "api/wsdl" && ext == ".wsdl":
			default:
				t.Errorf("%s%s: api/ holds api/openapi/*.yaml, api/proto/*.proto and api/wsdl/*.wsdl, nothing else", name, file)
			}
		}

		// Every file under mock/ is the rules file or the answers of a mock.
		belongs := map[string]bool{}
		grpcContracts := map[string]bool{}
		for _, file := range sortedKeys(files) {
			if !strings.HasPrefix(file, "mock/") || !strings.HasSuffix(file, ".metadata.yaml") {
				continue
			}
			mocksChecked++
			rules, err := ParseMockFile(file, files[file])
			if err != nil {
				t.Errorf("%s%v", name, err)
				continue
			}
			label := name + file + ": "
			dir := path.Dir(file)
			belongs[file] = true
			belongs[path.Join(dir, rules.Call+".cue")] = true
			if path.Base(file) != rules.Call+".metadata.yaml" {
				t.Errorf("%sa mock's files are named after its operation: want %s", label, path.Join(dir, rules.Call+".metadata.yaml"))
			}
			if rules.Answers != rules.Call+".cue" {
				t.Errorf("%s`answers` is %q, want %q: the answers are named after the operation", label, rules.Answers, rules.Call+".cue")
			}
			cuePath := path.Join(dir, rules.Call+".cue")
			content, ok := files[cuePath]
			if !ok {
				t.Errorf("%sits answers file %s does not exist", label, cuePath)
				continue
			}
			checkAnswersFile(t, name+cuePath+": ", cuePath, content)
			checkAnswersHeader(t, name+cuePath+": ", suiteFile.ID, rules, cuePath, content, files, grpcContracts)
		}
		for _, file := range sortedKeys(files) {
			if strings.HasPrefix(file, "mock/") && !belongs[file] {
				t.Errorf("%s%s belongs to no mock: a file under mock/ is a rules file or the answers one names", name, file)
			}
			if strings.HasPrefix(file, "api/proto/") && strings.HasSuffix(file, ".proto") && !grpcContracts[file] {
				t.Errorf("%s%s is the contract of no gRPC mock: a .proto nothing answers is a placeholder", name, file)
			}
			if strings.HasSuffix(file, ".proto") {
				for _, match := range protoFieldName.FindAllStringSubmatch(files[file], -1) {
					if !snakeCase.MatchString(match[1]) {
						t.Errorf("%s%s: field %q is not lower_snake_case, as BabelSuite's own protos are linted", name, file, match[1])
					}
				}
			}
		}
	}
	if mocksChecked < 25 {
		t.Fatalf("checked %d mocks; the roots are wrong", mocksChecked)
	}
}

// checkAnswersFile: the answers are CUE, byte for byte what CUE's formatter writes.
func checkAnswersFile(t *testing.T, label, file, content string) {
	t.Helper()
	parsed, err := parser.ParseFile(file, []byte(content), parser.ParseComments)
	if err != nil {
		t.Errorf("%sis not CUE: %v", label, err)
		return
	}
	want, err := format.Node(parsed, format.Simplify())
	if err != nil {
		t.Errorf("%scannot be formatted: %v", label, err)
		return
	}
	if string(want) != content {
		t.Errorf("%sis not what CUE's formatter writes: run it through `cue fmt` (format.Simplify)", label)
	}
	if match := uXXXX.FindString(content); match != "" {
		t.Errorf("%scontains the escape %s: write the character, or a CUE multi-line string", label, match)
	}
}

// checkAnswersHeader: what the answers file repeats from the rules file agrees with it, and the
// contract it names exists, defines the operation by exactly the name the mock calls it, and fits the adapter.
func checkAnswersHeader(t *testing.T, label, suiteID string, rules MockFile, cuePath, content string, files map[string]string, grpcContracts map[string]bool) {
	t.Helper()
	value := cuecontext.New().CompileString(content)
	if err := value.Err(); err != nil {
		t.Errorf("%s%v", label, err)
		return
	}
	text := func(name string) string {
		field := value.LookupPath(cue.ParsePath(name))
		if !field.Exists() {
			return ""
		}
		s, _ := field.String()
		return s
	}
	for _, check := range []struct{ field, want string }{
		{"suite", suiteID},
		{"artifact", cuePath},
		{"operationId", rules.Call},
		{"adapter", rules.Speaks},
		{"runtimeUrl", rules.RuntimeURL},
		{"resolverUrl", "/internal/mock-data/" + suiteID + "/" + rules.Service + "/" + rules.Call},
	} {
		if got := text(check.field); got != check.want {
			t.Errorf("%s`%s` is %q, but its rules file says %q", label, check.field, got, check.want)
		}
	}

	contract, fragment, _ := strings.Cut(text("contractPath"), "#")
	body, ok := files[contract]
	if !ok {
		t.Errorf("%s`contractPath` names %q, which is not among the suite's files", label, contract)
		return
	}
	switch strings.ToLower(path.Ext(contract)) {
	case ".proto":
		grpcContracts[contract] = true
		if rules.Speaks != "grpc" {
			t.Errorf("%sits contract %s is a .proto, so it speaks grpc, not %q", label, contract, rules.Speaks)
		}
		// The engine takes the rpc named after the call, in PascalCase, until the rules file names it.
		if fragment != pascalIdentifier(rules.Call) {
			t.Errorf("%s`contractPath` names the rpc %q; the engine looks for %q, the call in PascalCase", label, fragment, pascalIdentifier(rules.Call))
		}
		if !regexp.MustCompile(`rpc\s+` + regexp.QuoteMeta(fragment) + `\s*\(`).MatchString(body) {
			t.Errorf("%s%s defines no rpc %s", label, contract, fragment)
		}
	case ".wsdl":
		if rules.Speaks != "soap" {
			t.Errorf("%sits contract %s is a .wsdl, so it speaks soap, not %q", label, contract, rules.Speaks)
		}
		if !strings.Contains(body, `name="`+fragment+`"`) {
			t.Errorf("%s%s defines nothing named %s", label, contract, fragment)
		}
	default:
		if rules.Speaks != "rest" {
			t.Errorf("%sits contract %s is OpenAPI, so it speaks rest, not %q", label, contract, rules.Speaks)
		}
		var document map[string]any
		if err := yaml.Unmarshal([]byte(body), &document); err != nil {
			t.Errorf("%s%s: %v", label, contract, err)
			return
		}
		node := any(document)
		for _, part := range strings.Split(strings.TrimPrefix(fragment, "/"), "/") {
			part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
			next, ok := node.(map[string]any)
			if !ok {
				node = nil
				break
			}
			node = next[part]
		}
		operation, _ := node.(map[string]any)
		if id, _ := operation["operationId"].(string); id != rules.Call {
			t.Errorf("%s%s#%s has operationId %q, but the mock calls it %q: one name, matched exactly", label, contract, fragment, id, rules.Call)
		}
	}
}

// pascalIdentifier is the call as the engine derives an rpc name: create-return -> CreateReturn.
func pascalIdentifier(call string) string {
	var out strings.Builder
	upper := true
	for _, r := range call {
		switch {
		case r == '-' || r == '_' || r == ' ' || r == '.':
			upper = true
		case upper:
			out.WriteString(strings.ToUpper(string(r)))
			upper = false
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}
