package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
)

// The plugin installer rewrites the settings file the server reads at startup,
// so whatever it writes has to load again with its timestamps unchanged.
func TestPluginInstallerKeepsSettingsLoadable(t *testing.T) {
	python := pythonWithYAML(t)
	root := filepath.Join("..", "..", "..")

	// The second form is what an earlier installer left behind.
	spaced := regexp.MustCompile(`(\d{4}-\d{2}-\d{2})T([\d:.]+)Z`)
	for name, rewrite := range map[string]func([]byte) []byte{
		"as the server writes it": func(data []byte) []byte { return data },
		"with a space before the time": func(data []byte) []byte {
			return spaced.ReplaceAll(data, []byte("$1 $2+00:00"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "configuration.yaml")
			template, err := os.ReadFile(filepath.Join(root, "demo", "configuration.demo.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, template, 0o644); err != nil {
				t.Fatal(err)
			}

			store := NewFileStore(path)
			settings, err := store.Load()
			if err != nil {
				t.Fatal(err)
			}
			if len(settings.Registries) == 0 {
				t.Fatal("the demo settings have no registry to sync")
			}
			// A sync stamps both the registry and the file.
			synced, err := store.SyncRegistry(settings.Registries[0].RegistryID)
			if err != nil {
				t.Fatal(err)
			}
			wantUpdated := synced.UpdatedAt
			wantSynced := *synced.Registries[0].LastSyncedAt

			written, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, rewrite(written), 0o644); err != nil {
				t.Fatal(err)
			}

			script := filepath.Join(root, "scripts", "install-plugins.py")
			if out, err := exec.Command(python, script, "--settings", path).CombinedOutput(); err != nil {
				t.Fatalf("install-plugins.py: %v\n%s", err, out)
			}

			got, err := store.Load()
			if err != nil {
				t.Fatalf("the server cannot read what the installer wrote: %v", err)
			}
			// Python keeps microseconds, the server writes up to nanoseconds.
			const precision = 1000
			if !got.UpdatedAt.Truncate(precision).Equal(wantUpdated.Truncate(precision)) {
				t.Errorf("updatedAt = %v, want %v", got.UpdatedAt, wantUpdated)
			}
			last := got.Registries[0].LastSyncedAt
			if last == nil || !last.Truncate(precision).Equal(wantSynced.Truncate(precision)) {
				t.Errorf("lastSyncedAt = %v, want %v", last, wantSynced)
			}
		})
	}
}

// pythonWithYAML returns an interpreter that can run the installer. Without one
// the test is skipped on a developer machine and fails in CI, so that CI cannot
// pass without having run it.
func pythonWithYAML(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"python3", "python"} {
		if path, err := exec.LookPath(name); err == nil && exec.Command(path, "-c", "import yaml").Run() == nil {
			return path
		}
	}
	if os.Getenv("CI") != "" {
		t.Fatal("no Python with PyYAML to run scripts/install-plugins.py")
	}
	t.Skip("no Python with PyYAML")
	return ""
}
