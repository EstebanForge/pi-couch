package bridge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRevFollowsSymlink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	target := filepath.Join(home, "bridge.ts")
	if err := os.WriteFile(target, []byte("const BRIDGE_REV = \"20261223\";\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".pi", "agent", "extensions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "pi-couch-bridge.ts")); err != nil {
		t.Fatal(err)
	}
	rev, err := Rev()
	if err != nil {
		t.Fatal(err)
	}
	if rev != "20261223" {
		t.Fatalf("rev = %q", rev)
	}
}
