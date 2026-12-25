package gittest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TrackInputs exposes repository files used by a child process to Go's test
// cache. Walking directories records their listings, including changes when
// new inputs are added. Opening regular files records them as ordinary Go
// test inputs, with the same cache rules as files read directly by a test.
func TrackInputs(t testing.TB, paths ...string) {
	t.Helper()
	for _, path := range paths {
		trackInputs(t, path, true)
	}
}

func trackInputs(t testing.TB, path string, recursive bool) {
	t.Helper()
	err := filepath.WalkDir(path, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if !recursive && name != path {
				return filepath.SkipDir
			}
			return nil
		}
		kind := entry.Type()
		if kind&fs.ModeSymlink != 0 {
			target, err := os.Stat(name)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			kind = target.Mode().Type()
		}
		if !kind.IsRegular() && !kind.IsDir() {
			return nil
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

// BuildFID builds the checked-in module for tests of the standalone CLI.
// The integration suite exercises VCS-stamped builds with result caching off.
func BuildFID(t *testing.T, root string) string {
	t.Helper()
	root, err := filepath.Abs(root)
	if err != nil {
		t.Fatalf("resolve fid source root: %v", err)
	}
	TrackInputs(t, filepath.Join(root, "go.mod"))
	for _, name := range []string{"go.sum", "vendor/modules.txt"} {
		path := filepath.Join(root, name)
		// Stat also records the absence of an optional input.
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			TrackInputs(t, path)
		}
	}
	trackFIDPackages(t, root)

	binary := filepath.Join(t.TempDir(), "fid")
	cmd := fidBuildCommand(t, root, "build", "-o", binary)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fid: %v\n%s", err, output)
	}
	return binary
}

func trackFIDPackages(t *testing.T, root string) {
	t.Helper()
	cmd := fidBuildCommand(t, root, "list", "-deps", "-json=Dir,EmbedPatterns,CgoFiles,SFiles")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("list fid build inputs: %v\n%s", err, &stderr)
	}
	packages := json.NewDecoder(bytes.NewReader(output))
	for {
		var pkg struct {
			Dir                             string
			EmbedPatterns, CgoFiles, SFiles []string
		}
		if err := packages.Decode(&pkg); errors.Is(err, io.EOF) {
			return
		} else if err != nil {
			t.Fatalf("decode fid build inputs: %v", err)
		}
		relative, err := filepath.Rel(root, pkg.Dir)
		if err != nil || !filepath.IsLocal(relative) {
			continue
		}
		// Listings catch new source files. Embedded files and native
		// includes can also live in subdirectories of their package.
		recursive := len(pkg.EmbedPatterns)+len(pkg.CgoFiles)+len(pkg.SFiles) > 0
		trackInputs(t, pkg.Dir, recursive)
	}
}

func fidBuildCommand(t *testing.T, root, operation string, flags ...string) *exec.Cmd {
	// Cmd.Dir makes os/exec stat the checkout, causing unrelated root
	// directory changes to invalidate the result. Let go change directory
	// in the child instead; the build inputs are tracked explicitly above.
	args := append([]string{"-C", root, operation, "-buildvcs=false"}, flags...)
	cmd := exec.CommandContext(t.Context(), "go", append(args, "./cmd/fid")...)
	cmd.Env = append(cmd.Environ(), "GOWORK=off")
	return cmd
}
