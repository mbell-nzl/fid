// Package checkslots limits concurrent check processes per shared ledger.
// These transient flock files live beside the ledger, never in its journal.
package checkslots

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
	"golang.org/x/sys/unix"
)

type Info struct {
	TaskID   string `json:"task_id"`
	Check    string `json:"check"`
	Worktree string `json:"worktree"`
	Since    string `json:"since"`
}
type Waiting struct {
	Info
	Holders []Info `json:"holders"`
}

// Slot owns one flock and the metadata published while it is held.
type Slot struct {
	file *os.File
	info Info
}

func (slot *Slot) Release() { _ = slot.file.Close() }

// File is inherited by the check's guardian so the slot stays held until the
// process group has stopped, even if the invoking fid process is killed.
func (slot *Slot) File() *os.File { return slot.file }

// SetCheck follows a policy refresh during admission without changing the
// slot's acquisition time or releasing its lock.
func (slot *Slot) SetCheck(name string) error {
	if slot.info.Check == name {
		return nil
	}
	slot.info.Check = name
	return writeInfo(slot.file, slot.info)
}

func directory(root string) string {
	return filepath.Join(filepath.Dir(config.LedgerDir(root)), "fid-operations", "check-slots")
}

// Acquire takes a slot before the caller records its start. No journal lock
// may be held here. Each open descriptor owns its flock until Close or death.
func Acquire(ctx context.Context, root string, info Info, notify func(string) error) (*Slot, error) {
	return acquire(ctx, root, info, notify, tryLock)
}

func tryLock(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}

// The lock function lets tests pause acquisition while a status probe owns
// the newly created waiter file's lock.
func acquire(ctx context.Context, root string, info Info, notify func(string) error, lock func(*os.File) error) (*Slot, error) {
	path, err := config.UserConfigPath()
	if err != nil {
		return nil, err
	}
	settings, err := config.ReadUserConfig(path)
	if err != nil {
		return nil, err
	}
	dir := directory(root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create check slots: %w", err)
	}
	var waiter *os.File
	published := false
	defer func() {
		if waiter != nil {
			_ = waiter.Close()
			_ = os.Remove(waiter.Name())
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for slot := int64(0); slot < settings.MaxParallelChecks; slot++ {
			file, err := os.OpenFile(filepath.Join(dir, fmt.Sprintf("slot-%d.lock", slot)), os.O_CREATE|os.O_RDWR, 0o600)
			if err != nil {
				return nil, fmt.Errorf("open check slot: %w", err)
			}
			err = lock(file)
			if err == nil {
				info.Since = time.Now().UTC().Format(time.RFC3339Nano)
				if err := writeInfo(file, info); err != nil {
					_ = file.Close()
					return nil, err
				}
				return &Slot{file: file, info: info}, nil
			}
			_ = file.Close()
			if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EINTR) {
				return nil, fmt.Errorf("take check slot: %w", err)
			}
		}
		if waiter == nil {
			info.Since = time.Now().UTC().Format(time.RFC3339Nano)
			waiter, err = os.CreateTemp(dir, "wait-*")
			if err != nil {
				return nil, err
			}
		}
		if !published {
			// Status may briefly own the probe lock after waiter creation.
			// Retry contention through the same cancellable wait as slots.
			err := lock(waiter)
			if err == nil {
				if err := writeInfo(waiter, info); err != nil {
					return nil, err
				}
				holders, err := readInfos(dir, "slot-*.lock")
				if err != nil {
					return nil, err
				}
				if notify != nil {
					if err := notify(Describe(Waiting{Info: info, Holders: holders})); err != nil {
						return nil, err
					}
				}
				published = true
			} else if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EINTR) {
				return nil, fmt.Errorf("take check waiter: %w", err)
			}
		}
		timer := time.NewTimer(20 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
func writeInfo(file *os.File, info Info) error {
	data, err := json.Marshal(info)
	if err != nil {
		return err
	}
	if err := file.Truncate(0); err != nil {
		return err
	}
	if _, err := file.WriteAt(data, 0); err != nil {
		return fmt.Errorf("write check slot owner: %w", err)
	}
	return nil
}

// Read ignores unlocked files: metadata left by a dead process is not live work.
func Read(root string) ([]Waiting, error) {
	dir := directory(root)
	waiters, err := readInfos(dir, "wait-*")
	if err != nil {
		return nil, err
	}
	holders, err := readInfos(dir, "slot-*.lock")
	if err != nil {
		return nil, err
	}
	result := []Waiting{}
	for _, info := range waiters {
		result = append(result, Waiting{Info: info, Holders: holders})
	}
	return result, nil
}
func readInfos(dir, pattern string) ([]Info, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []Info{}, nil
	}
	if err != nil {
		return nil, err
	}
	result := []Info{}
	for _, entry := range entries {
		matched, err := filepath.Match(pattern, entry.Name())
		if err != nil {
			return nil, err
		}
		if !matched {
			continue
		}
		info, live, err := readInfo(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		if live {
			result = append(result, info)
		}
	}
	return result, nil
}
func readInfo(path string) (Info, bool, error) {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return Info{}, false, nil
	}
	if err != nil {
		return Info{}, false, err
	}
	defer func() { _ = file.Close() }()
	err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if err == nil {
		return Info{}, false, nil
	}
	if !errors.Is(err, unix.EWOULDBLOCK) {
		return Info{}, false, err
	}
	var info Info
	// A holder may still be publishing its metadata; status takes another
	// snapshot next time instead of treating a partial write as a ledger error.
	if err := json.NewDecoder(file).Decode(&info); err != nil {
		return Info{}, false, nil
	}
	return info, true, nil
}
func Describe(wait Waiting) string {
	message := fmt.Sprintf("%s check %s in %s waiting for a check slot", wait.TaskID, wait.Check, wait.Worktree)
	for _, holder := range wait.Holders {
		message += fmt.Sprintf("; held by %s check %s in %s since %s", holder.TaskID, holder.Check, holder.Worktree, holder.Since)
	}
	return message
}
