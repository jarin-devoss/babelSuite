package createcmd

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/babelsuite/babelsuite/cli/ctl/internal/support"
	"gopkg.in/yaml.v3"
)

func TestRunCreatesStarterSuiteTemplate(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	destination := filepath.Join(root, "starter-suite")
	rt := &support.Runtime{
		Stdout: &bytes.Buffer{},
		Stderr: &bytes.Buffer{},
	}

	status := Run(context.Background(), rt, support.GlobalOptions{}, []string{"template", "starter-suite", destination})
	if status != 0 {
		t.Fatalf("expected exit 0, got %d", status)
	}

	metadata, err := os.ReadFile(filepath.Join(destination, "metadata.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []string{"id: starter-suite", "title: Starter Suite", "localhost:5000/local/starter-suite"} {
		if !strings.Contains(string(metadata), wanted) {
			t.Errorf("metadata.yaml lacks %q:\n%s", wanted, metadata)
		}
	}
}

// The created suite is the tutorial's, which is run in CI, so it stays one that
// works.
func TestTheTemplateIsTheTutorialSuite(t *testing.T) {
	t.Parallel()
	read := func(path string) string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	tutorial := filepath.FromSlash("../../../../docs/tutorial/hello-api")
	generated := map[string]string{}
	files, err := templateFiles("hello-api", "Hello API")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		generated[file.Path] = file.Content
	}

	count := 0
	err = filepath.WalkDir(tutorial, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(tutorial, path)
		if err != nil {
			return err
		}
		count++
		// A created suite is published under local/, not tutorial/.
		want := strings.ReplaceAll(read(path), "tutorial/hello-api", "local/hello-api")
		if got := generated[filepath.ToSlash(relative)]; got != want {
			t.Errorf("%s differs from the tutorial's; copy docs/tutorial/hello-api into createcmd/template", relative)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count == 0 || count != len(generated) {
		t.Errorf("the tutorial has %d files, the template %d", count, len(generated))
	}
}

// A title that is not a plain YAML string is quoted.
func TestATitleStaysOneString(t *testing.T) {
	t.Parallel()
	files, err := templateFiles("x", "Orders: the # one")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.Path != "metadata.yaml" {
			continue
		}
		var parsed struct {
			Metadata struct{ Title string }
		}
		if err := yaml.Unmarshal([]byte(file.Content), &parsed); err != nil || parsed.Metadata.Title != "Orders: the # one" {
			t.Fatalf("title %q, %v:\n%s", parsed.Metadata.Title, err, file.Content)
		}
		return
	}
	t.Fatal("no metadata.yaml")
}

func TestRunRejectsUnsafeOrEmptyTemplateName(t *testing.T) {
	t.Parallel()

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	rt := &support.Runtime{
		Stdout: &stdout,
		Stderr: &stderr,
	}

	status := Run(context.Background(), rt, support.GlobalOptions{}, []string{"template", "!!!"})
	if status == 0 {
		t.Fatal("expected non-zero status for invalid template name")
	}
	if !strings.Contains(stderr.String(), "template name") {
		t.Fatalf("expected template name error, got %q", stderr.String())
	}
}
