package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/cli"
)

func TestCheckJSONReportsLastOutputLine(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name, mode, line string
		exit             int
	}{
		{"pass", "pass", "check output\x1b[31m", 0},
		{"fail", "fail", "check failed", 8},
		{"large-fail", "large-fail", "FAIL final package", 8},
		{"blank-tail", "blank-tail", "", 8},
		{"failure-blank-tail", "failure-blank-tail", "FAIL package", 8},
		{"marker-boundary", "marker-boundary", "... 9 bytes omitted ...", 8},
		{"normalized-head-9", "normalized-head-9", "... 9 bytes omitted ...", 8},
		{"normalized-head-7", "normalized-head-7", "... 7 bytes omitted ...", 8},
		{"marker-in-head", "marker-in-head", "... 8 bytes omitted ...", 8},
		{"wrong-digest", "wrong-digest", "... 9 bytes omitted, output sha256:" + strings.Repeat("0", 64) + " ...", 8},
		{"silent", "pause", "", 0},
		{"unqualified", "pass", "check output\x1b[31m", 4},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			f := leanJourneyFixture(t, leanHelperDefinition(t, row.mode, "1m", nil)+"\n[checks.zsilent]\nrun=['true']\ntimeout='1m'\n")
			if row.name == "unqualified" {
				writeBackupTestFile(t, f.workspace+"/uncommitted", "dirty")
			}
			args := []string{"--json", "check", "lean", "zsilent", "--hold", "HLD-aaaaaa", "--actor", "agent:claude-builder", "--idempotency-key", "output"}
			got := f.run(args...)
			exit := 0
			if got.err != nil {
				exit = cli.ExitCode(got.err)
			}
			if exit != row.exit {
				t.Fatalf("check=%#v, want exit %d", got, row.exit)
			}
			var envelope struct {
				Contract string `json:"contract_version"`
				Result   struct {
					Checks []map[string]any `json:"checks"`
				} `json:"result"`
				Error struct {
					Details struct {
						Checks []map[string]any `json:"checks"`
					} `json:"details"`
				} `json:"error"`
			}
			raw := got.stdout
			if row.exit != 0 {
				raw = got.stderr
			}
			if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
				t.Fatal(err)
			}
			checks := envelope.Result.Checks
			if row.exit != 0 {
				checks = envelope.Error.Details.Checks
			}
			if envelope.Contract != "fid-cli.v2" || len(checks) != 2 || checks[0]["name"] != "lean" || checks[0]["last_output_line"] != row.line || checks[1]["name"] != "zsilent" || checks[1]["last_output_line"] != "" {
				t.Fatalf("last output lines missing or incorrect: %s", raw)
			}
			if row.mode == "large-fail" {
				shown := f.run("--json", "show", "FID-9f13aa")
				if !strings.Contains(shown.stdout, "FAIL final package") {
					t.Fatalf("receipt lost the failure line: %s", shown.stdout)
				}
			}
			repeat := f.run(args...)
			if repeat.stdout != got.stdout || repeat.stderr != got.stderr {
				t.Fatalf("same-key output changed: %#v, original=%#v", repeat, got)
			}
		})
	}
}

// Keep the output deliberately beyond the receipt excerpt limit.
func largeFailedCheckOutput() {
	fmt.Print(strings.Repeat("checking package\n", 2048))
	fmt.Print("FAIL final package\n\n \t\n")
}

func markerShapedCheckOutput(mode string) string {
	head := strings.Repeat("\xff", 2048)
	switch mode {
	case "normalized-head-9":
		return head + strings.Repeat("\n", 10000) + "\n... 9 bytes omitted ...\n" + strings.Repeat("\n", 14000)
	case "normalized-head-7":
		return head + strings.Repeat("m", 20000) + "\n... 7 bytes omitted ...\n" + strings.Repeat("\n", 13000)
	case "marker-in-head":
		return strings.Repeat("\xff", 1900) + "\n... 8 bytes omitted ...\n" + strings.Repeat("\n", 22000)
	case "wrong-digest":
		return head + strings.Repeat("m", 20000) + "\n... 9 bytes omitted, output sha256:" + strings.Repeat("0", 64) + " ...\n" + strings.Repeat("\n", 13000)
	}
	return ""
}
