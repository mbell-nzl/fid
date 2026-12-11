//go:build integration && linux

package integration

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/gittest"
)

func TestCheckSlotsWaitingOutput(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name           string
		epic, jsonMode bool
	}{
		{"task-json", false, true},
		{"task-text", false, false},
		{"epic-json", true, true},
		{"epic-text", true, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			j := newSlotJourney(t, "")
			args := []string{"check", "--hold", j.holds[1], "--actor", "human:test", "--idempotency-key", "wait-output"}
			operation := "check.execute"
			if row.epic {
				made := j.call(j.roots[0], "issue", "create", "--kind", "epic", "--title", "Wait output", "--scheduling", "prioritised", "--actor", "human:test", "--idempotency-key", "epic")
				epic := p21PathString(t, made, "result", "issue", "id")
				j.call(j.roots[0], "epic", "validation", "add", epic, "--claim", "Wait output", "--verifier", "check:sleep", "--actor", "human:test", "--idempotency-key", "validation")
				args = []string{"epic", "validation", "verify", epic, "--actor", "human:test", "--idempotency-key", "wait-output"}
				operation = "epic.validation.verify"
			}
			j.start(0, "holder")
			j.stamp(0, "start")
			p := &slotProcess{cmd: j.command(j.roots[1], args...)}
			if !row.jsonMode {
				p.cmd.Args = append([]string{p.cmd.Path}, args...)
			}
			p.cmd.Stdout, p.cmd.Stderr = &p.out, &p.stderr
			if err := p.cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = p.cmd.Process.Kill(); _ = p.cmd.Wait() })
			j.waiting()
			before := p21JournalEventCount(t, j.roots[0])
			if err := p.cmd.Process.Signal(os.Interrupt); err != nil {
				t.Fatal(err)
			}
			if err := p.cmd.Wait(); err == nil {
				t.Fatal("interrupted wait succeeded")
			}
			if after := p21JournalEventCount(t, j.roots[0]); after != before {
				t.Fatalf("cancel wrote events: %d -> %d", before, after)
			}
			if p.out.Len() != 0 {
				t.Fatalf("interrupted wait wrote stdout: %q", p.out.String())
			}
			if row.jsonMode {
				var envelope map[string]any
				if err := json.Unmarshal(p.stderr.Bytes(), &envelope); err != nil {
					t.Fatalf("failure stderr is not one JSON envelope: %v\n%s", err, p.stderr.String())
				}
				if envelope["contract_version"] != "fid-cli.v2" || envelope["ok"] != false || envelope["operation"] != operation {
					t.Fatalf("failure envelope: %v", envelope)
				}
				return
			}
			line := strings.SplitN(p.stderr.String(), "\n", 2)[0]
			for _, want := range []string{"waiting for a check slot", j.tasks[0], "check sleep", gittest.ResolvedPath(t, j.roots[0]), "since "} {
				if !strings.Contains(line, want) {
					t.Fatalf("wait line lacks %q: %q", want, line)
				}
			}
			if strings.Count(p.stderr.String(), "waiting for a check slot") != 1 {
				t.Fatalf("expected one wait line: %q", p.stderr.String())
			}
		})
	}
}
