package server

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSweepArtifactsRemovesOnlyStaleEntries(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	old := now.Add(-45 * 24 * time.Hour)

	freshDir := filepath.Join(root, "fresh-session")
	staleDir := filepath.Join(root, "stale-session")
	for _, d := range []string{freshDir, staleDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "page-1.html"), []byte("<p>x</p>"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	staleFile := filepath.Join(root, "stray.html")
	if err := os.WriteFile(staleFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{staleDir, staleFile} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	removed := sweepArtifacts(root, now.Add(-30*24*time.Hour), slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if removed != 2 {
		t.Fatalf("removed = %d, want 2", removed)
	}
	if _, err := os.Stat(freshDir); err != nil {
		t.Fatalf("fresh dir removed: %v", err)
	}
	if _, err := os.Stat(staleDir); !os.IsNotExist(err) {
		t.Fatalf("stale dir still present: %v", err)
	}
	if _, err := os.Stat(staleFile); !os.IsNotExist(err) {
		t.Fatalf("stale file still present: %v", err)
	}
}

func TestSweepArtifactsAbsentRootIsQuiet(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	if removed := sweepArtifacts(root, time.Now(), slog.New(slog.NewTextHandler(os.Stderr, nil))); removed != 0 {
		t.Fatalf("removed = %d on absent root, want 0", removed)
	}
}
