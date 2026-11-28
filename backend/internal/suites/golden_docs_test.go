package suites

import (
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/babelsuite/babelsuite/internal/suites/plan"
)

// The golden files of the docs: what every whole suite.star in the docs builds,
// and the plan every plan block declares. A block is named by a hash of its text,
// so adding a block to a page does not rename the files of the ones after it.

func TestDocsStepGraphGolden(t *testing.T) {
	// Every whole suite.star in the docs.
	var files []string
	for _, pattern := range []string{"../../../docs/*.md", "../../../examples/oci-modules/*/README.md"} {
		matches, _ := filepath.Glob(pattern)
		files = append(files, matches...)
	}
	sort.Strings(files)
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		for _, match := range pythonFence.FindAllStringSubmatch(text, -1) {
			block := strings.TrimSpace(match[1])
			if !strings.HasPrefix(block, "load(") || strings.Contains(strings.SplitN(block, "\n", 2)[0], `.star"`) || strings.Contains(block, "traffic.plan(") {
				continue
			}
			name := "docs/" + docBlockName(file, block)
			suite := Definition{ID: "doc", SuiteStar: block}
			resolved, err := ResolveRuntimeWithEnv(suite, nil, docsModuleResolver, nil)
			graph := goldenGraph{Topology: resolved.Nodes}
			if err != nil {
				graph.Error = err.Error()
			}
			checkGolden(t, "graph/"+name, graph)
		}
	}
}

var planFence = regexp.MustCompile("(?s)```python\n(.*?)```")

func TestDocsPlanGolden(t *testing.T) {
	// Every plan block in the docs (a python fence that calls traffic.plan).
	files, _ := filepath.Glob("../../../docs/*.md")
	sort.Strings(files)
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		for _, match := range planFence.FindAllStringSubmatch(text, -1) {
			block := strings.TrimSpace(match[1])
			if !strings.Contains(block, "traffic.plan(") {
				continue
			}
			spec, err := plan.Parse(&LoadSpec{Variant: "traffic.baseline", Target: "http://target"}, block, nil)
			out := goldenPlan{Spec: spec}
			if err != nil {
				out.Error = err.Error()
			}
			checkGolden(t, "plan/docs-"+docBlockName(file, block), out)
		}
	}
}

// docBlockName names a docs block by its file and a hash of its text, so adding a
// block to a page does not rename the golden files of the ones after it.
func docBlockName(file, block string) string {
	sum := sha1.Sum([]byte(block))
	base := strings.TrimSuffix(filepath.Base(file), ".md")
	if dir := filepath.Base(filepath.Dir(file)); dir != "docs" {
		base = dir
	}
	return base + "-" + hex.EncodeToString(sum[:4])
}
