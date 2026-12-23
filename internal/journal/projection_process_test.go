package journal

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/mbell-nzl/fid/internal/config"
	fiddb "github.com/mbell-nzl/fid/internal/db"
)

func TestProjectionNoticesAnotherProcessBeforeAndDuringLockWait(t *testing.T) {
	t.Parallel()
	root, conn := newIdempotencyWorkspace(t)
	migrations := testProjectMigrationsFS(t)
	ledger := config.LedgerDir(root)
	err := WithLock(root, LockOwner{Command: "initial writer"}, func(lock *WriteLock) error {
		_, err := CommitEvent(lock, conn, scaleIssueCreatedEvent(1, 1, 1))
		return err
	})
	closeProjectDB(t, conn)
	if err != nil {
		t.Fatal(err)
	}
	read := func() (EnsureProjectionResult, error) {
		return EnsureProjectionFresh(root, migrations)
	}
	if result, err := read(); err != nil || result.Decision != fiddb.ProjectionFresh {
		t.Fatalf("initial read = %+v, %v, want fresh", result, err)
	}
	assertProcessCheckpoint(t, ledger, "EVT-20260607-000001")

	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestProjectionWriterProcess$")
	child.Env = append(os.Environ(), "FID_TEST_PROJECTION_WRITER_ROOT="+root, "XDG_CONFIG_HOME="+t.TempDir())
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	})
	lines := bufio.NewScanner(output)
	expectProcessLine(t, lines, "appended")
	if result, err := read(); err != nil || result.Decision != fiddb.ProjectionCatchUp || result.ReplayStats.EventsReplayed != 1 {
		t.Fatalf("read after another process appended = %+v, %v, want catch-up with one replayed event", result, err)
	}
	assertProcessCheckpoint(t, ledger, "EVT-20260607-000002")

	if _, err := input.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	expectProcessLine(t, lines, "pending")
	synctest.Test(t, func(t *testing.T) {
		finished := make(chan error, 1)
		go func() {
			result, err := read()
			if err == nil && (result.Decision != fiddb.ProjectionFresh || result.ReplayStats.EventsReplayed != 0) {
				err = fmt.Errorf("read after lock wait = %+v, want fresh without replaying", result)
			}
			finished <- err
		}()
		// The reader must reach the lock retry before the writer replaces
		// the projection and releases the lock.
		synctest.Wait()
		select {
		case err := <-finished:
			t.Errorf("read finished before lock release: %v", err)
		default:
		}
		if err := input.Close(); err != nil {
			t.Error(err)
		}
		expectProcessLine(t, lines, "committed after wait")
		if !t.Failed() {
			if err := <-finished; err != nil {
				t.Error(err)
			}
		}
	})
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	assertProcessCheckpoint(t, ledger, "EVT-20260607-000004")
}

func expectProcessLine(t *testing.T, lines *bufio.Scanner, want string) {
	t.Helper()
	if !lines.Scan() || lines.Text() != want {
		t.Fatalf("writer output = %q, want %q, scanner error = %v", lines.Text(), want, lines.Err())
	}
}

func assertProcessCheckpoint(t *testing.T, ledger, want string) {
	t.Helper()
	conn := openReplayDB(t, filepath.Join(ledger, "fid.sqlite"))
	defer closeProjectDB(t, conn)
	meta, exists, err := fiddb.ReadProjectionMeta(conn)
	if err != nil || !exists || meta.LastEventID != want {
		t.Fatalf("checkpoint Event ID = %q, want %q, exists=%t, err=%v", meta.LastEventID, want, exists, err)
	}
}

func TestProjectionWriterProcess(t *testing.T) {
	t.Parallel()
	root := os.Getenv("FID_TEST_PROJECTION_WRITER_ROOT")
	if root == "" {
		return
	}
	migrations := testProjectMigrationsFS(t)
	err := WithLock(root, LockOwner{Command: "subprocess writer"}, func(lock *WriteLock) error {
		// Commit to the journal and leave it to the reader to catch up.
		_, err := AppendEvent(lock, scaleIssueCreatedEvent(2, 2, 1))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("appended")
	var signal [1]byte
	if _, err := io.ReadFull(os.Stdin, signal[:]); err != nil {
		t.Fatal(err)
	}
	err = WithLock(root, LockOwner{Command: "subprocess writer"}, func(lock *WriteLock) error {
		if _, err := AppendEvent(lock, scaleIssueCreatedEvent(3, 3, 1)); err != nil {
			return err
		}
		fmt.Println("pending")
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			return err
		}
		if _, err := rebuildWorkspaceLocked(lock, migrations); err != nil {
			return err
		}
		return commitProcessIssue(t, lock, 4)
	})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("committed after wait")
}

func commitProcessIssue(t *testing.T, lock *WriteLock, sequence int) error {
	t.Helper()
	conn := openReplayDB(t, filepath.Join(lock.ledgerDir, "fid.sqlite"))
	defer closeProjectDB(t, conn)
	_, err := CommitEvent(lock, conn, scaleIssueCreatedEvent(sequence, sequence, 1))
	return err
}
