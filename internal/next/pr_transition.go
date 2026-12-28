package next

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/operationlock"
	"golang.org/x/sys/unix"
)

// prTransition coordinates an Assured return with the loop's PR ready action.
// It is independent of the journal lock and lasts through the claim write.
type prTransition struct {
	root string
	file *os.File
}

func (p *prTransition) acquire() error {
	if p.file != nil {
		return nil
	}
	dir := filepath.Join(filepath.Dir(config.LedgerDir(p.root)), "fid-loop")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create PR transition lock directory: %w", err)
	}
	file, err := openPRTransition(filepath.Join(dir, "pr-transition.lock"))
	if err != nil {
		return fmt.Errorf("open PR transition lock: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := operationlock.Wait(ctx, file); err != nil {
		_ = file.Close()
		return fmt.Errorf("acquire PR transition lock: %w", err)
	}
	p.file = file
	return nil
}

func (p *prTransition) close() {
	if p.file != nil {
		// Closing only this descriptor preserves the parent's lock when the
		// loop passed us its open file description through exec.
		_ = p.file.Close()
	}
}

func openPRTransition(path string) (*os.File, error) {
	value, inherited := os.LookupEnv("FID_PR_TRANSITION_FD")
	if !inherited {
		return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	}
	fd, err := strconv.Atoi(value)
	if err != nil || fd < 3 {
		return nil, fmt.Errorf("invalid inherited PR transition descriptor")
	}
	// Check that this is the same lock file a direct claimant would open
	// before taking ownership of the descriptor. acquire still flocks it.
	var actual, expected unix.Stat_t
	if unix.Fstat(fd, &actual) != nil || unix.Stat(path, &expected) != nil ||
		actual.Mode&unix.S_IFMT != unix.S_IFREG || actual.Dev != expected.Dev || actual.Ino != expected.Ino {
		return nil, fmt.Errorf("inherited PR transition descriptor does not name the repository lock")
	}
	// Do not pass the descriptor on to Git or GitHub helpers.
	unix.CloseOnExec(fd)
	return os.NewFile(uintptr(fd), path), nil
}
