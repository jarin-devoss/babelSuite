package suites

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// MockFileVersion is the first line of every mock rules file.
const MockFileVersion = "mock/v1"

// MockFile is one mock/<service>/<call>.metadata.yaml: how one mocked call
// answers. Both loaders of a suite package, and the gateway config, read it
// through ParseMockFile, so a file means the same thing wherever it is read.
//
//	babelsuite: mock/v1
//	call: create-return          # its operationId in the contract under api/
//	contract: api/openapi/returns.yaml   # the file that defines it; file#Name for a .proto or .wsdl
//	service: returns-api         # the mock service it belongs to
//	speaks: rest                 # rest, soap, graphql, grpc, websocket, tcp, udp, async
//	answers: create-return.cue   # the answers, next to this file
//	runtimeUrl: /mocks/rest/...
//	delay: 120ms
//	checks:                      # what a request must have
//	  - query: scenario
//	    required: true
//	    pattern: ^(approved|manual-review)$
//	otherwise:                   # when no answer matches
//	  status: 422
//	state: {...}
type MockFile struct {
	Version    string            `yaml:"babelsuite"`
	Call       string            `yaml:"call"`
	Contract   string            `yaml:"contract"`
	Service    string            `yaml:"service"`
	Speaks     string            `yaml:"speaks,omitempty"`
	Answers    string            `yaml:"answers,omitempty"`
	RuntimeURL string            `yaml:"runtimeUrl,omitempty"`
	Delay      string            `yaml:"delay,omitempty"`
	Checks     []MockCheck       `yaml:"checks,omitempty"`
	Otherwise  *MockOtherwise    `yaml:"otherwise,omitempty"`
	State      *MockStateSection `yaml:"state,omitempty"`
}

// MockCheck is one thing a request must have. Exactly one of Query, Header and
// Path names the field.
type MockCheck struct {
	Query    string `yaml:"query,omitempty"`
	Header   string `yaml:"header,omitempty"`
	Path     string `yaml:"path,omitempty"`
	Required bool   `yaml:"required,omitempty"`
	Forward  bool   `yaml:"forward,omitempty"`
	Pattern  string `yaml:"pattern,omitempty"`
}

// MockOtherwise is what answers when no example matches.
type MockOtherwise struct {
	Mode        string       `yaml:"mode,omitempty"`
	ExampleName string       `yaml:"exampleName,omitempty"`
	ProxyURL    string       `yaml:"proxyUrl,omitempty"`
	Status      string       `yaml:"status,omitempty"`
	MediaType   string       `yaml:"mediaType,omitempty"`
	Body        string       `yaml:"body,omitempty"`
	Headers     []MockHeader `yaml:"headers,omitempty"`
}

// MockHeader is one header of a fallback answer.
type MockHeader struct {
	Name  string `yaml:"name,omitempty"`
	Value string `yaml:"value,omitempty"`
}

// MockStateSection is a mock's memory between calls, under the keys the docs give.
type MockStateSection struct {
	LookupKeyTemplate   string                    `yaml:"lookupKeyTemplate,omitempty"`
	MutationKeyTemplate string                    `yaml:"mutationKeyTemplate,omitempty"`
	Defaults            map[string]string         `yaml:"defaults,omitempty"`
	Transitions         []MockStateTransitionFile `yaml:"transitions,omitempty"`
}

// MockStateTransitionFile is one change to a mock's memory, after the example it names answers.
type MockStateTransitionFile struct {
	OnExample           string            `yaml:"onExample,omitempty"`
	MutationKeyTemplate string            `yaml:"mutationKeyTemplate,omitempty"`
	Set                 map[string]string `yaml:"set,omitempty"`
	Delete              []string          `yaml:"delete,omitempty"`
	Increment           map[string]int    `yaml:"increment,omitempty"`
}

// IsMockFilePath says whether a path in a suite package is a mock rules file.
func IsMockFilePath(filePath string) bool {
	return strings.HasPrefix(filePath, "mock/") && strings.HasSuffix(filePath, ".metadata.yaml")
}

// ParseMockFile reads one rules file. A file that is not `babelsuite: mock/v1`,
// that misses a field it needs, or that carries a key this version does not know
// is an error naming the file, never a mock that quietly goes missing.
func ParseMockFile(filePath, content string) (MockFile, error) {
	// The version is read first and on its own, so a file in another shape is
	// told what its first line must be, not given a list of keys it should not have.
	var header struct {
		Version string `yaml:"babelsuite"`
	}
	if err := yaml.Unmarshal([]byte(content), &header); err != nil {
		return MockFile{}, fmt.Errorf("%s: %w", filePath, err)
	}
	if strings.TrimSpace(header.Version) != MockFileVersion {
		return MockFile{}, fmt.Errorf("%s: the first line must be `babelsuite: %s` (found %q)", filePath, MockFileVersion, strings.TrimSpace(header.Version))
	}
	var file MockFile
	decoder := yaml.NewDecoder(bytes.NewReader([]byte(content)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&file); err != nil {
		if errors.Is(err, io.EOF) {
			return MockFile{}, fmt.Errorf("%s: the file is empty; its first line must be `babelsuite: %s`", filePath, MockFileVersion)
		}
		return MockFile{}, fmt.Errorf("%s: %w", filePath, err)
	}
	file.Call = strings.TrimSpace(file.Call)
	file.Service = strings.TrimSpace(file.Service)
	file.Speaks = strings.ToLower(strings.TrimSpace(file.Speaks))
	file.Answers = strings.TrimSpace(file.Answers)
	file.Contract = strings.TrimSpace(file.Contract)
	file.RuntimeURL = strings.TrimSpace(file.RuntimeURL)
	if file.Call == "" {
		return MockFile{}, fmt.Errorf("%s: `call` is missing: name the operation in the contract under api/", filePath)
	}
	if file.Service == "" {
		return MockFile{}, fmt.Errorf("%s: `service` is missing: name the mock service this call belongs to", filePath)
	}
	if err := file.checkContract(); err != nil {
		return MockFile{}, fmt.Errorf("%s: %w", filePath, err)
	}
	if file.Answers != "" {
		if path.IsAbs(file.Answers) || strings.Contains(file.Answers, "..") || strings.Contains(file.Answers, "\\") {
			return MockFile{}, fmt.Errorf("%s: `answers` must name a file next to this one, not %q", filePath, file.Answers)
		}
	}
	if _, err := file.DelayMillis(); err != nil {
		return MockFile{}, fmt.Errorf("%s: %w", filePath, err)
	}
	for index, check := range file.Checks {
		if _, _, err := check.field(); err != nil {
			return MockFile{}, fmt.Errorf("%s: checks[%d]: %w", filePath, index, err)
		}
	}
	return file, nil
}

// ContractFile is the file `contract:` names, without the `#Name` after it.
func (file MockFile) ContractFile() string {
	name, _, _ := strings.Cut(file.Contract, "#")
	return name
}

// ContractName is what follows the `#` of `contract:`: the rpc of a .proto, the service of a .wsdl.
func (file MockFile) ContractName() string {
	_, name, _ := strings.Cut(file.Contract, "#")
	return name
}

func (file MockFile) checkContract() error {
	if file.Contract == "" {
		return errors.New("`contract` is missing: name the file under api/ that defines this call, as `api/openapi/<file>.yaml`, or `api/proto/<file>.proto#<Rpc>` for gRPC")
	}
	name := file.ContractFile()
	if !strings.HasPrefix(name, "api/") || strings.Contains(name, "..") || strings.Contains(name, "\\") {
		return fmt.Errorf("`contract` must name a file under api/, not %q", name)
	}
	if file.Speaks == "grpc" && file.ContractName() == "" {
		return fmt.Errorf("`contract: %s` names no rpc: write it as %s#<Rpc>, exactly as the .proto spells it", file.Contract, name)
	}
	return nil
}

// DelayMillis is the delay in milliseconds: "120ms" is 120, "1s" is 1000.
func (file MockFile) DelayMillis() (int, error) {
	text := strings.TrimSpace(file.Delay)
	if text == "" {
		return 0, nil
	}
	delay, err := time.ParseDuration(text)
	if err != nil || delay < 0 {
		return 0, fmt.Errorf("`delay` must be a duration such as 120ms or 2s, not %q", text)
	}
	return int(delay / time.Millisecond), nil
}

// AnswersPath is the answers file as a path in the suite package: next to the rules file.
func (file MockFile) AnswersPath(filePath string) string {
	if file.Answers == "" {
		return ""
	}
	return path.Join(path.Dir(filePath), file.Answers)
}

func (check MockCheck) field() (source, name string, err error) {
	var named []string
	for _, candidate := range []struct{ source, name string }{{"query", check.Query}, {"header", check.Header}, {"path", check.Path}} {
		if strings.TrimSpace(candidate.name) != "" {
			named = append(named, candidate.source)
			source, name = candidate.source, strings.TrimSpace(candidate.name)
		}
	}
	if len(named) != 1 {
		return "", "", fmt.Errorf("name exactly one of query, header or path (found %d)", len(named))
	}
	return source, name, nil
}

// Constraints are the checks as the mock engine runs them.
func (file MockFile) Constraints() []ParameterConstraint {
	if len(file.Checks) == 0 {
		return nil
	}
	constraints := make([]ParameterConstraint, 0, len(file.Checks))
	for _, check := range file.Checks {
		source, name, _ := check.field()
		constraints = append(constraints, ParameterConstraint{
			Name: name, Source: source, Required: check.Required, Forward: check.Forward, Pattern: check.Pattern,
		})
	}
	return constraints
}

// Fallback is `otherwise` as the mock engine runs it.
func (file MockFile) Fallback() *MockFallback {
	if file.Otherwise == nil {
		return nil
	}
	fallback := &MockFallback{
		Mode:        file.Otherwise.Mode,
		ExampleName: file.Otherwise.ExampleName,
		ProxyURL:    file.Otherwise.ProxyURL,
		Status:      file.Otherwise.Status,
		MediaType:   file.Otherwise.MediaType,
		Body:        file.Otherwise.Body,
	}
	for _, header := range file.Otherwise.Headers {
		fallback.Headers = append(fallback.Headers, Header{Name: header.Name, Value: header.Value})
	}
	return fallback
}

// MockState is the state section as the mock engine runs it.
func (file MockFile) MockState() *MockState {
	if file.State == nil {
		return nil
	}
	state := &MockState{
		LookupKeyTemplate:   file.State.LookupKeyTemplate,
		MutationKeyTemplate: file.State.MutationKeyTemplate,
		Defaults:            file.State.Defaults,
	}
	for _, transition := range file.State.Transitions {
		state.Transitions = append(state.Transitions, MockStateTransition{
			OnExample:           transition.OnExample,
			MutationKeyTemplate: transition.MutationKeyTemplate,
			Set:                 transition.Set,
			Delete:              transition.Delete,
			Increment:           transition.Increment,
		})
	}
	return state
}

// MockFiles reads every mock rules file of a suite package, in path order. A
// file that cannot be read is left out of the result and named in the error, so
// the caller can tell the user instead of silently serving fewer mocks.
func MockFiles(files map[string]string) (map[string]MockFile, error) {
	parsed := map[string]MockFile{}
	var problems []error
	for _, filePath := range sortedPaths(files) {
		if !IsMockFilePath(filePath) {
			continue
		}
		file, err := ParseMockFile(filePath, files[filePath])
		if err != nil {
			problems = append(problems, err)
			continue
		}
		parsed[filePath] = file
	}
	return parsed, errors.Join(problems...)
}

// MockFilePaths lists the keys of a parsed set in path order.
func MockFilePaths(parsed map[string]MockFile) []string {
	paths := make([]string, 0, len(parsed))
	for filePath := range parsed {
		paths = append(paths, filePath)
	}
	sort.Strings(paths)
	return paths
}

// MockFileOf is the rules file for one operation of a service, the inverse of
// what the loaders read. answersPath is the answers file's path in the suite
// package; the file holds only its name, since it sits next to the rules file.
func MockFileOf(service string, operation APIOperation, answersPath string) MockFile {
	metadata := operation.MockMetadata
	file := MockFile{
		Version:    MockFileVersion,
		Call:       operation.ID,
		Contract:   operation.ContractPath,
		Service:    service,
		Speaks:     metadata.Adapter,
		Answers:    path.Base(strings.TrimSpace(answersPath)),
		RuntimeURL: metadata.RuntimeURL,
	}
	if strings.TrimSpace(answersPath) == "" {
		file.Answers = ""
	}
	if metadata.DelayMillis > 0 {
		file.Delay = fmt.Sprintf("%dms", metadata.DelayMillis)
	}
	for _, constraint := range metadata.ParameterConstraints {
		check := MockCheck{Required: constraint.Required, Forward: constraint.Forward, Pattern: constraint.Pattern}
		switch strings.ToLower(strings.TrimSpace(constraint.Source)) {
		case "header":
			check.Header = constraint.Name
		case "path":
			check.Path = constraint.Name
		default:
			check.Query = constraint.Name
		}
		file.Checks = append(file.Checks, check)
	}
	if fallback := metadata.Fallback; fallback != nil {
		file.Otherwise = &MockOtherwise{
			Mode: fallback.Mode, ExampleName: fallback.ExampleName, ProxyURL: fallback.ProxyURL,
			Status: fallback.Status, MediaType: fallback.MediaType, Body: fallback.Body,
		}
		for _, header := range fallback.Headers {
			file.Otherwise.Headers = append(file.Otherwise.Headers, MockHeader{Name: header.Name, Value: header.Value})
		}
	}
	if state := metadata.State; state != nil {
		file.State = &MockStateSection{
			LookupKeyTemplate: state.LookupKeyTemplate, MutationKeyTemplate: state.MutationKeyTemplate, Defaults: state.Defaults,
		}
		for _, transition := range state.Transitions {
			file.State.Transitions = append(file.State.Transitions, MockStateTransitionFile{
				OnExample: transition.OnExample, MutationKeyTemplate: transition.MutationKeyTemplate,
				Set: transition.Set, Delete: transition.Delete, Increment: transition.Increment,
			})
		}
	}
	return file
}
