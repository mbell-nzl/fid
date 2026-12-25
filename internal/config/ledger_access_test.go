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
	stamp := buildStamp{revision: firstAcceptedCommit, modified: "false"}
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
	stamp := buildStamp{revision: firstAcceptedCommit, modified: "false"}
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
