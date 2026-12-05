package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/babelsuite/babelsuite/internal/suites"
)

// The suite page lists what a mock answers: a suite read from a registry has its
// operations from the metadata files, and their examples have to be added.
func TestTheSuitePageGetsAMocksExamples(t *testing.T) {
	root := "../../../e2e/suites/ui-mock"
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		files[filepath.ToSlash(rel)] = strings.ReplaceAll(string(data), "\r\n", "\n")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	surfaces, err := suites.SurfacesFromFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	definition := &suites.Definition{ID: "ui-mock", APISurfaces: surfaces, SourceFiles: suites.SourceFilesFromMap(files)}

	operations := 0
	for _, surface := range withExchangePreviews(definition).APISurfaces {
		for _, operation := range surface.Operations {
			operations++
			if len(operation.Exchanges) == 0 {
				t.Errorf("%s %s has no example to show", operation.Method, operation.Name)
			}
		}
	}
	if operations != 1 {
		t.Fatalf("operations = %d", operations)
	}
}
