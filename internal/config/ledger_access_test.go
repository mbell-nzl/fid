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
