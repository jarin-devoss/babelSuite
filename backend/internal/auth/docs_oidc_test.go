package auth

import (
	"os"
	"regexp"
	"slices"
	"testing"
)

// The scopes example in auth.md, read the way the server reads the variable.
func TestTheDocumentedScopesAreReadAsSeveral(t *testing.T) {
	data, err := os.ReadFile("../../../docs/auth.md")
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`(?m)^OIDC_SCOPES=(.+?)\r?$`).FindStringSubmatch(string(data))
	if match == nil {
		t.Fatal("auth.md has no OIDC_SCOPES example")
	}
	got := splitList(match[1])
	for _, want := range []string{"openid", "email"} {
		if !slices.Contains(got, want) {
			t.Fatalf("the example is read as %q, which lacks %s", got, want)
		}
	}
}
