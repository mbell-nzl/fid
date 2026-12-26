package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestUnacceptedBuildChecksMembersBehindDirectoryLink(t *testing.T) {
	t.Parallel()
	getenv := acceptanceEnvironment(t)
	ledger := filepath.Join(t.TempDir(), "fid")
	stamp := buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}
	if _, err := acceptBuild(getenv, stamp, []ProtectedLedger{{Path: ledger, BackupFolder: acceptedFolder}}); err != nil {
		t.Fatal(err)
	}
	sharedJournal := filepath.Join(ledger, JournalDirName)
	if err := os.MkdirAll(sharedJournal, 0o700); err != nil {
		t.Fatal(err)
	}
	copied, independentJournal := t.TempDir(), t.TempDir()
	if err := os.Symlink(independentJournal, filepath.Join(copied, JournalDirName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(independentJournal, filepath.Join(independentJournal, "self")); err != nil {
		t.Fatal(err)
	}
	member := filepath.Join(independentJournal, "2026-12-25.jsonl")
	// A dangling file link would create a protected journal member on append.
	if err := os.Symlink(filepath.Join(sharedJournal, filepath.Base(member)), member); err != nil {
		t.Fatal(err)
	}
	var refused *BuildAccessError
	if err := CheckLedgerAccess(getenv, copied); !errors.As(err, &refused) || refused.Reason != "unaccepted-build" {
		t.Fatalf("expected refusal for linked journal member, got %v", err)
	}
	if err := os.Remove(member); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(member, []byte("independent"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckLedgerAccess(getenv, copied); err != nil {
		t.Fatalf("independent linked journal refused: %v", err)
	}
}

func TestUnacceptedBuildChecksResolvedProtectedMembers(t *testing.T) {
	t.Parallel()
	getenv := acceptanceEnvironment(t)
	ledger := filepath.Join(t.TempDir(), "fid")
	stamp := buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}
	if _, err := acceptBuild(getenv, stamp, []ProtectedLedger{{Path: ledger, BackupFolder: acceptedFolder}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(ledger, 0o700); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	journal := filepath.Join(external, "journal")
	if err := os.Mkdir(journal, 0o700); err != nil {
		t.Fatal(err)
	}
	member := filepath.Join(journal, "2026-12-25.jsonl")
	projection := filepath.Join(external, "projection")
	for _, path := range []string{member, projection} {
		if err := os.WriteFile(path, []byte("protected"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	missing := filepath.Join(external, "pending-wal")
	futureLedger := filepath.Join(t.TempDir(), "fid")
	for name, target := range map[string]string{
		JournalDirName: journal, DatabaseFileName: projection, DatabaseFileName + "-wal": missing,
		"future-member": filepath.Join(futureLedger, JournalDirName),
	} {
		if err := os.Symlink(target, filepath.Join(ledger, name)); err != nil {
			t.Fatal(err)
		}
	}
	nested := t.TempDir()
	if err := os.Symlink(nested, filepath.Join(journal, "nested")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(journal, filepath.Join(nested, "back")); err != nil {
		t.Fatal(err)
	}
	// A hard link to a member reached through a protected directory link
	// has a different path but is still the same file.
	alias := filepath.Join(t.TempDir(), "hardlink")
	if err := os.Link(member, alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		journal, member, projection, missing, alias, filepath.Join(nested, "future-member"), futureLedger,
		projection + "-journal", projection + "-wal", projection + "-shm",
	} {
		var refused *BuildAccessError
		if err := checkBuildAccess(getenv, buildStamp{}, path, ""); !errors.As(err, &refused) || refused.Reason != "unaccepted-build" {
			t.Errorf("expected refusal for protected target %q, got %v", path, err)
		}
		if err := checkBuildAccess(getenv, stamp, path, ""); err != nil {
			t.Errorf("accepted build refused for %q: %v", path, err)
		}
	}
	var refused *BuildAccessError
	if err := CheckLedgerAccess(getenv, futureLedger); !errors.As(err, &refused) || refused.Reason != "unaccepted-build" {
		t.Errorf("creating a ledger containing a missing protected target was not refused: %v", err)
	}
	if err := checkBuildAccess(getenv, buildStamp{}, filepath.Join(external, "independent"), ""); err != nil {
		t.Errorf("independent sibling refused: %v", err)
	}
}

func TestAcceptBuildRetainsLinkedLocationsWhenLedgerIsAbsent(t *testing.T) {
	t.Parallel()
	getenv := acceptanceEnvironment(t)
	ledger := filepath.Join(t.TempDir(), "fid")
	if _, err := WriteLedgerFiles(ledger, ProjectConfig{ProjectID: acceptedFolder, IssuePrefix: "FID", ArtifactRoot: "artifacts"}); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	journal := filepath.Join(external, JournalDirName)
	if err := os.Rename(filepath.Join(ledger, JournalDirName), journal); err != nil {
		t.Fatal(err)
	}
	projection := filepath.Join(external, DatabaseFileName)
	if err := os.WriteFile(projection, []byte("protected projection"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{JournalDirName: journal, DatabaseFileName: projection} {
		if err := os.Symlink(target, filepath.Join(ledger, name)); err != nil {
			t.Fatal(err)
		}
	}
	first := buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}
	if _, err := acceptBuild(getenv, first, []ProtectedLedger{{Path: ledger, BackupFolder: acceptedFolder}}); err != nil {
		t.Fatal(err)
	}
	// Registration must keep the external locations when the registered
	// directory cannot be scanned, including absent SQLite sidecars.
	if err := os.Rename(ledger, ledger+"-offline"); err != nil {
		t.Fatal(err)
	}
	next := buildStamp{revision: nextAcceptedCommit, modified: "false", digest: nextAcceptedDigest}
	if _, err := acceptBuild(getenv, next, nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{journal, projection, projection + "-journal", projection + "-wal", projection + "-shm"} {
		var refused *BuildAccessError
		if err := checkBuildAccess(getenv, buildStamp{}, path, ""); !errors.As(err, &refused) || refused.Reason != "unaccepted-build" {
			t.Errorf("expected retained protection for %q, got %v", path, err)
		}
		if err := checkBuildAccess(getenv, first, path, ""); err != nil {
			t.Errorf("previous accepted build refused for %q: %v", path, err)
		}
	}
	if err := CheckLedgerAccess(getenv, t.TempDir()); err != nil {
		t.Fatalf("independent directory refused: %v", err)
	}
}

func TestAcceptBuildRefusesIncompleteLinkedLocationRegistration(t *testing.T) {
	t.Parallel()
	getenv := acceptanceEnvironment(t)
	first := buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}
	if _, err := acceptBuild(getenv, first, nil); err != nil {
		t.Fatal(err)
	}
	settings, err := acceptedBuildPath(getenv)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	ledger := filepath.Join(t.TempDir(), "fid")
	if _, err := WriteLedgerFiles(ledger, ProjectConfig{ProjectID: acceptedFolder, IssuePrefix: "FID", ArtifactRoot: "artifacts"}); err != nil {
		t.Fatal(err)
	}
	loop := filepath.Join(ledger, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	next := buildStamp{revision: nextAcceptedCommit, modified: "false", digest: nextAcceptedDigest}
	if _, err := acceptBuild(getenv, next, []ProtectedLedger{{Path: ledger, BackupFolder: acceptedFolder}}); err == nil {
		t.Fatal("accepted a new protected ledger without resolving its linked locations")
	}
	if after, err := os.ReadFile(settings); err != nil || string(after) != string(before) {
		t.Fatalf("incomplete registration replaced the record: %q, %v", after, err)
	}
}

func TestUnacceptedBuildRefusesUncertainLinkedMembersWhenLedgerUnreadable(t *testing.T) {
	t.Parallel()
	getenv := acceptanceEnvironment(t)
	ledger := filepath.Join(t.TempDir(), "fid")
	if _, err := WriteLedgerFiles(ledger, ProjectConfig{ProjectID: acceptedFolder, IssuePrefix: "FID", ArtifactRoot: "artifacts"}); err != nil {
		t.Fatal(err)
	}
	stamp := buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}
	if _, err := acceptBuild(getenv, stamp, []ProtectedLedger{{Path: ledger, BackupFolder: acceptedFolder}}); err != nil {
		t.Fatal(err)
	}
	// This link was introduced after registration. Its identity cannot be
	// established when the protected ledger directory cannot be inspected.
	external := t.TempDir()
	if err := os.Symlink(external, filepath.Join(ledger, "new-link")); err != nil {
		t.Fatal(err)
	}
	copied := t.TempDir()
	alias := filepath.Join(copied, JournalDirName)
	if err := os.Symlink(external, alias); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(external, "member")
	if err := os.WriteFile(file, []byte("protected"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ledger, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(ledger, 0o700); err != nil {
			t.Error(err)
		}
	})
	if _, err := os.ReadDir(ledger); !errors.Is(err, os.ErrPermission) {
		if err == nil {
			t.Skip("runner can read directories with no permissions")
		}
		t.Fatal(err)
	}
	var refused *BuildAccessError
	if err := CheckLedgerAccess(getenv, copied); !errors.As(err, &refused) || refused.Reason != "accepted-build-unavailable" {
		t.Errorf("expected refusal for uncertain linked member, got %v", err)
	}
	if err := checkBuildAccess(getenv, buildStamp{}, filepath.Join(alias, "member"), ""); !errors.As(err, &refused) || refused.Reason != "accepted-build-unavailable" {
		t.Errorf("expected refusal for uncertain parent link in file input, got %v", err)
	}
	if err := CheckLedgerAccess(getenv, t.TempDir()); err != nil {
		t.Errorf("independent directory refused: %v", err)
	}
}

func TestUnacceptedBuildAllowsIndependentFilesWhenProtectedLinkCannotResolve(t *testing.T) {
	t.Parallel()
	getenv := acceptanceEnvironment(t)
	ledger := filepath.Join(t.TempDir(), "fid")
	if _, err := WriteLedgerFiles(ledger, ProjectConfig{ProjectID: acceptedFolder, IssuePrefix: "FID", ArtifactRoot: "artifacts"}); err != nil {
		t.Fatal(err)
	}
	stamp := buildStamp{revision: firstAcceptedCommit, modified: "false", digest: firstAcceptedDigest}
	if _, err := acceptBuild(getenv, stamp, []ProtectedLedger{{Path: ledger, BackupFolder: acceptedFolder}}); err != nil {
		t.Fatal(err)
	}
	// An accidental link loop in one registered project should not make
	// an independent project's regular files inaccessible.
	loop := filepath.Join(ledger, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	independent := t.TempDir()
	member := filepath.Join(independent, "member")
	if err := os.WriteFile(member, []byte("independent"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckLedgerAccess(getenv, independent); err != nil {
		t.Errorf("independent directory refused: %v", err)
	}
	// With more than one directory entry, the file could be shared with
	// a protected location whose metadata could not be checked.
	if err := os.Link(member, filepath.Join(t.TempDir(), "hardlink")); err != nil {
		t.Fatal(err)
	}
	var refused *BuildAccessError
	if err := CheckLedgerAccess(getenv, independent); !errors.As(err, &refused) || refused.Reason != "accepted-build-unavailable" {
		t.Errorf("expected refusal for uncertain hard link, got %v", err)
	}
}
