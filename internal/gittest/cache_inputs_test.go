package gittest_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestBuildFIDInvalidatesCacheWhenAnImportedPackageGainsAFile(t *testing.T) {
	t.Parallel()
	root := gittest.NewWorkspace(t)
	source, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	// The probe loads the same gittest package through a local replacement.
	gittest.TrackInputs(t, filepath.Join(source, "go.mod"))
	write := func(name, contents string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		// Go declines to cache freshly written files. Age the inputs so
		// the unchanged run can serve as a cache-hit control.
		past := time.Unix(100, 0)
		if err := os.Chtimes(path, past, past); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", fmt.Sprintf(`module github.com/mbell-nzl/fid/cacheprobe

go 1.26.2

require github.com/mbell-nzl/fid v0.0.0
replace github.com/mbell-nzl/fid => %q
`, source))
	write("go.sum", "")
	for _, dir := range []string{"internal", "migrations"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write("cmd/fid/main.go", `package main
import "github.com/mbell-nzl/fid/cacheprobe/versioninfo"
func main() { print(versioninfo.Version) }
`)
	write("versioninfo/version.go", "package versioninfo\nvar Version = \"original\"\n")
	write("probe/build_test.go", `package probe

import (
	"os/exec"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestBuiltFID(t *testing.T) {
	t.Parallel()
	binary := gittest.BuildFID(t, "..")
	out, err := exec.CommandContext(t.Context(), binary).CombinedOutput()
	if err != nil || string(out) != "original" {
		t.Fatalf("built fid output = %q, error = %v", out, err)
	}
}
`)
	configHome := t.TempDir()
	configEnv := []string{"XDG_CONFIG_HOME=" + configHome}
	switch runtime.GOOS {
	case "darwin", "ios":
		configEnv = append(configEnv, "HOME="+configHome)
	case "windows":
		configEnv = append(configEnv, "AppData="+configHome)
	}
	goCommand := func(args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), "go", args...)
		cmd.Dir = root
		cmd.Env = append(cmd.Environ(), configEnv...)
		cmd.Env = append(cmd.Env, "GODEBUG=", "GOENV=off", "GOFLAGS=", "GOWORK=off")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := goCommand("telemetry", "off"); err != nil {
		t.Fatalf("disable Go telemetry: %v\n%s", err, out)
	}
	probe := func() (string, error) { return goCommand("test", "-run", "^TestBuiltFID$", "./probe") }
	if out, err := probe(); err != nil || strings.Contains(out, "(cached)") {
		t.Fatalf("prime passing result: %v\n%s", err, out)
	}
	if out, err := probe(); err != nil || !strings.Contains(out, "(cached)") {
		t.Fatalf("unchanged inputs should reuse the passing result: %v\n%s", err, out)
	}
	write("versioninfo/extra.go", "package versioninfo\nfunc init() { Version = \"changed\" }\n")
	if out, err := probe(); err == nil || !strings.Contains(out, `built fid output = "changed"`) {
		t.Fatalf("adding a file to an imported package should rerun the test: %v\n%s", err, out)
	}
}
