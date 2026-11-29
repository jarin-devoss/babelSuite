package envloader

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeEnvFile(t *testing.T, content string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(f, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestLoadSetsVariables(t *testing.T) {
	t.Setenv("ENVLOADER_TEST_A", "")
	os.Unsetenv("ENVLOADER_TEST_A")
	f := writeEnvFile(t, "ENVLOADER_TEST_A=hello\n")
	Load(f)
	if got := os.Getenv("ENVLOADER_TEST_A"); got != "hello" {
		t.Fatalf("expected hello, got %q", got)
	}
}

func TestLoadStripsQuotes(t *testing.T) {
	os.Unsetenv("ENVLOADER_TEST_QUOTED")
	f := writeEnvFile(t, `ENVLOADER_TEST_QUOTED="quoted value"`)
	Load(f)
	if got := os.Getenv("ENVLOADER_TEST_QUOTED"); got != "quoted value" {
		t.Fatalf("expected quoted value, got %q", got)
	}
}

func TestLoadSkipsComments(t *testing.T) {
	os.Unsetenv("ENVLOADER_TEST_COMMENT")
	f := writeEnvFile(t, "# ENVLOADER_TEST_COMMENT=should-not-set\n")
	Load(f)
	if got := os.Getenv("ENVLOADER_TEST_COMMENT"); got != "" {
		t.Fatalf("comment line must not set variable, got %q", got)
	}
}

func TestLoadDoesNotOverrideExisting(t *testing.T) {
	t.Setenv("ENVLOADER_TEST_EXISTING", "original")
	f := writeEnvFile(t, "ENVLOADER_TEST_EXISTING=overwrite\n")
	Load(f)
	if got := os.Getenv("ENVLOADER_TEST_EXISTING"); got != "original" {
		t.Fatalf("existing value must not be overridden, got %q", got)
	}
}

func TestLoadMissingFileIsNoop(t *testing.T) {
	Load("/nonexistent/path/.env")
}

func TestLoadDefaultPathWhenNoneGiven(t *testing.T) {
	Load()
}

func TestLoadSkipsBlankLines(t *testing.T) {
	os.Unsetenv("ENVLOADER_TEST_BLANK")
	f := writeEnvFile(t, "\n\n\nENVLOADER_TEST_BLANK=set\n\n")
	Load(f)
	if got := os.Getenv("ENVLOADER_TEST_BLANK"); got != "set" {
		t.Fatalf("expected set, got %q", got)
	}
}

func TestLoadSkipsLinesWithoutEquals(t *testing.T) {
	os.Unsetenv("ENVLOADER_TEST_NOEQ")
	f := writeEnvFile(t, "ENVLOADER_TEST_NOEQ\n")
	Load(f)
	if got := os.Getenv("ENVLOADER_TEST_NOEQ"); got != "" {
		t.Fatalf("line without = must not set variable, got %q", got)
	}
}

func TestLoadSingleQuotedValue(t *testing.T) {
	os.Unsetenv("ENVLOADER_TEST_SINGLE")
	f := writeEnvFile(t, "ENVLOADER_TEST_SINGLE='single quoted'\n")
	Load(f)
	if got := os.Getenv("ENVLOADER_TEST_SINGLE"); got != "single quoted" {
		t.Fatalf("expected single quoted, got %q", got)
	}
}

// A comment after a value is not part of it. It once was, and the example file's
// "JWT_SECRET=   # openssl rand ..." gave every copy the same, public secret.
func TestLoadDropsInlineComments(t *testing.T) {
	for line, want := range map[string]string{
		`V=                         # openssl rand -hex 32; rejected if "change-me"`: "",
		`V=  # only a comment`:                        "",
		`V=#fff`:                                      "#fff",
		`V=http://localhost:5173          # the origin`: "http://localhost:5173",
		"V=value\t# after a tab":                       "value",
		`V=pa#ss#word`:                                 "pa#ss#word",
		`V="quoted # not a comment"   # but this is`:   "quoted # not a comment",
		`V='a # b'`:                                    "a # b",
		`V="unterminated`:                              "unterminated",
		`V=two words`:                                  "two words",
	} {
		t.Setenv("V", "")
		Load(writeEnvFile(t, line+"\n"))
		if got := os.Getenv("V"); got != want {
			t.Errorf("%s: V = %q, want %q", line, got, want)
		}
	}
}

// What a fresh install copies must give no secret and no stray text.
func TestTheExampleFileIsReadAsWritten(t *testing.T) {
	data, err := os.ReadFile("../../../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.HasPrefix(key, "#") {
			continue
		}
		// Compose and the UI's tooling read this file too, so comments go on
		// lines of their own.
		if strings.Contains(value, "#") {
			t.Errorf("%s has a comment after its value", key)
		}
		keys = append(keys, key)
	}
	for _, key := range keys {
		t.Setenv(key, "")
	}
	Load("../../../.env.example")
	if got := os.Getenv("JWT_SECRET"); got != "" {
		t.Errorf("JWT_SECRET = %q: the server must refuse a copy until one is set", got)
	}
	if got := os.Getenv("FRONTEND_URL"); got != "http://localhost:5173" {
		t.Errorf("FRONTEND_URL = %q", got)
	}
}
