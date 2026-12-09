package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"strings"
	"testing"
)

func TestVersionFlagOutsideWorkspace(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"--version"},
		{"--json", "--version"},
		{"--project", "missing", "--version"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			outside := t.TempDir()
			before := grammarTree(t, outside)
			result := executeCommandForTest(outside, args...)
			if result.err != nil || result.stderr != "" || result.stdout != "fid VCS information unavailable\n" {
				t.Fatalf("version: %#v", result)
			}
			if after := grammarTree(t, outside); !reflect.DeepEqual(before, after) {
				t.Fatal("version wrote files outside a workspace")
			}
		})
	}
}

func TestVersionFlagHelp(t *testing.T) {
	t.Parallel()
	result := executeCommandForTest(t.TempDir(), "--help")
	if result.err != nil || result.stderr != "" || !strings.Contains(result.stdout, "--version") {
		t.Fatalf("help: %#v", result)
	}
}

func TestVersionFlagWithoutVCSBuild(t *testing.T) {
	t.Parallel()
	binary := filepath.Join(t.TempDir(), "fid")
	command := exec.CommandContext(t.Context(), "go", "build", "-buildvcs=false", "-o", binary, ".")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build without VCS: %v: %s", err, output)
	}
	outside := t.TempDir()
	stdout, stderr, exit := runAdoptedFID(t, binary, outside, "--version")
	if exit != 0 || stderr != "" || stdout != "fid VCS information unavailable\n" {
		t.Fatalf("version without VCS: exit=%d stdout=%q stderr=%q", exit, stdout, stderr)
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("version wrote files: %v %v", entries, err)
	}
}

func TestFormatBuildVersion(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name, revision, commitTime, modified, want string
	}{
		{"clean", "0123456789abcdef0123456789abcdef01234567", "2026-12-08T09:10:11Z", "false", "revision 0123456789ab, commit 2026-12-08T09:10:11Z, modified=false"},
		{"dirty", "abcdef0123456789abcdef0123456789abcdef01", "2026-12-09T10:11:12Z", "true", "revision abcdef012345, commit 2026-12-09T10:11:12Z, modified=true"},
		{"no VCS", "", "", "", "VCS information unavailable"},
		{"short revision", "abcdef", "2026-12-09T10:11:12Z", "false", "VCS information unavailable"},
		{"missing time", "0123456789abcdef0123456789abcdef01234567", "", "false", "VCS information unavailable"},
		{"missing modified", "0123456789abcdef0123456789abcdef01234567", "2026-12-09T10:11:12Z", "", "VCS information unavailable"},
	} {
		t.Run(row.name, func(t *testing.T) {
			settings := []debug.BuildSetting{
				{Key: "GOARCH", Value: "amd64"},
				{Key: "vcs.modified", Value: row.modified},
				{Key: "vcs.revision", Value: row.revision},
				{Key: "vcs.time", Value: row.commitTime},
			}
			if got := formatBuildVersion(settings); got != row.want {
				t.Fatalf("version = %q, want %q", got, row.want)
			}
		})
	}
}
