package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
)

func TestEpicValidationVerifyRestoresSharedMissingArtifact(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		checks []string
		paths  []string
	}{
		{"across checks", []string{"firstproof", "secondproof"}, []string{"receipt.txt"}},
		{"across paths", []string{"proof"}, []string{"duplicate.txt", "receipt.txt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, epic := sharedArtifactVerificationFixture(t, tc.checks, tc.paths)
			verify := []string{"--json", "epic", "validation", "verify", epic, "--actor", "agent:builder", "--idempotency-key"}
			initial, _ := lifecycleResult(t, f.run(append(verify, "initial")...), "epic.validation.verify")
			id, digest := assertSharedVerifiedArtifact(t, initial, len(tc.checks), tc.paths)
			path := filepath.Join(config.LedgerDir(f.workspace), "artifacts", strings.TrimPrefix(digest, "sha256:"))
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			input := filepath.Join(t.TempDir(), "artifact.json")
			writeActivationInput(t, input, map[string]any{"artifact_id": id})
			observe := []string{"--json", "artifact", "verify", "--input", input, "--actor", "agent:builder", "--idempotency-key"}
			missing, _ := lifecycleResult(t, f.run(append(observe, "missing")...), "artifact.verify")
			if missing["changed"] != true || missing["artifact"].(map[string]any)["availability"] != "missing" {
				t.Fatalf("missing observation=%v", missing)
			}

			count := startEventCount(t, f.workspace)
			restored, event := lifecycleResult(t, f.run(append(verify, "restored")...), "epic.validation.verify")
			gotID, gotDigest := assertSharedVerifiedArtifact(t, restored, len(tc.checks), tc.paths)
			if gotID != id || gotDigest != digest {
				t.Fatalf("restored Artifact=%s,%s; want %s,%s", gotID, gotDigest, id, digest)
			}
			if startEventCount(t, f.workspace) != count+1 {
				t.Fatal("restoration must append exactly one verification Event")
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "receipt" {
				t.Fatalf("restored contents=%q,%v", data, err)
			}
			if r := f.run("rebuild"); r.err != nil {
				t.Fatalf("rebuild=%#v", r)
			}
			replayed, replayEvent := lifecycleResult(t, f.run(append(verify, "restored")...), "epic.validation.verify")
			assertSharedVerifiedArtifact(t, replayed, len(tc.checks), tc.paths)
			if replayEvent.(map[string]any)["id"] != event.(map[string]any)["id"] || startEventCount(t, f.workspace) != count+1 {
				t.Fatal("verification retry after rebuild must replay without a write")
			}
			available, _ := lifecycleResult(t, f.run(append(observe, "available")...), "artifact.verify")
			if available["changed"] != false || available["artifact"].(map[string]any)["availability"] != "available" {
				t.Fatalf("verification did not record restored availability: %v", available)
			}
		})
	}
}

func sharedArtifactVerificationFixture(t *testing.T, checks, paths []string) (*statusFixture, string) {
	t.Helper()
	f, epic := newEpicCancellationFixture(t)
	f.clock = time.Now
	for _, name := range checks {
		appendPolicy(t, f.workspace, fmt.Sprintf("\n[checks.%s]\nrun = ['sh', '-c', 'printf receipt > receipt.txt; printf receipt > duplicate.txt']\ntimeout = '5s'\nartifacts = [%s]\n", name, "'"+strings.Join(paths, "', '")+"'"))
	}
	if err := os.WriteFile(filepath.Join(f.workspace, ".gitignore"), []byte("receipt.txt\nduplicate.txt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	identityGit(t, f.workspace, "add", ".gitignore")
	identityGit(t, f.workspace, "update-ref", "refs/remotes/origin/trunk", policyCommit(t, f.workspace))
	for _, name := range checks {
		lifecycleResult(t, f.run("--json", "epic", "validation", "add", epic, "--claim", "Shared contents retained", "--verifier", "check:"+name, "--actor", "agent:builder", "--idempotency-key", "claim-"+name), "epic.validation.add")
	}
	return f, epic
}

func assertSharedVerifiedArtifact(t *testing.T, result map[string]any, checkCount int, paths []string) (string, string) {
	t.Helper()
	checks := result["checks"].([]any)
	if len(checks) != checkCount {
		t.Fatalf("checks=%v; want %d", checks, checkCount)
	}
	var id, digest string
	for _, raw := range checks {
		pass := raw.(map[string]any)
		check := pass["check"].(map[string]any)
		if pass["outcome"] != "passed" || check["counts"] != true {
			t.Fatalf("verification did not pass: %v", pass)
		}
		artifacts := check["artifacts"].([]any)
		if len(artifacts) != len(paths) {
			t.Fatalf("artifacts=%v; want paths %v", artifacts, paths)
		}
		for i, raw := range artifacts {
			artifact := raw.(map[string]any)
			if id == "" {
				id, digest = artifact["id"].(string), artifact["digest"].(string)
			}
			if artifact["id"] != id || artifact["digest"] != digest || artifact["path"] != paths[i] {
				t.Fatalf("Artifact=%v; want shared %s,%s at %s", artifact, id, digest, paths[i])
			}
		}
	}
	return id, digest
}
