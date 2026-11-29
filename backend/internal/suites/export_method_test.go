package suites

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func resolveSuiteStar(t *testing.T, body string) ([]TopologyNode, error) {
	t.Helper()
	suite := Definition{
		ID:        "export-suite",
		Title:     "Export Suite",
		SuiteStar: "load(\"@babelsuite/runtime\", \"log\", \"mock\", \"service\", \"task\", \"test\")\n" + body,
	}
	return ResolveTopology(suite, []Definition{suite})
}

func nodeNamed(t *testing.T, nodes []TopologyNode, name string) TopologyNode {
	t.Helper()
	for _, node := range nodes {
		if node.Name == name {
			return node
		}
	}
	t.Fatalf("no step named %q in %+v", name, nodes)
	return TopologyNode{}
}

func TestExportCallsChainAndKeepTheirOrder(t *testing.T) {
	t.Parallel()
	body := `smoke = test.run(name="smoke", image="busybox", commands=["true"]) \
  .export("reports/junit.xml", name="smoke-tests", format="junit", on="always") \
  .export(path="coverage.xml", format="cobertura") \
  .export("logs/crash.dump", "crash-debug", "failure")
after = task.run(name="after", image="busybox", commands=["true"], after=[smoke])
`
	want := []ArtifactExport{
		{Path: "reports/junit.xml", Name: "smoke-tests", Format: "junit", On: "always"},
		{Path: "coverage.xml", Format: "cobertura", On: "success"},
		{Path: "logs/crash.dump", Name: "crash-debug", On: "failure"},
	}
	// Suite files are checked out with either line ending, and a backslash has to
	// continue the line with both.
	for ending, text := range map[string]string{"LF": body, "CRLF": strings.ReplaceAll(body, "\n", "\r\n")} {
		t.Run(ending, func(t *testing.T) {
			nodes, err := resolveSuiteStar(t, text)
			if err != nil {
				t.Fatal(err)
			}
			if got := nodeNamed(t, nodes, "smoke").ArtifactExports; !reflect.DeepEqual(got, want) {
				t.Fatalf("exports = %+v, want %+v", got, want)
			}
			if deps := nodeNamed(t, nodes, "after").DependsOn; len(deps) != 1 {
				t.Fatalf("after=[smoke] must still name the step, got %v", deps)
			}
		})
	}
}

func TestExportWorksOnAStepHeldInALoop(t *testing.T) {
	t.Parallel()
	nodes, err := resolveSuiteStar(t, `steps = [test.run(name="t-" + n, image="busybox", commands=["true"]) for n in ["a", "b"]]
for s in steps:
    s.export("reports/" + s.name + ".xml", format="junit", enforce=False)
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"t-a", "t-b"} {
		got := nodeNamed(t, nodes, name).ArtifactExports
		if len(got) != 1 || got[0].Path != "reports/"+name+".xml" || !got[0].NotEnforced {
			t.Fatalf("%s: exports = %+v", name, got)
		}
	}
}

func TestExportAcceptsTheSupportedFormats(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"junit", "ctrf", "cobertura", ""} {
		if _, err := resolveSuiteStar(t, `test.run(name="s", image="busybox", commands=["true"]).export("r.xml", format="`+format+`")`+"\n"); err != nil {
			t.Fatalf("format %q must be accepted: %v", format, err)
		}
	}
}

func TestExportEnforceFalseMarksTheExportNotEnforced(t *testing.T) {
	t.Parallel()
	nodes, err := resolveSuiteStar(t, `test.run(name="s", image="busybox", commands=["true"]).export("a.xml", format="junit", enforce=False).export("b.json", format="ctrf", enforce=True).export("c.xml", format="junit")
`)
	if err != nil {
		t.Fatal(err)
	}
	exports := nodeNamed(t, nodes, "s").ArtifactExports
	if !exports[0].NotEnforced || exports[1].NotEnforced || exports[2].NotEnforced {
		t.Fatalf("only enforce=False must mark an export not enforced: %+v", exports)
	}
}

func TestExportRejectsWhatItCannotDeclare(t *testing.T) {
	t.Parallel()
	const step = `s = test.run(name="smoke", image="busybox", commands=["true"])` + "\n"
	cases := map[string]struct{ body, want string }{
		"no path":             {step + `s.export()`, "missing argument for path"},
		"blank path":          {step + `s.export("  ")`, "test.run(smoke).export: a path is required"},
		"unknown format":      {step + `s.export("r.xml", format="xunit")`, `test.run(smoke).export: format "xunit" is not supported; use junit, ctrf or cobertura`},
		"unknown trigger":     {step + `s.export("r.xml", on="sometimes")`, `unsupported trigger "sometimes"`},
		"unknown argument":    {step + `s.export("r.xml", fromat="junit")`, `unexpected keyword argument "fromat"`},
		"enforce not a bool":  {step + `s.export("r.xml", format="junit", enforce="no")`, "enforce must be True or False"},
		"enforce on coverage": {step + `s.export("r.xml", format="cobertura", enforce=False)`, "applies only to a junit or ctrf export"},
		"a log step":          {`log.info("hi").export("r.xml")`, "log.info: has no .export()"},
		"a mock":              {`mock.api(name="m").export("r.xml")`, "mock.api: has no .export()"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := resolveSuiteStar(t, tc.body+"\n")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to say %q", err, tc.want)
			}
		})
	}
}

// A step a module creates as it loads is the module's own, while a step its
// function creates for the suite is the suite's to add reports to.
func TestExportOnModuleSteps(t *testing.T) {
	t.Parallel()
	resolve := func(string) (map[string]string, error) {
		return map[string]string{"helpers.star": `load("@babelsuite/runtime", "task")
ready = task.run(name="module-step", image="busybox", commands=["true"])
def make(name):
    return task.run(name=name, image="busybox", commands=["true"])
`}, nil
	}
	nodes, err := evalStarlarkTopology(`load("@babelsuite/helpers", "make")
make("mine").export("out.txt")
`, resolve)
	if err != nil {
		t.Fatalf("a step made by a module function must take an export: %v", err)
	}
	if len(nodes) != 2 {
		t.Fatalf("nodes = %d, want 2", len(nodes))
	}

	_, err = evalStarlarkTopology(`load("@babelsuite/helpers", "ready")
ready.export("out.txt")
`, resolve)
	if err == nil || !strings.Contains(err.Error(), "created while a module loaded") {
		t.Fatalf("a step made as the module loaded must be refused, got %v", err)
	}
}

func TestPlaywrightHelpersDeclareTheirReports(t *testing.T) {
	t.Parallel()
	nodes, err := evalStarlarkTopology(`load("@babelsuite/playwright", "a11y_audit", "browser_test", "visual_diff")
browser_test(spec="shop.spec.ts", base_url="http://shop", collect_video=True)
a11y_audit(url="http://shop")
visual_diff(spec="look.spec.ts", base_url="http://shop")
`, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, node := range nodes {
		for _, export := range node.Exports {
			got = append(got, strings.TrimSpace(export.Path+" "+export.On+" "+export.Format))
		}
	}
	want := []string{
		"reports/shop-spec-ts-chromium-desktop-junit.xml always junit",
		"traces/shop-spec-ts-chromium-desktop.zip failure",
		"screenshots/shop-spec-ts-chromium-desktop failure",
		"videos/shop-spec-ts-chromium-desktop failure",
		"reports/a11y-audit-http-shop.xml always junit",
		"reports/a11y-audit-http-shop.json always",
		"snapshots/look-spec-ts-visual-chromium always",
		"diffs/look-spec-ts-visual-chromium failure",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reports = %q, want %q", got, want)
	}
}

func TestTheExportsKeywordIsGone(t *testing.T) {
	t.Parallel()
	_, err := resolveSuiteStar(t, `test.run(name="s", image="busybox", commands=["true"], exports=[{"path": "r.xml"}])`)
	if err == nil || !strings.Contains(err.Error(), `unknown argument "exports"; write .export(path, ...) after the call`) {
		t.Fatalf("exports= must be refused with where to go instead, got %v", err)
	}
}

// exports=[...] was removed; nothing shipped or documented may still write it.
func TestNothingWritesTheOldExportList(t *testing.T) {
	t.Parallel()
	oldList := regexp.MustCompile(`\bexports\s*=\s*\[`)
	for _, dir := range []string{"../../../README.md", "../../../demo", "../../../examples", "../../../e2e/suites", "../../../docs", "../stdlib/modules"} {
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			if ext := filepath.Ext(path); ext != ".star" && ext != ".md" {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if oldList.Match(data) {
				t.Errorf("%s still writes exports=[...]; use .export()", path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
