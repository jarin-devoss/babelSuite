package execution

import (
	"context"
	"testing"

	"github.com/babelsuite/babelsuite/internal/platform"
)

// Any signed-in user can edit a profile, so a local secretRef resolves only to
// the operator's own BABELSUITE_SECRET_ variables, never to the server's.
func TestALocalSecretRefCannotReadTheServersOwnVariables(t *testing.T) {
	t.Setenv("JWT_SECRET", "signs-admin-sessions")
	t.Setenv("MONGO_URI", "mongodb://user:pw@db")
	t.Setenv("BABELSUITE_SECRET_DB_PASSWORD", "from-the-operator")
	profileService, _ := servicesSuite(t, `tests = test.run(name="tests", image="busybox")
`, `secretRefs:
  - {key: JWT_SECRET, provider: Local, ref: jwt/secret}
  - {key: STOLEN, provider: Local, ref: mongo/uri}
  - {key: DB_PASSWORD, provider: Local, ref: db/password}
services:
  tests:
    secretRefs:
      - {key: MONGO_URI, provider: Local, ref: x}
`)
	service := NewServiceWithPlatform(profileService, stubPlatformSource{settings: &platform.PlatformSettings{}})
	defer service.Close()

	overlay, err := service.resolveExecutionRuntimeOverlay(context.Background(), "services-suite", "typo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, env := range []map[string]string{overlay.SecretEnv, overlay.Services["tests"].SecretEnv} {
		for key, value := range env {
			if value == "signs-admin-sessions" || value == "mongodb://user:pw@db" {
				t.Errorf("%s was given the server's own variable", key)
			}
		}
	}
	if got := overlay.SecretEnv["DB_PASSWORD"]; got != "from-the-operator" {
		t.Errorf("DB_PASSWORD = %q, want the operator's", got)
	}
}
