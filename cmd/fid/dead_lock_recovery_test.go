package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode"

	"github.com/mbell-nzl/fid/internal/config"
	"github.com/mbell-nzl/fid/internal/journal"
)

func TestDeadWriteLockRenderedRecoveryTargetsOnlyAbandonedLock(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, path, lookalike string
	}{
		{"tab", "workspace\tname", `workspace\tname`},
		{"newline", "workspace\nname", `workspace\nname`},
		{"carriage return", "workspace\rname", `workspace\rname`},
		{"escape", "workspace\x1b[31mname", `workspace\u001b[31mname`},
		{"delete", "workspace\x7fname", `workspace\u007fname`},
		{"Unicode control", "workspace\u0085name", `workspace\u0085name`},
		{"shell syntax", "owner's $(touch injected) `touch injected2`\tliteral\\n", `owner's $(touch injected) ` + "`touch injected2`" + `\tliteral\n`},
		{"invalid UTF-8", "workspace\xffname", "workspace\ufffdname"},
	} {
		for _, jsonMode := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/JSON %t", tc.name, jsonMode), func(t *testing.T) {
				t.Parallel()
				parent := t.TempDir()
				root, other := filepath.Join(parent, tc.path), filepath.Join(parent, tc.lookalike)
				for _, path := range []string{root, other} {
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
					clonePristineWorkspaceInto(t, path)
				}
				before := journalVerifyDigests(t, config.LedgerDir(root))
				otherBefore := journalVerifyDigests(t, config.LedgerDir(other))
				command := renderedDeadLockRecovery(t, root, jsonMode)
				if err := journal.WithLock(other, journal.LockOwner{Command: "live writer in lookalike ledger"}, func(*journal.WriteLock) error {
					assertDeadLockRecoveryTarget(t, root, other, command)
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(before, journalVerifyDigests(t, config.LedgerDir(root))) ||
					!reflect.DeepEqual(otherBefore, journalVerifyDigests(t, config.LedgerDir(other))) {
					t.Fatal("recovery changed journal or projection files")
				}
			})
		}
	}
}

func renderedDeadLockRecovery(t *testing.T, root string, jsonMode bool) string {
	t.Helper()
	lockPath := filepath.Join(config.LedgerDir(root), "write.lock")
	if err := os.Mkdir(lockPath, 0700); err != nil {
		t.Fatal(err)
	}
	child := exec.Command("sh", "-c", "exit 0")
	if err := child.Run(); err != nil {
		t.Fatal(err)
	}
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	owner := fmt.Sprintf(`{"pid":%d,"hostname":%q,"command":"fid done","started_at":"2026-12-05T09:00:00Z"}`, child.ProcessState.Pid(), hostname)
	if err := os.WriteFile(filepath.Join(lockPath, "owner.json"), []byte(owner), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"rebuild"}
	if jsonMode {
		args = append([]string{"--json"}, args...)
	}
	got := executeCommandForTest(root, args...)
	if got.err == nil || got.stdout != "" {
		t.Fatalf("rebuild = %+v, want refusal", got)
	}
	message := got.stderr
	if jsonMode {
		var failure struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(got.stderr), &failure); err != nil {
			t.Fatal(err)
		}
		assertJSONFailureCode(t, got.stderr, "project.rebuild", "lock-unavailable")
		message = failure.Error.Message
	}
	_, command, found := strings.Cut(message, "before running: ")
	if !found {
		t.Fatalf("missing recovery command: %q", message)
	}
	command, _, found = strings.Cut(command, ". Then run")
	if !found {
		t.Fatalf("missing recovery verification: %q", message)
	}
	if strings.ContainsFunc(command, unicode.IsControl) {
		t.Fatalf("recovery command contains raw controls: %q", command)
	}
	return command
}

func assertDeadLockRecoveryTarget(t *testing.T, root, other, command string) {
	t.Helper()
	otherOwner := filepath.Join(config.LedgerDir(other), "write.lock", "owner.json")
	before, err := os.ReadFile(otherOwner)
	if err != nil {
		t.Fatal(err)
	}
	recovery := exec.Command("sh", "-c", command)
	recovery.Dir = root
	recovery.Env = append(os.Environ(), "XDG_CONFIG_HOME="+t.TempDir())
	output, recoveryErr := recovery.CombinedOutput()
	after, err := os.ReadFile(otherOwner)
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("recovery changed the lookalike ledger's live lock: %q, %v", after, err)
	}
	if recoveryErr != nil {
		t.Fatalf("recovery command %q: %v: %s", command, recoveryErr, output)
	}
	if _, err := os.Stat(filepath.Join(config.LedgerDir(root), "write.lock")); !os.IsNotExist(err) {
		t.Errorf("abandoned lock remains after recovery: %v", err)
	}
	for _, name := range []string{"injected", "injected2"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Errorf("shell syntax executed: %s: %v", name, err)
		}
	}
}
