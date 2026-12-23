//go:build unix

package gittest_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestTrackInputsSkipsNamedPipes(t *testing.T) {
	t.Parallel()
	const childInputDir = "FID_TRACK_TEST_INPUT_DIR"
	if dir := os.Getenv(childInputDir); dir != "" {
		gittest.TrackInputs(t, dir)
		return
	}
	for _, tc := range []struct {
		name string
		link bool
	}{
		{"pipe", false},
		{"link to a pipe", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			pipe := filepath.Join(dir, "unrelated.pipe")
			if tc.link {
				pipe = filepath.Join(t.TempDir(), "outside.pipe")
			}
			if err := unix.Mkfifo(pipe, 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.link {
				if err := os.Symlink(pipe, filepath.Join(dir, "pipe-link")); err != nil {
					t.Fatal(err)
				}
			}
			// A regression would block waiting for a writer. Bound the
			// child so it can fail without hanging the package.
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTrackInputsSkipsNamedPipes$")
			child.Env = append(child.Environ(), childInputDir+"="+dir, "XDG_CONFIG_HOME="+t.TempDir())
			if out, err := child.CombinedOutput(); err != nil {
				t.Fatalf("tracking inputs with a named pipe: %v (context: %v)\n%s", err, ctx.Err(), out)
			}
		})
	}
}
