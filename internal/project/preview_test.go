package project

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/journal"
)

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
