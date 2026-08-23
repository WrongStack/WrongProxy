package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStateDir(t *testing.T) {
	t.Setenv("WRONGPROXY_HOME", t.TempDir()) // Must not override the fixed state path.
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("user home directory unavailable: %v", err)
	}

	got, err := StateDir()
	if err != nil {
		t.Fatalf("StateDir: %v", err)
	}
	want := filepath.Join(home, ".wrongproxy")
	if got != want {
		t.Errorf("StateDir() = %q, want %q", got, want)
	}
}
