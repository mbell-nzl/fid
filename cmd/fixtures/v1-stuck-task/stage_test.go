package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
	"github.com/mbell-nzl/fid/internal/status"
	fidmigrations "github.com/mbell-nzl/fid/migrations"
)

func TestMain(m *testing.M) { os.Exit(gittest.Main(m)) }

func TestStageAcrossUTCMidnight(t *testing.T) { //nolint:paralleltest // The disposable fixture isolates its process environment.
	// run resolves the fixture directory before passing it to stage.
	dir := gittest.ResolvedPath(t, t.TempDir())
	if err := isolate(dir); err != nil {
		t.Fatal(err)
	}
	// The lapse crosses midnight. All history must precede it, including
	// genesis and task creation, or journal append refuses the older date.
	now := time.Date(2026, 11, 30, 0, 30, 0, 0, time.UTC)
	f, err := stage(dir, now)
	if err != nil {
		t.Fatal(err)
	}
	r, err := status.Build(status.Options{WorkspaceRoot: f.builder, MigrationsFS: fidmigrations.FS, Environment: os.Environ(), Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.NeedsYou) != 1 || r.NeedsYou[0].Kind != "hold-lapsed" || r.NeedsYou[0].Subject.ID != f.task {
		t.Fatalf("midnight fixture status: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(f.builder, "greeting.txt")); err != nil {
		t.Fatal(err)
	}
}
