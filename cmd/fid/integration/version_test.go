//go:build integration

package integration

import (
	"bytes"
	"debug/buildinfo"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestVersionReportsEmbeddedBuildOutsideRepository(t *testing.T) {
	t.Parallel()
	binary := integrationFIDBinary(t)
	info, err := buildinfo.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{}
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	revision, commitTime, modified := settings["vcs.revision"], settings["vcs.time"], settings["vcs.modified"]
	if len(revision) < 12 || commitTime == "" || (modified != "true" && modified != "false") {
		t.Fatalf("integration binary has no complete VCS stamp: %v", settings)
	}
	want := fmt.Sprintf("fid revision %s, commit %s, modified=%s\n", revision[:12], commitTime, modified)
	for _, args := range [][]string{{"--version"}, {"--json", "--version"}, {"--project", "missing", "--version"}} {
		t.Run(fmt.Sprint(args), func(t *testing.T) {
			outside := t.TempDir()
			command := exec.CommandContext(t.Context(), binary, args...)
			command.Dir = outside
			command.Env = append(os.Environ(), "PATH="+outside, "XDG_CONFIG_HOME="+filepath.Join(outside, "config"))
			var stdout, stderr bytes.Buffer
			command.Stdout, command.Stderr = &stdout, &stderr
			if err := command.Run(); err != nil || stderr.Len() != 0 || stdout.String() != want {
				t.Fatalf("version: %v stdout=%q stderr=%q, want %q", err, stdout.String(), stderr.String(), want)
			}
			if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
				t.Fatalf("version wrote files: %v %v", entries, err)
			}
		})
	}
}
