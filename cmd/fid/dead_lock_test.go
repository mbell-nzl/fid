package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mbell-nzl/fid/internal/config"
)

func TestDeadWriteLockRefusalNamesOwnerAndRecovery(t *testing.T) {
	t.Parallel()
	for _, jsonMode := range []bool{false, true} {
		t.Run(fmt.Sprintf("JSON %t", jsonMode), func(t *testing.T) {
			t.Parallel()
			root := clonePristineWorkspace(t)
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
			before := journalVerifyDigests(t, config.LedgerDir(root))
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
				assertNestedEnvelopeKeySet(t, []byte(got.stderr), "error.details", []string{"lock_path"})
				message = failure.Error.Message
			}
			for _, want := range []string{fmt.Sprintf("PID %d", child.ProcessState.Pid()), hostname, "fid done", "2026-12-05T09:00:00Z", "no longer exists", "Stop all fid processes", "rm -- ", "rmdir -- ", "fid maintenance check"} {
				if !strings.Contains(message, want) {
					t.Fatalf("refusal = %q, want %q", message, want)
				}
			}
			if !reflect.DeepEqual(before, journalVerifyDigests(t, config.LedgerDir(root))) {
				t.Fatal("dead-owner refusal changed ledger files")
			}
			// A normal write must receive the same recovery guidance. The
			// ordinary 30-second wait remains in force for mutation commands.
			if jsonMode {
				synctest.Test(t, func(t *testing.T) {
					start := time.Now()
					got = executeCommandForTest(root, "--json", "issue", "create", "--kind", "task", "--title", "Blocked write", "--actor", "agent:developer", "--idempotency-key", "dead-lock")
					assertJSONFailureCode(t, got.stderr, "issue.create", "lock-unavailable")
					if !strings.Contains(got.stderr, "no longer exists") || time.Since(start) != 30*time.Second {
						t.Fatalf("normal write = %+v, want dead-owner refusal after normal wait", got)
					}
				})
				if !reflect.DeepEqual(before, journalVerifyDigests(t, config.LedgerDir(root))) {
					t.Fatal("refused write changed ledger files")
				}
			}
		})
	}
}
