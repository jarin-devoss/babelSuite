package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An admin of the app is not the operator of the host: a reference must not let
// them read the server's own variables or files, which a registry or mail server
// they choose would then receive.
func TestAReferenceCannotReadTheServersOwnSecrets(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(outside, []byte("host-private"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BABELSUITE_SECRET_DIR", dir)
	t.Setenv("JWT_SECRET", "signs-admin-sessions")
	t.Setenv("BABELSUITE_SECRET_REGISTRY", "allowed")
	if err := os.WriteFile(filepath.Join(dir, "smtp"), []byte("allowed-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	slash := filepath.ToSlash

	for _, reference := range []string{
		"${env:JWT_SECRET}",
		"${env:PATH}",
		"${file:" + slash(outside) + "}",
		"${file:" + slash(dir) + "/../" + filepath.Base(filepath.Dir(outside)) + "/private}",
		"${file:/proc/self/environ}",
	} {
		secret, ok, err := readSecretReference(reference)
		if !ok || err == nil || secret != "" {
			t.Errorf("%s was read: %q, %v", reference, secret, err)
		}
		if err != nil && strings.Contains(err.Error(), "host-private") {
			t.Errorf("%s: the error shows the content", reference)
		}
		if got := ResolveSecret(reference); got != "" {
			t.Errorf("ResolveSecret(%s) = %q", reference, got)
		}
	}
	for reference, want := range map[string]string{
		"${env:BABELSUITE_SECRET_REGISTRY}":      "allowed",
		"${file:" + slash(dir) + "/smtp}":        "allowed-file",
	} {
		if got := ResolveSecret(reference); got != want {
			t.Errorf("ResolveSecret(%s) = %q, want %q", reference, got, want)
		}
	}
}

// A link inside the directory must not lead out of it.
func TestAReferenceDoesNotFollowALinkOutOfTheDirectory(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(outside, []byte("host-private"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Skipf("this system does not allow making a link: %v", err)
	}
	t.Setenv("BABELSUITE_SECRET_DIR", dir)
	if got := ResolveSecret("${file:" + filepath.ToSlash(dir) + "/link}"); got != "" {
		t.Fatalf("read through the link: %q", got)
	}
}

// An error about a broken reference is shown to an admin and written to the log,
// so it may name the variable or the file, and never the secret that is held
// in the places next to it.
func TestABrokenReferenceNeverPutsASecretInItsError(t *testing.T) {
	const secret = "known-secret-value-4f9c"
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "key"), []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BABELSUITE_SECRET_DIR", dir)
	t.Setenv("BABELSUITE_SECRET_HELD", secret)
	t.Setenv("JWT_SECRET", secret)
	slash := filepath.ToSlash

	for _, reference := range []string{
		"${env:BABELSUITE_SECRET_NOT_SET}",
		"${env:JWT_SECRET}",
		"${env:BABELSUITE_SECRET_DIR}",
		"${file:" + slash(dir) + "/missing}",
		"${file:" + slash(dir) + "/folder}",
		"${file:" + slash(dir) + "/../key}",
		"${file:/etc/passwd}",
	} {
		got, ok, err := readSecretReference(reference)
		if !ok || err == nil {
			t.Errorf("%s: want an error, got %q, %v", reference, got, err)
			continue
		}
		if strings.Contains(err.Error(), secret) || strings.Contains(got, secret) {
			t.Errorf("%s: the secret is in the answer: %q %v", reference, got, err)
		}
	}
}
