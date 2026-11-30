package project

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/journal"
)

func TestObservationPreviewRechecksReplacementRefs(t *testing.T) {
	t.Parallel()
	for _, headOnly := range []bool{false, true} {
		for _, change := range []string{"add", "retarget", "remove", "unchanged", "repack"} {
			t.Run(fmt.Sprintf("headOnly=%t/%s", headOnly, change), func(t *testing.T) {
				t.Parallel()
				checkReplacementPreview(t, headOnly, change)
			})
		}
	}
}

//nolint:paralleltest // Git selects its replacement namespace from process-global environment.
func TestObservationPreviewRechecksCustomReplacementRefs(t *testing.T) {
	t.Setenv("GIT_REPLACE_REF_BASE", "refs/fid-test-replacements/")
	checkReplacementPreview(t, false, "retarget")
}

func checkReplacementPreview(t *testing.T, headOnly bool, change string) {
	t.Helper()
	root := initRepositoryFixture(t)
	base := replacementOID(t, root)
	runGit(t, root, "commit", "--amend", "--allow-empty", "-qm", "Same tree replacement")
	sameTree := replacementOID(t, root)
	writeFixtureFile(t, root, "tracked.txt", "replacement contents\n")
	runGit(t, root, "add", "tracked.txt")
	runGit(t, root, "commit", "--amend", "-qm", "Different tree replacement")
	differentTree := replacementOID(t, root)
	runGit(t, root, "reset", "--hard", base)
	if change != "add" {
		runGit(t, root, "replace", base, sameTree)
	}
	if change != "repack" {
		runGit(t, root, "pack-refs", "--all", "--prune")
	}
	preview, err := PrepareObservation(root, headOnly)
	if err != nil || preview.observation.Dirty {
		t.Fatalf("prepare clean observation: %#v/%v", preview.observation, err)
	}
	switch change {
	case "add", "retarget":
		runGit(t, root, "replace", "-f", base, differentTree)
		fresh, err := ObserveRepository(root)
		if err != nil || !fresh.Dirty || fresh.TreeOID == preview.observation.TreeOID {
			t.Fatalf("replacement did not change Git's effective tree: %#v/%v", fresh, err)
		}
	case "remove":
		runGit(t, root, "replace", "-d", base)
	case "repack":
		runGit(t, root, "pack-refs", "--all", "--prune")
	}
	if err := os.MkdirAll(config.LedgerDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	err = journal.WithLock(root, journal.LockOwner{Command: "recheck replacement refs"}, func(*journal.WriteLock) error {
		got, err := preview.Recheck(root)
		if err == nil && !reflect.DeepEqual(got, preview.observation) {
			t.Fatalf("cached observation differs: %#v", got)
		}
		return err
	})
	if change == "unchanged" || change == "repack" {
		if err != nil {
			t.Fatal(err)
		}
	} else if err == nil || !strings.Contains(err.Error(), "evidence changed; retry") {
		t.Fatalf("stale replacement evidence accepted: %v", err)
	}
}

func replacementOID(t *testing.T, root string) string {
	t.Helper()
	oid, err := gitText(root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return oid
}

func TestObservationPreviewRechecksLocalInputs(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"none", "tracked bytes", "untracked bytes", "index", "head", "attributes", "config", "operation", "hidden change", "normalized bytes"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			root := initRepositoryFixture(t)
			if change == "normalized bytes" {
				writeFixtureFile(t, root, ".git/info/attributes", "tracked.txt filter=normalize\n")
				runGit(t, root, "config", "filter.normalize.clean", "sed '/^ignored$/d'")
			}
			preview, err := PrepareObservation(root, false)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "tracked bytes", "hidden change":
				writeFixtureFile(t, root, "tracked.txt", "different\n")
				if change == "hidden change" {
					runGit(t, root, "update-index", "--assume-unchanged", "tracked.txt")
				}
			case "normalized bytes":
				file, err := os.OpenFile(filepath.Join(root, "tracked.txt"), os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				_, err = file.WriteString("ignored\n")
				if closeErr := file.Close(); err != nil || closeErr != nil {
					t.Fatalf("append: %v/%v", err, closeErr)
				}
				if got, err := ObserveRepository(root); err != nil || got.Dirty {
					t.Fatalf("filter no longer normalizes the edit: %#v/%v", got, err)
				}
			case "untracked bytes":
				writeFixtureFile(t, root, "new\nfile", "new\n")
			case "index":
				writeFixtureFile(t, root, "tracked.txt", "different\n")
				runGit(t, root, "add", "tracked.txt")
				writeFixtureFile(t, root, "tracked.txt", "base\n")
			case "head":
				runGit(t, root, "commit", "--allow-empty", "-qm", "new head")
			case "attributes":
				writeFixtureFile(t, root, ".git/info/attributes", "tracked.txt -text\n")
			case "config":
				runGit(t, root, "config", "filter.new.clean", "cat")
			case "operation":
				writeFixtureFile(t, root, ".git/MERGE_HEAD", strings.Repeat("a", 40)+"\n")
			}
			if err := os.MkdirAll(config.LedgerDir(root), 0o700); err != nil {
				t.Fatal(err)
			}
			err = journal.WithLock(root, journal.LockOwner{Command: "recheck raw inputs"}, func(*journal.WriteLock) error {
				got, err := preview.Recheck(root)
				if change == "none" && !reflect.DeepEqual(got, preview.observation) {
					t.Fatalf("unchanged observation differs: %#v", got)
				}
				return err
			})
			if change == "none" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "evidence changed; retry") {
				t.Fatalf("stale evidence accepted: %v", err)
			}
		})
	}
}

func TestLocalStateDoesNotRunFilesystemMonitor(t *testing.T) {
	t.Parallel()
	root := initRepositoryFixture(t)
	bin := t.TempDir()
	marker := filepath.Join(bin, "monitor-called")
	helper := filepath.Join(bin, "monitor")
	script := "#!/bin/sh\n: > '" + strings.ReplaceAll(marker, "'", "'\\''") + "'\nprintf 'token\\0'\n"
	if err := os.WriteFile(helper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "config", "core.fsmonitor", helper)
	if err := os.MkdirAll(config.LedgerDir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := journal.WithLock(root, journal.LockOwner{Command: "raw validation"}, func(*journal.WriteLock) error {
		_, err := LocalState(root)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("raw input validation ran a configured filesystem monitor")
	}
}
