//go:build integration

package integration

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/display"
)

// A real retained file's contents never enter a generic verification failure.
func TestP24GenericFallbackSensitiveProcess(t *testing.T) {
	t.Parallel()
	binary, workspace := integrationFIDBinary(t), t.TempDir()
	const sentinel = "P24-GENERIC-SECRET-SENTINEL"
	leanArtifactFixture(t, binary, workspace, sentinel)
	input := p21Input(t, workspace, "sensitive-failure", map[string]any{"artifact_id": "ART-missing"})
	args := []string{"artifact", "verify", "--input", input, "--actor", "agent:builder", "--idempotency-key", "sensitive-failure"}
	before := p24FailureFilesystem(t, workspace)
	jsonOut, jsonErr, jsonExit := closureRunCommand(workspace, binary, append([]string{"--json"}, args...)...)
	if jsonExit == nil || processExitCode(t, jsonExit) != 2 || jsonOut != "" {
		t.Fatalf("verification failure: %v %q %q", jsonExit, jsonOut, jsonErr)
	}
	f := p23Envelope(t, jsonErr)["error"].(map[string]any)
	details := map[string]any{"argument": "input", "value": nil, "allowed": []any{"an existing Artifact ID"}}
	message := `verify Artifact: Artifact "ART-missing" was not found`
	if f["code"] != "invalid-argument" || f["category"] != "invalid-input" || f["retryable"] != false || f["subject"] != nil || f["message"] != message || !reflect.DeepEqual(f["details"], details) {
		t.Fatalf("generic fallback=%#v", f)
	}
	humanOut, humanErr, humanExit := closureRunCommand(workspace, binary, args...)
	want := houseFailureText("error: " + message + "\nreason: invalid-argument; argument=input, allowed=an existing Artifact ID\nnext: see fid artifact verify --help; template: fid artifact verify --example\n")
	if humanExit == nil || processExitCode(t, humanExit) != 2 || humanOut != "" || humanErr != want {
		t.Fatalf("human failure: %v %q %q want %q", humanExit, humanOut, humanErr, want)
	}
	if strings.Contains(jsonOut+jsonErr+humanOut+humanErr, sentinel) {
		t.Fatal("retained content leaked into failure")
	}
	if !reflect.DeepEqual(before, p24FailureFilesystem(t, workspace)) {
		t.Fatal("refusal changed filesystem")
	}
}

// houseFailureText lays out the independently specified legacy expectations.
// It neither selects evidence nor applies budgets, and does not call the
// refusal renderer. Literal presentation is covered in failure_writer_test.go.
func houseFailureText(text string, keep ...string) string {
	var result strings.Builder
	for _, line := range strings.SplitAfter(text, "\n") {
		if line == "" {
			continue
		}
		ending := ""
		if strings.HasSuffix(line, "\n") {
			line = strings.TrimSuffix(line, "\n")
			ending = "\n"
		}
		first, rest, value := "", "", line
		command := false
		switch {
		case strings.HasPrefix(line, "error: "):
			first, rest, value = "✗ error: ", "         ", strings.TrimPrefix(line, "error: ")
		case strings.HasPrefix(line, "reason: "):
			first, rest, value = "  reason: ", "          ", strings.TrimPrefix(line, "reason: ")
		case strings.HasPrefix(line, "next: "):
			first, rest, value = "  → ", "    ", strings.TrimPrefix(line, "next: ")
			command = strings.HasPrefix(value, "fid ")
		case strings.HasPrefix(line, "warning: applied journal file "):
			first, rest, value = "⚠ ", "  ", strings.TrimPrefix(line, "warning: ")
		default:
			result.WriteString(line + ending)
			continue
		}
		parts := display.Wrap(value, 72-display.VisibleWidth(first), 72-display.VisibleWidth(rest), keep...)
		if command {
			parts = display.WrapCommand(value, 68, 68, keep...)
		}
		for index, part := range parts {
			if index == 0 {
				result.WriteString(first)
			} else {
				result.WriteString("\n" + rest)
			}
			result.WriteString(part)
		}
		result.WriteString(ending)
	}
	return result.String()
}
