package suites

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The checks below run on every PR and read the example suites as files. They stop
// the faults the examples used to carry: a test script that asserts nothing, a
// report that says "no failures" whatever happened, a file no suite uses, a step
// keyword nobody reads, and a .proto that does not compile.

const examplesRoot = "../../../examples/oci-suites"

func exampleSuiteDirs(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(examplesRoot)
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() {
			dirs = append(dirs, entry.Name())
		}
	}
	if len(dirs) == 0 {
		t.Fatal("no example suites found")
	}
	return dirs
}

func exampleFiles(t *testing.T, suite string) map[string]string {
	t.Helper()
	files := map[string]string{}
	base := filepath.Join(examplesRoot, suite)
	err := filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		rel, _ := filepath.Rel(base, path)
		files[filepath.ToSlash(rel)] = strings.ReplaceAll(string(data), "\r\n", "\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Every example suite's suite.star evaluates, with its default profile's env, by
// the real interpreter. A keyword a step does not read, a helper that does not
// exist or a bad load fails here.
func TestEveryExampleSuiteEvaluates(t *testing.T) {
	for _, suite := range exampleSuiteDirs(t) {
		suite := suite
		t.Run(suite, func(t *testing.T) {
			files := exampleFiles(t, suite)
			star, ok := files["suite.star"]
			if !ok {
				t.Skip("no suite.star")
			}
			if _, err := evalStarlarkTopologyWithEnv(star, docsModuleResolver, defaultProfileEnvFromFiles(files)); err != nil {
				t.Fatalf("suite.star does not evaluate: %v", err)
			}
		})
	}
}

// defaultProfileEnvFromFiles reads the env: of the profile marked default: true.
func defaultProfileEnvFromFiles(files map[string]string) map[string]string {
	env := map[string]string{}
	names := make([]string, 0)
	for name := range files {
		if strings.HasPrefix(name, "profiles/") && strings.HasSuffix(name, ".yaml") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		var profile struct {
			Default bool              `yaml:"default"`
			Env     map[string]string `yaml:"env"`
		}
		if err := yaml.Unmarshal([]byte(files[name]), &profile); err != nil || !profile.Default {
			continue
		}
		for key, value := range profile.Env {
			env[key] = value
		}
	}
	return env
}

var literalAssert = regexp.MustCompile(`(?m)^\s*assert\s+f?(?:"[^"]*"|'[^']*')\s*(?:,.*)?$`)

var assertsSomething = regexp.MustCompile(`(?m)\bassert\b|\bcheck\(|\bexpect\(|\braise\b|sys\.exit\(|process\.exit\(|\$fatal|exit 1|\bfinish\(`)

// A script a suite runs as a test or a task is more than a placeholder: a test
// asserts something, and no script is a print and a constant.
func TestExampleScriptsAreNotPlaceholders(t *testing.T) {
	for _, suite := range exampleSuiteDirs(t) {
		for name, text := range exampleFiles(t, suite) {
			if !strings.HasPrefix(name, "tests/") && !strings.HasPrefix(name, "tasks/") {
				continue
			}
			ext := filepath.Ext(name)
			if ext != ".py" && ext != ".ts" && ext != ".js" && ext != ".sh" {
				continue
			}
			if strings.HasPrefix(name, "tests/") && !assertsSomething.MatchString(text) {
				t.Errorf("%s/%s is a test that asserts nothing", suite, name)
			}
			if literalAssert.MatchString(text) { // assert of a string literal is always true
				t.Errorf("%s/%s asserts a string literal, which is always true", suite, name)
			}
		}
	}
}

var hardCodedFailures = regexp.MustCompile(`failures="0"|failures='0'|failures=\\"0\\"`)

// A JUnit report is written from what ran. A literal failures="0" says nothing
// went wrong whatever happened.
func TestExampleReportsAreNotHardCoded(t *testing.T) {
	for _, suite := range exampleSuiteDirs(t) {
		for name, text := range exampleFiles(t, suite) {
			if hardCodedFailures.MatchString(text) {
				t.Errorf("%s/%s writes a report with a literal failures=\"0\"", suite, name)
			}
		}
	}
}

// Every file of an example suite is used: by suite.star (a file=, a plan=, a
// service file), by a mock, by the contract a mock names, by a profile, or by
// another file that is. A file nothing names is dead weight a reader trusts.
// A file's own text is no reference to it, and nothing under mock/ is exempt but
// the rules files, which are the mocks themselves (a .cue must be named by one).
func TestExampleFilesAreAllReferenced(t *testing.T) {
	alwaysUsed := map[string]bool{"suite.star": true, "metadata.yaml": true, "README.md": true, "dependencies.yaml": true, "pre-hook.star": true}
	for _, suite := range exampleSuiteDirs(t) {
		files := exampleFiles(t, suite)
		for name := range files {
			switch {
			case alwaysUsed[name], strings.HasPrefix(name, "profiles/"):
				continue
			case strings.HasPrefix(name, "mock/") && strings.HasSuffix(name, ".metadata.yaml"):
				continue
			}
			// What the other files say, not what this one says of itself.
			var others strings.Builder
			for other, text := range files {
				if other == name || strings.HasPrefix(other, "profiles/") || other == "README.md" {
					continue
				}
				others.WriteString(text)
				others.WriteString("\n")
			}
			corpus := others.String()
			if strings.HasPrefix(name, "api/") && strings.Contains(corpus, filepath.ToSlash(name)) {
				// A contract is named by a mock's contractPath.
				continue
			}
			if strings.Contains(corpus, filepath.Base(name)) {
				continue
			}
			t.Errorf("%s/%s is used by nothing in the suite", suite, name)
		}
	}
}

var protoMessage = regexp.MustCompile(`(?m)^\s*(?:message|enum)\s+(\w+)`)
var protoRPC = regexp.MustCompile(`rpc\s+\w+\s*\(\s*(?:stream\s+)?([\w.]+)\s*\)\s*returns\s*\(\s*(?:stream\s+)?([\w.]+)\s*\)`)

// Every .proto names only messages it defines. (The gRPC front end compiles them
// for real at run time; this keeps an undefined message out of the examples.)
func TestExampleProtosDefineTheirMessages(t *testing.T) {
	for _, suite := range exampleSuiteDirs(t) {
		for name, text := range exampleFiles(t, suite) {
			if !strings.HasSuffix(name, ".proto") {
				continue
			}
			defined := map[string]bool{}
			for _, match := range protoMessage.FindAllStringSubmatch(text, -1) {
				defined[match[1]] = true
			}
			for _, match := range protoRPC.FindAllStringSubmatch(text, -1) {
				for _, used := range match[1:] {
					if !defined[strings.TrimPrefix(used, ".")] && !strings.Contains(used, ".") {
						t.Errorf("%s/%s: rpc uses %s, which it does not define", suite, name, used)
					}
				}
			}
		}
	}
}

var imageSetting = regexp.MustCompile(`(?m)\bimage\s*[=:]\s*"([^"\s]+)"`)

// Every image an example or a module names has a tag that is not "latest" (or a
// digest). An image with no tag changes under a suite that was green yesterday.
func TestExampleAndModuleImagesArePinned(t *testing.T) {
	roots := []string{examplesRoot, "../../../examples/oci-modules", "../stdlib/modules"}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			switch filepath.Ext(path) {
			case ".star", ".yaml", ".py":
			default:
				return nil
			}
			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			for _, match := range imageSetting.FindAllStringSubmatch(string(data), -1) {
				image := match[1]
				if strings.Contains(image, "@sha256:") {
					continue
				}
				name := image[strings.LastIndex(image, "/")+1:]
				tag := ""
				if colon := strings.LastIndex(name, ":"); colon >= 0 {
					tag = name[colon+1:]
				}
				if tag == "" || tag == "latest" {
					t.Errorf("%s names the image %q with no pinned tag", path, image)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

var composeImage = regexp.MustCompile(`(?m)^\s*image:\s*(\S+)`)

// The demo's images are pinned too: a demo that worked yesterday must not change
// under someone today. A tag may be a ${VARIABLE:-default}; the default is checked.
func TestDemoImagesArePinned(t *testing.T) {
	data, err := os.ReadFile("../../../demo/docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, match := range composeImage.FindAllStringSubmatch(string(data), -1) {
		image := match[1]
		checked++
		name := image[strings.LastIndex(image, "/")+1:]
		colon := strings.LastIndex(name, ":")
		if colon < 0 {
			t.Errorf("demo/docker-compose.yml names the image %q with no tag", image)
			continue
		}
		tag := name[colon+1:]
		if open := strings.Index(tag, ":-"); open >= 0 {
			tag = strings.TrimSuffix(tag[open+2:], "}")
		}
		if tag == "" || tag == "latest" {
			t.Errorf("demo/docker-compose.yml names the image %q with no pinned tag", image)
		}
	}
	if checked < 4 {
		t.Fatalf("found %d images in the demo's compose file; the scan is broken", checked)
	}
}

// The examples are written by hand, so none says it is generated: a header that
// says "DO NOT EDIT" on a file people edit sends the next reader to the wrong place.
func TestExampleMocksDoNotClaimToBeGenerated(t *testing.T) {
	for _, suite := range exampleSuiteDirs(t) {
		for name, text := range exampleFiles(t, suite) {
			if strings.HasSuffix(name, ".cue") && strings.Contains(text, "DO NOT EDIT") {
				t.Errorf("%s/%s says it is generated, but it is edited by hand", suite, name)
			}
		}
	}
}
