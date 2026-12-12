package server

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// sweepInterval is the daily re-check; the first pass runs shortly
// after boot so a long-lived process cannot coast a year on a stale
// dir listing.
const (
	sweepFirstPass = time.Minute
	sweepInterval  = 24 * time.Hour
)

// sweepArtifacts removes artifacts_dir entries older than cutoff.
// Declarations are write-once, so an entry's mtime is the time of its
// last declaration: nothing recent is ever touched. Returns the number
// of entries removed; failures are logged and never fatal.
func sweepArtifacts(root string, cutoff time.Time, log *slog.Logger) int {
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	removed := 0
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if !info.ModTime().Before(cutoff) {
			continue
		}
		path := filepath.Join(root, entry.Name())
		var rmErr error
		if entry.IsDir() {
			rmErr = os.RemoveAll(path)
		} else {
			rmErr = os.Remove(path)
		}
		if rmErr != nil {
			log.Warn("artifact sweep: remove failed", "path", path, "err", rmErr)
			continue
		}
		removed++
	}
	if removed > 0 {
		log.Info("artifact sweep: removed stale artifacts", "count", removed, "cutoff", cutoff.Format(time.RFC3339))
	}
	return removed
}

// sweepArtifactsLoop runs the retention sweep once shortly after boot
// and then daily until the server shuts down.
func (a *app) sweepArtifactsLoop(ctx context.Context, retentionDays int) {
	if retentionDays <= 0 {
		return
	}
	cutoffFor := func(now time.Time) time.Time {
		return now.Add(-time.Duration(retentionDays) * 24 * time.Hour)
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(sweepFirstPass):
	}
	sweepArtifacts(a.artifactsDir, cutoffFor(time.Now()), a.logger)
	t := time.NewTicker(sweepInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			sweepArtifacts(a.artifactsDir, cutoffFor(time.Now()), a.logger)
		}
	}
}
