package project

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/journal"
)

//nolint:paralleltest // The fake remote helper owns PATH and the lazy-fetch environment.
func TestRepositoryEvidenceNeverLazyFetchesUnderLock(t *testing.T) {
	for _, operation := range []string{"observation", "preview", "ancestry"} {
		t.Run(operation, func(t *testing.T) {
			root := initRepositoryFixture(t)
			resolve := func(ref string) string {
				t.Helper()
				cmd := exec.Command("git", "-C", root, "rev-parse", ref)
				raw, err := cmd.Output()
				if err != nil {
					t.Fatal(err)
				}
				return strings.TrimSpace(string(raw))
			}
			head := resolve("HEAD")
			missing := head
			if operation != "ancestry" {
				missing = resolve("HEAD:tracked.txt")
				writeFixtureFile(t, root, "tracked.txt", "edited\n")
			}
			for _, entry := range [][2]string{{"remote.origin.url", "fidprobe::unused"}, {"remote.origin.promisor", "true"}, {"remote.origin.partialclonefilter", "blob:none"}, {"protocol.fidprobe.allow", "always"}} {
				runGit(t, root, "config", entry[0], entry[1])
			}
			bin := t.TempDir()
			marker := filepath.Join(bin, "network-attempt")
			if err := os.WriteFile(filepath.Join(bin, "git-remote-fidprobe"), []byte("#!/bin/sh\n: > \"$FID_NETWORK_PROBE\"\nexit 1\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("FID_NETWORK_PROBE", marker)
			t.Setenv("GIT_NO_LAZY_FETCH", "0")
			if err := os.Remove(filepath.Join(root, ".git", "objects", missing[:2], missing[2:])); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(config.LedgerDir(root), 0o700); err != nil {
				t.Fatal(err)
			}
			var previewErr error
			if operation == "preview" {
				_, previewErr = PrepareObservation(root, false)
			}
			err := journal.WithLock(root, journal.LockOwner{Command: "evidence recheck"}, func(*journal.WriteLock) error {
				if operation == "preview" {
					return previewErr
				}
				if operation == "observation" {
					_, err := ObserveRepository(root)
					return err
				}
				_, err := IsAncestor(root, head, head)
				return err
			})
			if err == nil {
				t.Fatal("missing local object was accepted")
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("%s attempted a lazy fetch for local repository evidence", operation)
			}
		})
	}
}
