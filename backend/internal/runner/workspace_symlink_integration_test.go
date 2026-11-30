//go:build integration

package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A real container, not a test calling os.Symlink itself, makes every link —
// as a step genuinely could. The collector must still refuse each one that
// leaves the workspace, and still read a plain file and a link that stays
// inside normally.
func TestCollectMountArtifactsRefusesASymlinkFromARealContainer(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil || !pingDocker(context.Background()) {
		t.Skip("docker is not available")
	}

	workspace := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("OUTSIDE-THE-WORKSPACE"), 0o600); err != nil {
		t.Fatal(err)
	}

	script := `set -e
echo plain > plain.txt
mkdir -p reports
ln -s /outside/secret.txt reports/abs-link.txt
ln -s ../../../../../../etc/hostname reports/deep-link.txt
ln -s /proc/self/environ reports/proc-link.txt
ln -s ../plain.txt reports/inside-link.txt
ls -laR
chmod -R 777 . || true`
	out, err := exec.Command("docker", "run", "--rm",
		"-v", workspace+":/w",
		"-v", outside+":/outside:ro",
		"-w", "/w",
		"busybox", "sh", "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("the container that plants the links failed: %v\n%s", err, out)
	}
	t.Logf("container output:\n%s", out)

	for _, export := range []string{"reports/abs-link.txt", "reports/deep-link.txt", "reports/proc-link.txt"} {
		result := collectOne(t, workspace, export)
		if len(result.Files) != 0 {
			t.Errorf("%s: a real container's link was followed, got %+v", export, result.Files)
		}
		if result.Err == nil {
			t.Errorf("%s: expected an error naming the escaping link, got none (missing=%v)", export, result.Missing)
		}
	}

	plain := collectOne(t, workspace, "plain.txt")
	if plain.Err != nil || len(plain.Files) != 1 || string(plain.Files[0].Content) != "plain\n" {
		t.Fatalf("a plain file must still read normally, got %+v", plain)
	}
	inside := collectOne(t, workspace, "reports/inside-link.txt")
	if inside.Err != nil || len(inside.Files) != 1 || string(inside.Files[0].Content) != "plain\n" {
		t.Fatalf("a link that stays inside the workspace must still read normally, got %+v", inside)
	}
}
