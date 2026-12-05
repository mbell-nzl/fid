package checkrun

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"github.com/mbell-nzl/fid/internal/checkrun/checkslots"
)

const guardMarker = "__fid_check_guardian_v1"

type processGuardian struct {
	command *exec.Cmd
	life    *os.File
}

// The guardian runs outside the check's process group and shares the slot's
// open file description. EOF means the caller finished or died. It then kills
// the check group and retains the slot until no member can execute. The check
// itself need not preserve any private descriptors through its tools.
func guardProcess(group int, slot *checkslots.Slot, env []string) (*processGuardian, error) {
	if slot == nil {
		return nil, nil
	}
	launcher, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locate check guardian: %w", err)
	}
	lifeReader, lifeWriter, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("create check guardian pipe: %w", err)
	}
	defer func() { _ = lifeReader.Close() }()
	readyReader, readyWriter, err := os.Pipe()
	if err != nil {
		_ = lifeWriter.Close()
		return nil, fmt.Errorf("create check guardian readiness pipe: %w", err)
	}
	defer func() { _ = readyReader.Close(); _ = readyWriter.Close() }()
	command := exec.Command(launcher, guardMarker, strconv.Itoa(group))
	command.Env = env
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.ExtraFiles = []*os.File{lifeReader, slot.File(), readyWriter}
	if err := command.Start(); err != nil {
		_ = lifeWriter.Close()
		return nil, fmt.Errorf("start check guardian: %w", err)
	}
	guardian := &processGuardian{command: command, life: lifeWriter}
	_ = readyWriter.Close()
	var ready [1]byte
	if _, err := io.ReadFull(readyReader, ready[:]); err != nil || ready[0] != 1 {
		_ = guardian.close()
		return nil, fmt.Errorf("check guardian did not become ready")
	}
	return guardian, nil
}

func (guardian *processGuardian) close() error {
	if guardian == nil || guardian.life == nil {
		return nil
	}
	_ = guardian.life.Close()
	guardian.life = nil
	if err := guardian.command.Wait(); err != nil {
		return fmt.Errorf("wait for check guardian: %w", err)
	}
	return nil
}

func runGuardian() (bool, error) {
	for fd, kind := range map[int]uint32{3: syscall.S_IFIFO, 4: syscall.S_IFREG, 5: syscall.S_IFIFO} {
		var stat syscall.Stat_t
		if err := syscall.Fstat(fd, &stat); err != nil || uint32(stat.Mode)&syscall.S_IFMT != kind {
			return false, nil
		}
	}
	group, err := strconv.Atoi(os.Args[2])
	if err != nil || group <= 1 {
		return true, fmt.Errorf("invalid check guardian process group")
	}
	life, slot, ready := os.NewFile(3, "check-life"), os.NewFile(4, "check-slot"), os.NewFile(5, "check-ready")
	defer func() { _ = life.Close(); _ = slot.Close(); _ = ready.Close() }()
	if _, err := ready.Write([]byte{1}); err != nil {
		return true, err
	}
	_ = ready.Close()
	_, _ = io.Copy(io.Discard, life)
	for {
		_ = syscall.Kill(-group, syscall.SIGKILL)
		alive, err := groupExecuting(group)
		if err != nil {
			// An observation failure must not let another check overlap. Retry
			// while retaining the lock; no journal writer is held here.
			time.Sleep(20 * time.Millisecond)
			continue
		}
		if !alive {
			return true, nil
		}
		time.Sleep(time.Millisecond)
	}
}
