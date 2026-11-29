package envloader

import (
	"os"
	"strings"
)

func Load(paths ...string) {
	if len(paths) == 0 {
		paths = []string{".env"}
	}

	for _, path := range paths {
		loadFile(path)
	}
}

// parseValue reads what follows "=", as the other readers of the same file do: a
// quoted value is what its quotes hold, and an unquoted one ends at a "#" that
// follows a space or tab. "KEY=#fff" is therefore the value "#fff", and
// "KEY=  # note" is empty.
func parseValue(raw string) string {
	value := strings.TrimSpace(raw)
	if value != "" && (value[0] == '"' || value[0] == '\'') {
		if end := strings.IndexByte(value[1:], value[0]); end >= 0 {
			return value[1 : 1+end]
		}
	}
	// Looked for in the untrimmed text, where the space before a leading "#" is.
	for i := 1; i < len(raw); i++ {
		if raw[i] == '#' && (raw[i-1] == ' ' || raw[i-1] == '\t') {
			raw = raw[:i]
			break
		}
	}
	return strings.Trim(strings.TrimSpace(raw), `"'`)
}

func loadFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}

	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}

		key = strings.TrimSpace(key)
		value = parseValue(value)

		if key != "" && os.Getenv(key) == "" {
			_ = os.Setenv(key, value)
		}
	}
}

