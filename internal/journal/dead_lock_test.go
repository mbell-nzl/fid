package journal

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestWriteLockRefusesDeadOwnerWithRecovery(t *testing.T) {
	t.Parallel()
	root := gittest.NewNamedWorkspace(t, "owner's $(touch injected) `touch injected2` workspace")
	ledger := config.LedgerDir(root)
	mustMkdirAll(t, ledger)
	child := exec.Command(os.Args[0], "-test.run=^TestWriteLockAbandonedProcess$")
	child.Env = append(os.Environ(), "FID_TEST_ABANDON_LOCK="+ledger, "XDG_CONFIG_HOME="+t.TempDir())
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("abandon lock: %v: %s", err, output)
	}
	lockPath := filepath.Join(ledger, lockDirectoryName)
	before, err := os.ReadFile(filepath.Join(lockPath, lockMetadataFileName))
	if err != nil {
		t.Fatal(err)
	}
	owner, err := readLockMetadata(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	// The child exited without releasing its real lock. Refusal must neither
	// enter the writer nor change its evidence, even on repeated attempts.
	var guidance string
	for range 2 {
		err := withLockOptions(root, LockOwner{Command: "next writer"}, tryLockOptions(), func(*WriteLock) error {
			t.Fatal("entered writer under an abandoned lock")
			return nil
		})
		var unavailable *LockUnavailableError
		if !errors.As(err, &unavailable) {
			t.Fatalf("refusal = %v, want typed lock refusal", err)
		}
		guidance = unavailable.RecoveryGuidance
		for _, want := range []string{fmt.Sprintf("PID %d", child.ProcessState.Pid()), owner.Hostname, "fid done", owner.StartedAt.Format(time.RFC3339), "no longer exists", "Stop all fid processes", "rm -- ", "rmdir -- ", "fid maintenance check"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("refusal = %q, want %q", err, want)
			}
		}
		after, err := os.ReadFile(filepath.Join(lockPath, lockMetadataFileName))
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("refusal changed owner metadata: %s, %v", after, err)
		}
	}
	// Execute only the recovery command printed for this isolated repository.
	// Its path includes shell syntax which must remain literal.
	_, command, ok := strings.Cut(guidance, "before running: ")
	if !ok {
		t.Fatalf("missing recovery command: %s", guidance)
	}
	command, _, ok = strings.Cut(command, ". Then run")
	if !ok {
		t.Fatalf("missing recovery verification: %s", guidance)
	}
	recovery := exec.Command("sh", "-c", command)
	recovery.Dir = root
	recovery.Env = append(os.Environ(), "XDG_CONFIG_HOME="+t.TempDir())
	if output, err := recovery.CombinedOutput(); err != nil {
		t.Fatalf("recovery command: %v: %s", err, output)
	}
	for _, name := range []string{"injected", "injected2"} {
		if _, err := os.Stat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("shell metacharacters executed: %s: %v", name, err)
		}
	}
	acquired := false
	if err := WithLock(root, LockOwner{Command: "after recovery"}, func(*WriteLock) error {
		acquired = true
		return nil
	}); err != nil || !acquired {
		t.Fatalf("writer after recovery: acquired=%t, err=%v", acquired, err)
	}
}

func TestWriteLockAbandonedProcess(t *testing.T) {
	t.Parallel()
	ledger := os.Getenv("FID_TEST_ABANDON_LOCK")
	if ledger == "" {
		return
	}
	if _, err := acquireLedgerLock(ledger, LockOwner{Command: "fid done"}, defaultLockOptions()); err != nil {
		t.Fatal(err)
	}
	os.Exit(0) // Simulate process death without releasing the directory lock.
}

func TestWriteLockDoesNotDiagnoseUnconfirmedDeadOwners(t *testing.T) {
	t.Parallel()
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, payload string
	}{
		{"live", fmt.Sprintf(`{"pid":%d,"hostname":%q}`, os.Getpid(), hostname)},
		{"foreign", fmt.Sprintf(`{"pid":2147483647,"hostname":%q}`, hostname+"-other")},
		{"zero PID", fmt.Sprintf(`{"pid":0,"hostname":%q}`, hostname)},
		{"negative PID", fmt.Sprintf(`{"pid":-1,"hostname":%q}`, hostname)},
		{"missing hostname", `{"pid":2147483647}`},
		{"malformed", `{"pid":`},
		{"absent", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ledger := t.TempDir()
			path := filepath.Join(ledger, lockDirectoryName)
			mustMkdirAll(t, path)
			if tc.payload != "" {
				if err := os.WriteFile(filepath.Join(path, lockMetadataFileName), []byte(tc.payload), 0600); err != nil {
					t.Fatal(err)
				}
			}
			err := withLedgerLockOptions(ledger, LockOwner{}, tryLockOptions(), func(*WriteLock) error {
				t.Fatal("entered writer under an existing lock")
				return nil
			})
			if want := fmt.Sprintf("write lock unavailable at %q", path); err == nil || err.Error() != want {
				t.Fatalf("refusal = %v, want %s", err, want)
			}
			if tc.payload != "" {
				after, err := os.ReadFile(filepath.Join(path, lockMetadataFileName))
				if err != nil || string(after) != tc.payload {
					t.Fatalf("refusal changed metadata: %s, %v", after, err)
				}
			}
		})
	}
}
