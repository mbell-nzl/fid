package gittest

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TrackInputs exposes repository files used by a child process to Go's test
// cache. Walking directories records their listings, including changes when
// new inputs are added. Opening the files records them as ordinary Go test
// inputs, with the same cache rules as files read directly by a test.
func TrackInputs(t testing.TB, paths ...string) {
	t.Helper()
	for _, path := range paths {
		err := filepath.WalkDir(path, func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			file, err := os.Open(name)
			if err != nil {
				return err
			}
			return file.Close()
		})
		if err != nil {
			t.Fatalf("track child inputs under %q: %v", path, err)
		}
	}
}

// BuildFID builds the checked-in module for tests of the standalone CLI.
// The integration suite exercises VCS-stamped builds with result caching off.
func BuildFID(t *testing.T, root string) string {
	t.Helper()
	TrackInputs(t,
		filepath.Join(root, "cmd"), filepath.Join(root, "internal"), filepath.Join(root, "migrations"),
		filepath.Join(root, "go.mod"), filepath.Join(root, "go.sum"),
	)
	vendor := filepath.Join(root, "vendor")
	if _, err := os.Stat(vendor); !os.IsNotExist(err) {
		TrackInputs(t, vendor)
	}
	binary := filepath.Join(t.TempDir(), "fid")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", binary, "./cmd/fid")
	cmd.Dir = root
	cmd.Env = append(cmd.Environ(), "GOWORK=off")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fid: %v\n%s", err, output)
	}
	return binary
}
