package privatefile

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteAndTightenLeaveOnlyTheOwnerAccess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows files have no group or other permission bits")
	}
	path := filepath.Join(t.TempDir(), "secrets.yaml")

	// A file from an earlier version, readable by everyone.
	if err := os.WriteFile(path, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := Tighten(path)
	if err != nil || !changed {
		t.Fatalf("Tighten = %v, %v; want it to change the file", changed, err)
	}
	if changed, err = Tighten(path); err != nil || changed {
		t.Fatalf("a second Tighten = %v, %v; want nothing to do", changed, err)
	}

	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Write(path, []byte("b")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != Mode {
		t.Fatalf("mode = %o, want %o", got, Mode)
	}
}

func TestTightenIgnoresAMissingFile(t *testing.T) {
	if changed, err := Tighten(filepath.Join(t.TempDir(), "absent")); err != nil || changed {
		t.Fatalf("Tighten = %v, %v; want nothing", changed, err)
	}
}
