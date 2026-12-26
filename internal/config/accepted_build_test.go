package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

const firstAcceptedCommit = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const nextAcceptedCommit = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
const thirdAcceptedCommit = "cccccccccccccccccccccccccccccccccccccccc"
const firstAcceptedDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const nextAcceptedDigest = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
const thirdAcceptedDigest = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
const acceptedFolder = "project-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func acceptanceEnvironment(t *testing.T) func(string) string {
	t.Helper()
	configHome := t.TempDir()
	return func(name string) string {
		if name == "XDG_CONFIG_HOME" {
			return configHome
		}
		return ""
	}
}

func TestAcceptBuildKeepsOnePreviousCommitAndProtectedProjects(t *testing.T) {
	t.Parallel()
	getenv := acceptanceEnvironment(t)
	ledger := filepath.Join(t.TempDir(), "fid") // The ledger need not exist yet.
	copyLedger := filepath.Join(t.TempDir(), "fid")
	protection := []ProtectedLedger{{Path: ledger, BackupFolder: acceptedFolder}}
	first := buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}
	next := buildStamp{revision: nextAcceptedCommit, modified: "false", digest: nextAcceptedDigest}
	third := buildStamp{revision: thirdAcceptedCommit, modified: "false", digest: thirdAcceptedDigest}

	assertInstalled := func(build buildStamp, additions []ProtectedLedger, want AcceptedBuilds) {
		t.Helper()
		record, err := acceptBuild(getenv, build, additions)
		if err != nil || !reflect.DeepEqual(record, want) {
			t.Fatalf("accept %s = %+v, %v; want %+v", build.revision, record, err, want)
		}
		path, err := acceptedBuildPath(getenv)
		if err != nil {
			t.Fatal(err)
		}
		stored, err := readAcceptedBuilds(path)
		if err != nil || !reflect.DeepEqual(stored, want) {
			t.Fatalf("stored acceptance = %+v, %v; want %+v", stored, err, want)
		}
	}
	assertInstalled(first, protection, AcceptedBuilds{Current: firstAcceptedCommit, CurrentDigest: firstAcceptedDigest, Ledgers: []string{ledger}, BackupFolders: []string{acceptedFolder}})
	want := AcceptedBuilds{Current: nextAcceptedCommit, Previous: firstAcceptedCommit, CurrentDigest: nextAcceptedDigest, PreviousDigest: firstAcceptedDigest, Ledgers: []string{ledger}, BackupFolders: []string{acceptedFolder}}
	assertInstalled(next, nil, want)
	assertInstalled(next, protection, want) // A repeated installation must leave rollback available.
	for _, row := range []struct {
		name  string
		stamp buildStamp
		allow bool
	}{
		{"installed", next, true},
		{"rollback", first, true},
		{"accepted digest without a stamp", buildStamp{digest: nextAcceptedDigest}, true},
		{"accepted digest with a mismatched stamp", buildStamp{revision: thirdAcceptedCommit, modified: "true", digest: nextAcceptedDigest}, true},
		{"unaccepted", third, false},
		{"same stamp different executable", buildStamp{revision: nextAcceptedCommit, modified: "false", digest: thirdAcceptedDigest}, false},
		{"dirty installed", buildStamp{revision: nextAcceptedCommit, modified: "true"}, false},
		{"unknown modification status", buildStamp{revision: nextAcceptedCommit}, false},
		{"unstamped", buildStamp{}, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			for _, resource := range []struct{ path, folder string }{{ledger, ""}, {copyLedger, acceptedFolder}} {
				err := checkBuildAccess(getenv, row.stamp, resource.path, resource.folder)
				if row.allow && err != nil {
					t.Fatalf("accepted build refused: %v", err)
				}
				if !row.allow {
					var refused *BuildAccessError
					if !errors.As(err, &refused) || refused.Reason != "unaccepted-build" ||
						!strings.Contains(err.Error(), row.stamp.description()) || !strings.Contains(err.Error(), nextAcceptedCommit) {
						t.Fatalf("expected refusal naming the relevant builds, got %v", err)
					}
				}
			}
			if err := checkBuildAccess(getenv, row.stamp, copyLedger, "project-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"); err != nil {
				t.Fatalf("unlisted copy and backup refused: %v", err)
			}
			if err := checkBuildAccess(getenv, row.stamp, ledger+"-copy", ""); err != nil {
				t.Fatalf("similar sibling ledger refused: %v", err)
			}
			// A missing unlisted repository should still get its ordinary
			// path error from the caller, not a build-acceptance refusal.
			missing := filepath.Join(copyLedger, "missing-parent", "fid")
			if err := checkBuildAccess(getenv, row.stamp, missing, ""); err != nil {
				t.Fatalf("unlisted missing path refused by build guard: %v", err)
			}
		})
	}
	want.Previous, want.Current = nextAcceptedCommit, thirdAcceptedCommit
	want.PreviousDigest, want.CurrentDigest = nextAcceptedDigest, thirdAcceptedDigest
	assertInstalled(third, nil, want)
	if err := checkBuildAccess(getenv, first, ledger, ""); err == nil {
		t.Fatal("a third install still allows the build before its predecessor")
	}
}

func TestUnstampedOrDirtyInstallationCannotReplaceAcceptance(t *testing.T) {
	t.Parallel()
	getenv := acceptanceEnvironment(t)
	path, err := acceptedBuildPath(getenv)
	if err != nil {
		t.Fatal(err)
	}
	protection := []ProtectedLedger{{Path: filepath.Join(t.TempDir(), "fid"), BackupFolder: acceptedFolder}}
	if _, err := acceptBuild(getenv, buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}, protection); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stamp := range []buildStamp{{}, {revision: nextAcceptedCommit, modified: "true"}, {revision: firstAcceptedCommit}, {revision: "abc", modified: "false"}} {
		if _, err := acceptBuild(getenv, stamp, nil); err == nil {
			t.Errorf("invalid build %+v was accepted", stamp)
		}
		after, err := os.ReadFile(path)
		if err != nil || string(after) != string(before) {
			t.Fatalf("failed acceptance replaced the record: %q, %v", after, err)
		}
	}
}

func TestAcceptBuildRefusesMismatchedExistingLedgerIdentity(t *testing.T) {
	t.Parallel()
	getenv := acceptanceEnvironment(t)
	first := buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}
	next := buildStamp{revision: nextAcceptedCommit, modified: "false", digest: nextAcceptedDigest}
	if _, err := acceptBuild(getenv, first, nil); err != nil {
		t.Fatal(err)
	}
	path, err := acceptedBuildPath(getenv)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ledger := filepath.Join(t.TempDir(), "fid")
	if _, err := WriteLedgerFiles(ledger, ProjectConfig{ProjectID: acceptedFolder, IssuePrefix: "FID", ArtifactRoot: "artifacts"}); err != nil {
		t.Fatal(err)
	}
	stale := "project-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if _, err := acceptBuild(getenv, next, []ProtectedLedger{{Path: ledger, BackupFolder: stale}}); err == nil ||
		!strings.Contains(err.Error(), acceptedFolder) || !strings.Contains(err.Error(), stale) {
		t.Errorf("expected refusal naming both project IDs, got %v", err)
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
		t.Fatalf("mismatched registration changed acceptance: %q, %v", after, err)
	}
	if _, err := acceptBuild(getenv, next, []ProtectedLedger{{Path: ledger, BackupFolder: acceptedFolder}}); err != nil {
		t.Fatal(err)
	}
	if err := checkBuildAccess(getenv, buildStamp{}, "", acceptedFolder); err == nil {
		t.Fatal("correctly registered backup folder was not protected")
	}
}

func TestMalformedAcceptanceRefusesAccessAndCannotBeOverwritten(t *testing.T) {
	t.Parallel()
	getenv := acceptanceEnvironment(t)
	path, err := acceptedBuildPath(getenv)
	if err != nil {
		t.Fatal(err)
	}
	ledger := filepath.Join(t.TempDir(), "fid")
	if err := checkBuildAccess(getenv, buildStamp{}, ledger, acceptedFolder); err != nil {
		t.Fatalf("first install with no acceptance refused: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, contents := range []string{
		"{}", "broken JSON",
		`{"current":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","ledgers":[],"backup_folders":[]}`,
		`{"current":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","current_digest":"invalid","ledgers":[],"backup_folders":[]}`,
		`{"current":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","current_digest":"` + firstAcceptedDigest + `","previous":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","ledgers":[],"backup_folders":[]}`,
		`{"current":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","current_digest":"` + firstAcceptedDigest + `","previous_digest":"` + nextAcceptedDigest + `","ledgers":[],"backup_folders":[]}`,
		`{"current":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","current_digest":"` + firstAcceptedDigest + `","ledgers":[]}`,
		`{"current":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","current_digest":"` + firstAcceptedDigest + `","ledgers":["/protected"],"backup_folders":["project-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"],"linked_locations":["relative"]}`,
		`{"current":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","current_digest":"` + firstAcceptedDigest + `","ledgers":[],"backup_folders":[],"linked_locations":["/unowned"]}`,
	} {
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		var refused *BuildAccessError
		if err := checkBuildAccess(getenv, buildStamp{}, ledger, ""); !errors.As(err, &refused) || refused.Reason != "accepted-build-unavailable" {
			t.Fatalf("malformed record %q did not refuse access: %v", contents, err)
		}
		if _, err := acceptBuild(getenv, buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}, []ProtectedLedger{{Path: ledger, BackupFolder: acceptedFolder}}); err == nil {
			t.Fatalf("installer silently replaced malformed acceptance %q", contents)
		}
		if after, err := os.ReadFile(path); err != nil || string(after) != contents {
			t.Fatalf("malformed acceptance changed: %q, %v", after, err)
		}
	}
}

func TestProtectedLedgerPathCannotBeBypassedThroughSymlink(t *testing.T) {
	t.Parallel()
	getenv := acceptanceEnvironment(t)
	root := t.TempDir()
	ledger := filepath.Join(root, "fid")
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	stamp := buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}
	if _, err := acceptBuild(getenv, stamp, []ProtectedLedger{{Path: filepath.Join(alias, "fid"), BackupFolder: acceptedFolder}}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{ledger, filepath.Join(alias, "fid")} {
		if err := checkBuildAccess(getenv, buildStamp{}, path, ""); err == nil {
			t.Fatalf("unaccepted build accessed %s", path)
		}
	}
	// A symlink in another directory must not bypass the registered path.
	if err := os.Mkdir(ledger, 0o700); err != nil {
		t.Fatal(err)
	}
	indirect := filepath.Join(t.TempDir(), "fid")
	if err := os.Symlink(ledger, indirect); err != nil {
		t.Fatal(err)
	}
	if err := checkBuildAccess(getenv, buildStamp{}, indirect, ""); err == nil {
		t.Fatal("a symlink to the protected ledger bypassed protection")
	}
	// A mistaken replacement with a symlink must not clear protection of
	// the recorded path either.
	if err := os.Remove(ledger); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.Symlink(other, ledger); err != nil {
		t.Fatal(err)
	}
	if err := checkBuildAccess(getenv, buildStamp{}, ledger, ""); err == nil {
		t.Fatal("replacing the protected path with a symlink cleared protection")
	}
}

func TestProtectedPathFromSymlinkedWorkingDirectory(t *testing.T) { //nolint:paralleltest // A relative path depends on the process's current directory and PWD.
	getenv := acceptanceEnvironment(t)
	ledger := filepath.Join(t.TempDir(), "fid")
	stamp := buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}
	if _, err := acceptBuild(getenv, stamp, []ProtectedLedger{{Path: ledger, BackupFolder: acceptedFolder}}); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(ledger, JournalDirName)
	if err := os.MkdirAll(journal, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "recent")
	if err := os.Symlink(journal, alias); err != nil {
		t.Fatal(err)
	}
	t.Chdir(alias)
	t.Setenv("PWD", alias)
	path := "../" + ConfigFileName
	var refused *BuildAccessError
	if err := checkBuildAccess(getenv, buildStamp{}, path, ""); !errors.As(err, &refused) || refused.Reason != "unaccepted-build" {
		t.Errorf("relative path into protected ledger was not refused: %v", err)
	}
	if resolved, err := ResolveFileParent(path); err != nil || resolved != filepath.Join(ledger, ConfigFileName) {
		t.Fatalf("resolved archive parent from linked cwd = %q, %v", resolved, err)
	}
}

func TestConcurrentInstallCannotReplaceLockedAcceptance(t *testing.T) {
	t.Parallel()
	getenv := acceptanceEnvironment(t)
	protection := []ProtectedLedger{{Path: filepath.Join(t.TempDir(), "fid"), BackupFolder: acceptedFolder}}
	if _, err := acceptBuild(getenv, buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}, protection); err != nil {
		t.Fatal(err)
	}
	path, err := acceptedBuildPath(getenv)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("acceptance file is not private: %v, %v", info, err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(path+".lock", os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer closeConfigFile(lock)
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if _, err := acceptBuild(getenv, buildStamp{revision: nextAcceptedCommit, modified: "false", digest: nextAcceptedDigest}, nil); err == nil {
		t.Fatal("concurrent install replaced a locked acceptance")
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
		t.Fatalf("concurrent install changed acceptance: %q, %v", after, err)
	}
}

func TestFirstInstallCanAcceptBuildWithoutProtectedProjects(t *testing.T) {
	t.Parallel()
	getenv := acceptanceEnvironment(t)
	first := buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}
	next := buildStamp{revision: nextAcceptedCommit, modified: "false", digest: nextAcceptedDigest}
	record, err := acceptBuild(getenv, first, nil)
	if err != nil || record.Current != firstAcceptedCommit || record.CurrentDigest != firstAcceptedDigest || record.Previous != "" || record.PreviousDigest != "" ||
		len(record.Ledgers) != 0 || len(record.BackupFolders) != 0 {
		t.Fatalf("first installation without projects: %+v, %v", record, err)
	}
	ledger := filepath.Join(t.TempDir(), "fid")
	if err := checkBuildAccess(getenv, buildStamp{}, ledger, acceptedFolder); err != nil {
		t.Fatalf("empty protection list refused unrelated ledger and backup: %v", err)
	}
	record, err = acceptBuild(getenv, next, []ProtectedLedger{{Path: ledger, BackupFolder: acceptedFolder}})
	if err != nil || record.Previous != firstAcceptedCommit || record.PreviousDigest != firstAcceptedDigest || !reflect.DeepEqual(record.Ledgers, []string{ledger}) {
		t.Fatalf("later installation adding protection: %+v, %v", record, err)
	}
	if err := checkBuildAccess(getenv, buildStamp{}, ledger, ""); err == nil {
		t.Fatal("adding a project failed to protect its ledger")
	}
}

func TestAcceptanceLockReleaseWithDuplicatedDescriptor(t *testing.T) {
	t.Parallel()
	getenv := acceptanceEnvironment(t)
	path, err := acceptedBuildPath(getenv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		closeConfigFile(lock)
		t.Fatal(err)
	}
	// Model a duplicate descriptor referring to the same open file
	// description, inherited between fork and exec.
	duplicate, err := unix.Dup(int(lock.Fd()))
	if err != nil {
		closeConfigFile(lock)
		t.Fatal(err)
	}
	unix.CloseOnExec(duplicate)
	defer func() { _ = unix.Close(duplicate) }()
	releaseAcceptanceLock(lock)
	if _, err := acceptBuild(getenv, buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}, nil); err != nil {
		t.Fatalf("released installation lock still held by duplicated descriptor: %v", err)
	}
}
