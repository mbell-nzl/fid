package checkslots

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/gittest"
	"golang.org/x/sys/unix"
)

func TestMain(m *testing.M) {
	os.Exit(gittest.Main(m))
}

func TestAcquireWaiterProbeContention(t *testing.T) { //nolint:paralleltest // t.Setenv isolates user config.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, cancelWait := range []bool{false, true} {
		name := "probe releases"
		if cancelWait {
			name = "cancel while probe holds lock"
		}
		t.Run(name, func(t *testing.T) {
			root := gittest.NewWorkspace(t)
			holder, err := Acquire(t.Context(), root, Info{TaskID: "holder", Check: "test", Worktree: root}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Release()
			probeWaiter(t, root, holder, cancelWait)
		})
	}
}

func probeWaiter(t *testing.T, root string, holder *Slot, cancelWait bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	contended := make(chan *os.File, 1)
	probed := false
	lock := func(file *os.File) error {
		if probed || !strings.HasPrefix(filepath.Base(file.Name()), "wait-") {
			return tryLock(file)
		}
		probed = true
		// Keep the same exclusive probe lock that readInfo takes when it
		// finds an unlocked file, until the test releases it or cancels.
		probe, err := os.OpenFile(file.Name(), os.O_RDWR, 0)
		if err != nil {
			return err
		}
		if err := tryLock(probe); err != nil {
			_ = probe.Close()
			return err
		}
		err = tryLock(file)
		if !errors.Is(err, unix.EWOULDBLOCK) {
			t.Errorf("status probe did not block waiter lock: %v", err)
		}
		contended <- probe
		return err
	}
	type result struct {
		slot *Slot
		err  error
	}
	finished := make(chan result, 1)
	notified := make(chan string, 1)
	go func() {
		slot, err := acquire(ctx, root, Info{TaskID: "waiter", Check: "test", Worktree: root}, func(message string) error {
			notified <- message
			return nil
		}, lock)
		finished <- result{slot, err}
	}()
	var probe *os.File
	select {
	case probe = <-contended:
		defer func() { _ = probe.Close() }()
	case <-ctx.Done():
		t.Fatal("acquisition never contended with the status probe")
	}
	if cancelWait {
		cancel()
	} else {
		if err := probe.Close(); err != nil {
			t.Fatal(err)
		}
		select {
		case message := <-notified:
			if !strings.Contains(message, "held by holder check test") {
				t.Fatalf("wait notification omitted holder: %s", message)
			}
		case got := <-finished:
			t.Fatalf("acquisition refused instead of waiting: %v", got.err)
		case <-ctx.Done():
			t.Fatal("waiter never published after the probe released")
		}
		waiting, err := Read(root)
		if err != nil || len(waiting) != 1 || waiting[0].TaskID != "waiter" || len(waiting[0].Holders) != 1 || waiting[0].Holders[0].TaskID != "holder" {
			t.Fatalf("waiting status: %+v, %v", waiting, err)
		}
		holder.Release()
	}
	select {
	case got := <-finished:
		if cancelWait {
			if got.slot != nil || !errors.Is(got.err, context.Canceled) {
				t.Fatalf("canceled wait: slot=%v, err=%v", got.slot, got.err)
			}
		} else {
			if got.err != nil || got.slot == nil {
				t.Fatalf("acquisition after holder released: %v", got.err)
			}
			got.slot.Release()
		}
	case <-time.After(time.Second):
		t.Fatal("acquisition did not finish after release or cancellation")
	}
	entries, err := filepath.Glob(filepath.Join(directory(root), "wait-*"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("waiter files left after acquisition: %v, %v", entries, err)
	}
}
