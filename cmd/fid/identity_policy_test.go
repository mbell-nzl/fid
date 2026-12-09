package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestInitAndBackupIgnoreNewPolicyKeys(t *testing.T) {
	t.Parallel()
	fixture := newBackupFixture(t)
	root := gittest.NewWorkspace(t)
	const id = "project-0123456789abcdef0123456789abcdef"
	const contents = "# identity from a newer fid\n[project]\nid = '" + id + "'\n[future]\nenabled = true\n[lanes.standard]\nfuture = true\n"
	path := filepath.Join(root, config.ProjectIdentityFileName)
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	runInitCommand(t, root, "--json", "init", "--prefix", "FID")
	project, err := config.ReadProjectConfig(config.WorkspacePathsForRoot(root).ConfigPath)
	if err != nil || project.ProjectID != id {
		t.Fatalf("initialized project = %+v, %v; want identity %s", project, err, id)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != contents {
		t.Fatalf("init changed .fid.toml: %q, %v", got, err)
	}

	// Simulate the newer config reaching the local default-branch ref.
	commit := policyCommit(t, root)
	identityGit(t, root, "remote", "add", "origin", filepath.Join(fixture.base, "unused.git"))
	identityGit(t, root, "update-ref", "refs/remotes/origin/trunk", commit)
	identityGit(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	result := executeCommandForTest(root, "--json", "next", "--claim", "--actor", "agent:builder", "--model", "codex/gpt-6.1-sol")
	if result.err == nil || !strings.Contains(result.stderr, `"code":"policy-unavailable"`) || !strings.Contains(result.stderr, "unknown key") {
		t.Fatalf("new default-branch policy = %#v; want unknown-key refusal", result)
	}

	fixture.setTarget(fixture.target)
	record, _ := decodeBackupSuccess(t, fixture.backup(root, "--json"))
	if record.Outcome != "pushed" || record.ProjectID == nil || *record.ProjectID != id {
		t.Fatalf("backup = %+v; want pushed with identity %s", record, id)
	}
}
