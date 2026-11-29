package createcmd

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/babelsuite/babelsuite/cli/ctl/internal/support"
	"github.com/babelsuite/babelsuite/pkg/apiclient"
	"gopkg.in/yaml.v3"
)

func Run(_ context.Context, rt *support.Runtime, opts support.GlobalOptions, args []string) int {
	request, showHelp, err := parseCreateRequest(args)
	if err != nil {
		rt.Fail(err)
		printHelp(rt)
		return 1
	}
	if showHelp {
		printHelp(rt)
		return 0
	}

	files, err := templateFiles(request.name, request.title)
	if err != nil {
		rt.Fail(err)
		return 1
	}
	written, err := support.WriteSuiteFiles(request.destination, files, request.force)
	if err != nil {
		rt.Fail(err)
		return 1
	}

	if opts.Output == "json" {
		_ = support.PrintJSON(rt.Stdout, map[string]any{
			"name":        request.name,
			"title":       request.title,
			"destination": request.destination,
			"files":       written,
		})
		return 0
	}

	support.PrintKeyValues(rt.Stdout, [][2]string{
		{"Created template", request.title},
		{"Suite name", request.name},
		{"Destination", request.destination},
		{"Files written", fmt.Sprintf("%d", written)},
	})
	return 0
}

type createRequest struct {
	name        string
	title       string
	destination string
	force       bool
}

func parseCreateRequest(args []string) (createRequest, bool, error) {
	request := createRequest{}
	if len(args) == 0 {
		return request, true, nil
	}

	if args[0] == "template" || args[0] == "suite" {
		args = args[1:]
	}
	if len(args) == 0 {
		return request, true, nil
	}

	positionals := make([]string, 0, 2)
	for index := 0; index < len(args); index++ {
		switch args[index] {
		case "-h", "--help", "help":
			return request, true, nil
		case "--force":
			request.force = true
		case "--title":
			index++
			if index >= len(args) {
				return request, false, errors.New("--title requires a value")
			}
			request.title = strings.TrimSpace(args[index])
		default:
			if strings.HasPrefix(args[index], "-") {
				return request, false, fmt.Errorf("unknown create option %q", args[index])
			}
			positionals = append(positionals, args[index])
		}
	}

	if len(positionals) == 0 {
		return request, false, errors.New("create requires a template name")
	}
	if len(positionals) > 2 {
		return request, false, errors.New("create accepts at most a template name and destination")
	}

	request.name = normalizeTemplateName(positionals[0])
	if request.name == "" {
		return request, false, errors.New("template name must contain letters or numbers")
	}
	if request.title == "" {
		request.title = titleizeTemplateName(request.name)
	}
	if len(positionals) == 1 {
		request.destination = request.name
	} else {
		request.destination = positionals[1]
	}
	return request, false, nil
}

// template is the suite of the first-suite tutorial (docs/tutorial/hello-api):
// a service, the mock it calls and a test, which runs as generated. A test
// keeps the two the same.
//
//go:embed template
var template embed.FS

// templateFiles is that suite under the given name and title.
func templateFiles(name string, title string) ([]apiclient.SuiteSourceFile, error) {
	// A title may need quoting to stay one YAML string.
	quoted, err := yaml.Marshal(strings.Join(strings.Fields(title), " "))
	if err != nil {
		return nil, err
	}
	// One pass, so a name holding a placeholder is not replaced again.
	rename := strings.NewReplacer(
		"tutorial/hello-api", "local/"+name,
		"hello-api", name,
		"Hello API", strings.TrimSpace(string(quoted)),
	)
	var files []apiclient.SuiteSourceFile
	err = fs.WalkDir(template, "template", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := template.ReadFile(path)
		if err != nil {
			return err
		}
		files = append(files, apiclient.SuiteSourceFile{
			Path:    strings.TrimPrefix(path, "template/"),
			Content: rename.Replace(strings.ReplaceAll(string(content), "\r\n", "\n")),
		})
		return nil
	})
	return files, err
}

func normalizeTemplateName(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var builder strings.Builder
	lastDash := false

	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			builder.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == ' ' || r == '/':
			if builder.Len() > 0 && !lastDash {
				builder.WriteByte('-')
				lastDash = true
			}
		}
	}

	result := strings.Trim(builder.String(), "-")
	return result
}

func titleizeTemplateName(value string) string {
	value = strings.ReplaceAll(value, "-", " ")
	value = strings.ReplaceAll(value, "_", " ")
	parts := strings.Fields(value)
	for i, part := range parts {
		if part == "" {
			continue
		}
		parts[i] = strings.ToUpper(part[:1]) + strings.ToLower(part[1:])
	}
	if len(parts) == 0 {
		return "Starter Suite"
	}
	return strings.Join(parts, " ")
}

func printHelp(rt *support.Runtime) {
	_, _ = fmt.Fprintln(rt.Stdout, `Usage:
  babelctl create <name> [destination] [--force] [--title <title>]
  babelctl create template <name> [destination] [--force] [--title <title>]

Create a suite on disk to start from: a small service, the mock it calls and a
test. It runs as generated, once published to a registry.`)
}
