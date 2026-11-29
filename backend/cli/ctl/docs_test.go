package babelctl

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// cli.md lists every command with its usage, from the command table.
// UPDATE_DOCS=1 rewrites the list.
func TestCLIPageListsEveryCommand(t *testing.T) {
	var table strings.Builder
	table.WriteString("\n| Command | What it does |\n|---------|--------------|\n")
	for _, group := range (&Runner{}).commandGroups() {
		for _, command := range group.commands {
			usage := strings.ReplaceAll(command.usage, "|", "\\|")
			fmt.Fprintf(&table, "| `babelctl %s` | %s |\n", usage, command.description)
		}
	}
	table.WriteString("\n")

	const page = "../../../docs/cli.md"
	const start, end = "<!-- generated:commands -->\n", "<!-- /generated:commands -->"
	data, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	from, to := strings.Index(text, start), strings.Index(text, end)
	if from < 0 || to < from {
		t.Fatalf("%s has no commands block", page)
	}
	from += len(start)
	if text[from:to] == table.String() {
		return
	}
	if os.Getenv("UPDATE_DOCS") == "" {
		t.Fatalf("the command table in %s is out of date; run with UPDATE_DOCS=1", page)
	}
	updated := text[:from] + table.String() + text[to:]
	if strings.Contains(string(data), "\r\n") {
		updated = strings.ReplaceAll(updated, "\n", "\r\n")
	}
	if err := os.WriteFile(page, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
}
