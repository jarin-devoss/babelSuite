package suites

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

// The first line of a suite's metadata.yaml and of a module's module.yaml. It is
// what tells one from the other, and what a reader refuses a file without.
const (
	SuiteFileVersion  = "suite/v1"
	ModuleFileVersion = "module/v1"
)

// SuiteFile is a suite's metadata.yaml: who it is and where it is published.
//
//	babelsuite: suite/v1
//	id: plugin-span-demo
//	title: Plugin Span Demo
//	repository: localhost:5000/qa/plugin-span-demo
//	owner: Platform Engineering
//	version: v1.0.0
//	tags: [v1.0.0, latest]
//	description: ...
type SuiteFile struct {
	Babelsuite  string            `yaml:"babelsuite"`
	ID          string            `yaml:"id"`
	Title       string            `yaml:"title"`
	Repository  string            `yaml:"repository"`
	Owner       string            `yaml:"owner"`
	Version     string            `yaml:"version"`
	Tags        []string          `yaml:"tags"`
	Description string            `yaml:"description"`
	Labels      map[string]string `yaml:"labels"`
}

// ModuleFile is a module's module.yaml.
type ModuleFile struct {
	Babelsuite  string   `yaml:"babelsuite"`
	ID          string   `yaml:"id"`
	Title       string   `yaml:"title"`
	Repository  string   `yaml:"repository"`
	Provider    string   `yaml:"provider"`
	Version     string   `yaml:"version"`
	Entrypoint  string   `yaml:"entrypoint"`
	Tags        []string `yaml:"tags"`
	Description string   `yaml:"description"`
	PullCommand string   `yaml:"pullCommand"`
	ForkCommand string   `yaml:"forkCommand"`
}

// ParseSuiteFile reads a suite's metadata.yaml. A file that is not
// `babelsuite: suite/v1`, misses id, repository or tags, or carries a key this
// version does not know is an error naming the file, not a suite that quietly
// loses its title.
func ParseSuiteFile(filePath, content string) (SuiteFile, error) {
	var file SuiteFile
	if err := decodePackageFile(filePath, content, SuiteFileVersion, &file); err != nil {
		return SuiteFile{}, err
	}
	file.ID = strings.TrimSpace(file.ID)
	file.Title = strings.TrimSpace(file.Title)
	file.Repository = strings.TrimSpace(file.Repository)
	file.Owner = strings.TrimSpace(file.Owner)
	file.Version = strings.TrimSpace(file.Version)
	file.Description = strings.TrimSpace(file.Description)
	file.Tags = cleanTags(file.Tags)
	if err := requirePackageFields(filePath, file.ID, file.Repository, file.Tags); err != nil {
		return SuiteFile{}, err
	}
	return file, nil
}

// ParseModuleFile reads a module's module.yaml, as ParseSuiteFile reads a suite's.
func ParseModuleFile(filePath, content string) (ModuleFile, error) {
	var file ModuleFile
	if err := decodePackageFile(filePath, content, ModuleFileVersion, &file); err != nil {
		return ModuleFile{}, err
	}
	file.ID = strings.TrimSpace(file.ID)
	file.Title = strings.TrimSpace(file.Title)
	file.Repository = strings.TrimSpace(file.Repository)
	file.Tags = cleanTags(file.Tags)
	if err := requirePackageFields(filePath, file.ID, file.Repository, file.Tags); err != nil {
		return ModuleFile{}, err
	}
	return file, nil
}

// decodePackageFile reads the version line first and on its own, so a file in
// another shape is told what its first line must be, not given a list of keys it
// should not have; then it reads the whole file, refusing keys it does not know.
func decodePackageFile(filePath, content, version string, into any) error {
	var header struct {
		Babelsuite string `yaml:"babelsuite"`
	}
	if err := yaml.Unmarshal([]byte(content), &header); err != nil {
		return fmt.Errorf("%s: %w", filePath, err)
	}
	if strings.TrimSpace(header.Babelsuite) != version {
		return fmt.Errorf("%s: the first line must be `babelsuite: %s` (found %q)", filePath, version, strings.TrimSpace(header.Babelsuite))
	}
	decoder := yaml.NewDecoder(bytes.NewReader([]byte(content)))
	decoder.KnownFields(true)
	if err := decoder.Decode(into); err != nil {
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%s: the file is empty; its first line must be `babelsuite: %s`", filePath, version)
		}
		return fmt.Errorf("%s: %w", filePath, err)
	}
	return nil
}

func requirePackageFields(filePath, id, repository string, tags []string) error {
	switch {
	case id == "":
		return fmt.Errorf("%s: `id` is missing", filePath)
	case repository == "":
		return fmt.Errorf("%s: `repository` is missing: name where this package is published, such as localhost:5000/team/name", filePath)
	case len(tags) == 0:
		return fmt.Errorf("%s: `tags` is missing: name at least one tag to publish under", filePath)
	}
	return nil
}

func cleanTags(tags []string) []string {
	var cleaned []string
	for _, tag := range tags {
		if trimmed := strings.TrimSpace(tag); trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	return cleaned
}
