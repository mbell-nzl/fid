package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// After SIGKILL, a helper can still be exiting and holding files or locks.
// Allow a bounded period for the kernel to finish that cleanup, independent
// of the network deadline that may already have expired.
func waitForGitGroup(group int) error {
	const cleanupTimeout = 2 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		alive, err := gitGroupExecuting(ctx, group)
		if err != nil {
			return fmt.Errorf("observe git process group %d: %w", group, err)
		}
		if !alive {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("git process group %d still running after %s", group, cleanupTimeout)
		case <-ticker.C:
		}
	}
}

// A zombie cannot retain a lock, but may remain in the group until its
// reaper gets scheduled. Like the check guardian, look for live members
// instead of waiting for the entire process group to disappear.
func gitGroupExecuting(ctx context.Context, group int) (bool, error) {
	// The common case has no descendants left. Avoid a process-table scan.
	if err := syscall.Kill(-group, 0); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return false, nil
		}
		return false, err
	}
	want := strconv.Itoa(group)
	if runtime.GOOS != "linux" {
		command := exec.CommandContext(ctx, "ps", "-axo", "pgid=,stat=")
		command.WaitDelay = time.Second
		data, err := command.Output()
		if err != nil {
			return false, err
		}
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 2 && fields[0] == want && !strings.HasPrefix(fields[1], "Z") {
				return true, nil
			}
		}
		return false, nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		pgid, err := syscall.Getpgid(pid)
		if errors.Is(err, syscall.ESRCH) {
			continue
		}
		if err != nil {
			return false, err
		}
		if pgid != group {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if os.IsNotExist(err) || errors.Is(err, syscall.ESRCH) {
			continue // The process exited during the scan.
		}
		if err != nil {
			return false, err
		}
		// The command name can itself contain spaces and parentheses. State,
		// process group and thread count are fields 3, 5 and 20 of stat.
		text := string(data)
		index := strings.LastIndex(text, ") ")
		if index < 0 {
			return false, fmt.Errorf("invalid process stat for %s", entry.Name())
		}
		fields := strings.Fields(text[index+2:])
		if len(fields) < 18 {
			return false, fmt.Errorf("invalid process stat for %s", entry.Name())
		}
		if fields[2] == want {
			// A zombie thread-group leader may have live threads remaining.
			threads, err := strconv.Atoi(fields[17])
			if err != nil {
				return false, fmt.Errorf("read process %s thread count: %w", entry.Name(), err)
			}
			if (fields[0] != "Z" && fields[0] != "X") || threads > 1 {
				return true, nil
			}
		}
	}
	return false, nil
}
