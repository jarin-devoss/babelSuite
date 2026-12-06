// Package docs holds no code: its tests keep the documentation in step with the
// code. UPDATE_DOCS=1 rewrites the generated blocks.
package docs

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

const root = "../../.."

func read(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

// goSources is every non-test Go file under the backend folders, by path.
func goSources(t *testing.T, folders ...string) map[string]string {
	t.Helper()
	sources := map[string]string{}
	for _, folder := range folders {
		err := filepath.WalkDir(filepath.Join(root, "backend", folder), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sources[filepath.ToSlash(path)] = string(data)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return sources
}

// markdownPages is the root README and every page under docs/.
func markdownPages(t *testing.T) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(root, "docs", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	pages := []string{"README.md", "demo/README.md"}
	for _, match := range matches {
		pages = append(pages, "docs/"+filepath.Base(match))
	}
	return pages
}

// checkBlock compares the text between a page's markers with want.
func checkBlock(t *testing.T, page, name, want string) {
	t.Helper()
	start, end := "<!-- generated:"+name+" -->\n", "<!-- /generated:"+name+" -->"
	text := read(t, page)
	from := strings.Index(text, start)
	to := strings.Index(text, end)
	if from < 0 || to < from {
		t.Fatalf("%s has no %s block", page, name)
	}
	from += len(start)
	if text[from:to] == want {
		return
	}
	if os.Getenv("UPDATE_DOCS") == "" {
		t.Fatalf("the %s table in %s is out of date; run with UPDATE_DOCS=1", name, page)
	}
	path := filepath.Join(root, page)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	updated := text[:from] + want + text[to:]
	if strings.Contains(string(original), "\r\n") {
		updated = strings.ReplaceAll(updated, "\n", "\r\n")
	}
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
}

var route = regexp.MustCompile(`"(GET|POST|PUT|PATCH|DELETE) (/[^" ]*)"`)

// A route registered with no method answers every method, and is listed as ANY: leaving
// it out hid the mock engine's own routes and the relay an agent's mock calls go through.
var anyRoute = regexp.MustCompile(`HandleFunc\(\w+, "(/[^" ]*)"`)

// api.md lists every route a process serves, from the registrations in the code.
func TestAPIPageListsEveryRoute(t *testing.T) {
	// By server: the control plane and the remote agent may serve the same path.
	found := map[string]map[string]bool{"Control plane": {}, "Remote agent": {}}
	for path, source := range goSources(t, "internal", "cmd") {
		server := "Control plane"
		if strings.Contains(path, "/cmd/agent/") || strings.HasSuffix(path, "internal/agent/handler.go") {
			server = "Remote agent"
		}
		for _, match := range route.FindAllStringSubmatch(source, -1) {
			found[server][match[2]+" "+match[1]] = true
		}
		for _, match := range anyRoute.FindAllStringSubmatch(source, -1) {
			found[server][match[1]+" ANY"] = true
		}
	}
	if total := len(found["Control plane"]); total < 50 {
		t.Fatalf("only %d routes were found: the scan is broken", total)
	}
	var table strings.Builder
	for _, server := range []string{"Control plane", "Remote agent"} {
		fmt.Fprintf(&table, "\n### %s\n\n| Method | Path |\n|--------|------|\n", server)
		keys := make([]string, 0, len(found[server]))
		for key := range found[server] {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			path, method, _ := strings.Cut(key, " ")
			fmt.Fprintf(&table, "| `%s` | `%s` |\n", method, path)
		}
	}
	table.WriteString("\n")
	checkBlock(t, "docs/api.md", "routes", table.String())
}

var envRead = regexp.MustCompile(`(?:Getenv|LookupEnv|envOr|boolEnv|intEnv|durationOr|firstEnvValue|getenv|value)\("([A-Z][A-Z0-9_]{2,})"`)

// Every variable a binary reads is in the reference, and the reference names
// none that nothing reads.
func TestConfigurationDocumentsEveryVariable(t *testing.T) {
	inCode := map[string]bool{}
	var all strings.Builder
	for _, source := range goSources(t, "internal", "cmd", "cli", "pkg") {
		all.WriteString(source)
		for _, match := range envRead.FindAllStringSubmatch(source, -1) {
			inCode[match[1]] = true
		}
	}
	if len(inCode) < 40 {
		t.Fatalf("only %d variables were found: the scan is broken", len(inCode))
	}
	var pages strings.Builder
	for _, page := range []string{"docs/configuration.md", "docs/agents.md", "docs/mcp.md", "docs/cli.md"} {
		pages.WriteString(read(t, page))
	}
	for name := range inCode {
		if !regexp.MustCompile(`\b` + name + `\b`).MatchString(pages.String()) {
			t.Errorf("%s is read by the code and documented in none of configuration.md, agents.md, mcp.md, cli.md", name)
		}
	}

	row := regexp.MustCompile("(?m)^\\| `([A-Z][A-Z0-9_]{2,})` \\|")
	for _, match := range row.FindAllStringSubmatch(read(t, "docs/configuration.md"), -1) {
		// OTEL_RESOURCE_ATTRIBUTES is read by the OpenTelemetry SDK itself.
		if match[1] != "OTEL_RESOURCE_ATTRIBUTES" && !strings.Contains(all.String(), `"`+match[1]+`"`) {
			t.Errorf("configuration.md documents %s, which nothing reads", match[1])
		}
	}
}

var probe = regexp.MustCompile(`\{Name: "([a-z-]+)", Required: (true|false)`)

// The readiness tables name every subsystem, and say rightly which are required.
func TestReadinessTablesMatchTheProbes(t *testing.T) {
	probes := probe.FindAllStringSubmatch(read(t, "backend/internal/app/health.go"), -1)
	if len(probes) < 5 {
		t.Fatalf("only %d probes were found: the scan is broken", len(probes))
	}
	operations := read(t, "docs/operations.md")
	for _, match := range probes {
		name, required := match[1], "No"
		if match[2] == "true" {
			required = "Yes"
		}
		if row := fmt.Sprintf("| `%s` | %s |", name, required); !strings.Contains(operations, row) {
			t.Errorf("operations.md lacks the row %q", row)
		}
		if !strings.Contains(read(t, "docs/control-plane.md"), "- `"+name+"`\n") {
			t.Errorf("control-plane.md does not list the %s subsystem", name)
		}
	}
}

var uiRoute = regexp.MustCompile(`<Route path='(/[^']*)'`)

// index.md describes every page of the UI.
func TestIndexListsEveryUIRoute(t *testing.T) {
	routes := uiRoute.FindAllStringSubmatch(read(t, "frontend/src/App.tsx"), -1)
	if len(routes) < 10 {
		t.Fatalf("only %d routes were found: the scan is broken", len(routes))
	}
	index := read(t, "docs/index.md")
	for _, match := range routes {
		path := match[1]
		if strings.HasPrefix(path, "/settings/") {
			path = "/settings/*"
		}
		if !strings.Contains(index, "`"+path+"`") {
			t.Errorf("index.md does not describe the %s page", match[1])
		}
	}
}

// A count of the examples goes stale with the next one, so no page states one.
func TestNoPageStatesHowManyExamplesThereAre(t *testing.T) {
	count := regexp.MustCompile(`(?i)\b([5-9]|[1-9][0-9]+|five|six|seven|eight|nine|ten|eleven|twelve|thirteen|fourteen|fifteen|sixteen|seventeen|eighteen|nineteen|twenty) ((production-realistic|runnable|example|bundled|lua) )*(suites|plugins|modules)\b`)
	for _, page := range markdownPages(t) {
		for _, match := range count.FindAllString(read(t, page), -1) {
			t.Errorf("%s states a count that will go stale: %q", page, match)
		}
	}
}

func TestReadmeListsEveryExample(t *testing.T) {
	text := read(t, "README.md")
	_, section, found := strings.Cut(text, "## Example Suites\n")
	if !found {
		t.Fatal("README.md has no Example Suites section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	var listed []string
	for _, match := range regexp.MustCompile(`\]\(examples/oci-suites/([a-z0-9-]+)/\)`).FindAllStringSubmatch(section, -1) {
		listed = append(listed, match[1])
	}
	entries, err := os.ReadDir(filepath.Join(root, "examples", "oci-suites"))
	if err != nil {
		t.Fatal(err)
	}
	var folders []string
	for _, entry := range entries {
		if entry.IsDir() {
			folders = append(folders, entry.Name())
		}
	}
	slices.Sort(listed)
	listed = slices.Compact(listed)
	slices.Sort(folders)
	if !slices.Equal(listed, folders) {
		t.Fatalf("README.md lists %v\nthe examples are %v", listed, folders)
	}
}

var (
	link       = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	codeFence  = regexp.MustCompile("(?s)```.*?```")
	heading    = regexp.MustCompile(`(?m)^#{1,6} +(.+)$`)
	slugRemove = regexp.MustCompile(`[^a-z0-9_ -]`)
)

// anchors is the ids a Markdown file's headings get.
func anchors(text string) map[string]bool {
	ids := map[string]bool{}
	for _, match := range heading.FindAllStringSubmatch(codeFence.ReplaceAllString(text, ""), -1) {
		slug := slugRemove.ReplaceAllString(strings.ToLower(match[1]), "")
		ids[strings.ReplaceAll(strings.TrimSpace(slug), " ", "-")] = true
	}
	return ids
}

// mkdocs checks the links under docs/. This checks the READMEs it does not see.
func TestRelativeLinksResolve(t *testing.T) {
	readmes := []string{"README.md", "demo/README.md"}
	for _, pattern := range []string{"examples/*/*/README.md", "examples/*/README.md"} {
		matches, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(pattern)))
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range matches {
			rel, err := filepath.Rel(root, match)
			if err != nil {
				t.Fatal(err)
			}
			readmes = append(readmes, filepath.ToSlash(rel))
		}
	}
	checked := 0
	for _, page := range readmes {
		for _, match := range link.FindAllStringSubmatch(codeFence.ReplaceAllString(read(t, page), ""), -1) {
			target := match[1]
			if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
				continue
			}
			file, anchor, _ := strings.Cut(target, "#")
			resolved := page
			if file != "" {
				resolved = filepath.ToSlash(filepath.Join(filepath.Dir(page), file))
			}
			checked++
			if _, err := os.Stat(filepath.Join(root, resolved)); err != nil {
				t.Errorf("%s links to %s, which is not there", page, target)
				continue
			}
			if anchor != "" && strings.HasSuffix(resolved, ".md") && !anchors(read(t, resolved))[anchor] {
				t.Errorf("%s links to %s, which has no such heading", page, target)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no relative link was found: the scan is broken")
	}
}

var cliFlag = regexp.MustCompile(`flags\.(?:String|Bool|Int|Duration)Var\(&\w+, "([a-z-]+)"`)

// cli.md describes the flags the CLI parses, and no others.
func TestCLIPageDescribesTheRealFlags(t *testing.T) {
	real := map[string]bool{}
	for _, source := range goSources(t, "cli") {
		for _, match := range cliFlag.FindAllStringSubmatch(source, -1) {
			real[match[1]] = true
		}
	}
	if len(real) < 4 {
		t.Fatalf("only %d flags were found: the scan is broken", len(real))
	}
	page := read(t, "docs/cli.md")
	for name := range real {
		if !strings.Contains(page, "--"+name) {
			t.Errorf("cli.md does not describe --%s", name)
		}
	}
	// The options before a command, and create's title, are parsed by hand.
	global := map[string]bool{"server": true, "output": true, "config": true, "help": true, "version": true, "title": true}
	for _, match := range regexp.MustCompile(`(?:^|[\s\x60\[])--([a-z][a-z-]+)`).FindAllStringSubmatch(page, -1) {
		if !real[match[1]] && !global[match[1]] {
			t.Errorf("cli.md describes --%s, which the CLI does not have", match[1])
		}
	}
}

// The tutorial page shows each of its finished files as it is.
func TestTheTutorialShowsItsFiles(t *testing.T) {
	page := read(t, "docs/first-suite.md")
	checked := 0
	err := filepath.WalkDir(filepath.Join(root, "docs", "tutorial", "hello-api"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		checked++
		if content := strings.TrimRight(read(t, rel), "\n"); !strings.Contains(page, content) {
			t.Errorf("first-suite.md does not show %s as it is", filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("no tutorial file was found")
	}
}

// The demo's setup commands are written on four pages. They had drifted: one ran
// `docker compose` before creating the .env it reads, and two never installed the
// PyYAML the bootstrap needs. Each page's setup block must run the same four steps,
// in this order.
func TestEverySetupBlockRunsTheSameStepsInOrder(t *testing.T) {
	steps := []string{"cp .env.example .env", "docker compose", "pip install pyyaml", "bootstrap.py"}
	fence := regexp.MustCompile("(?s)```bash\n(.*?)```")
	for _, page := range []string{"README.md", "docs/getting-started.md", "docs/demo.md", "demo/README.md"} {
		var block string
		for _, match := range fence.FindAllStringSubmatch(read(t, page), -1) {
			if strings.Contains(match[1], "bootstrap.py") && strings.Contains(match[1], "docker compose") {
				block = match[1]
				break
			}
		}
		if block == "" {
			t.Errorf("%s has no setup block that runs the bootstrap", page)
			continue
		}
		at := 0
		for _, step := range steps {
			found := strings.Index(block[at:], step)
			if found < 0 {
				t.Errorf("%s: the setup block lacks `%s`, or has it before an earlier step:\n%s", page, step, block)
				break
			}
			at += found + len(step)
		}
	}
}
