//go:build linux

package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/reviewpost"
	"github.com/spf13/cobra"
)

func TestReviewPostReceiptTransports(t *testing.T) {
	t.Parallel()
	longID := "FRS-" + strings.Repeat("a", 100)
	for _, test := range []struct {
		name   string
		result reviewpost.Result
		want   string
		role   string
		ids    []string
	}{
		{"posted", reviewpost.Result{Posted: []string{"RND-123abc", longID}}, "✓ Posted RND-123abc\n✓ Posted\n  " + longID + "\n", "\033[32m", []string{"RND-123abc", longID}},
		{"pending response", reviewpost.Result{Pending: []string{longID}}, "⚠ Pending PR comment for\n  " + longID + "\n  → fid review post RND-123abc\n", "\033[33m", []string{longID, "RND-123abc"}},
		{"mixed", reviewpost.Result{Posted: []string{"RND-123abc"}, Pending: []string{"FRS-123abc"}}, "✓ Posted RND-123abc\n⚠ Pending PR comment for FRS-123abc\n  → fid review post RND-123abc\n", "\033[32m", []string{"RND-123abc", "FRS-123abc"}},
		{"empty", reviewpost.Result{}, "○ No pending PR comments for RND-123abc\n", "\033[2m", []string{"RND-123abc"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			for _, transport := range []struct {
				name    string
				screen  *display.Screen
				noColor string
				colour  bool
			}{
				{"pipe", nil, "", false},
				{"terminal", &display.Screen{Width: 53, Height: 1}, "", true},
				{"NO_COLOR", &display.Screen{Width: 53, Height: 1}, "NO_COLOR=1", false},
				{"empty NO_COLOR", &display.Screen{Width: 53, Height: 1}, "NO_COLOR=", true},
			} {
				stdout, readOut := humanTestDestination(t, transport.screen)
				stderr, readErr := humanTestDestination(t, &display.Screen{Width: 160, Height: 1})
				cmd := &cobra.Command{}
				cmd.SetOut(stdout)
				cmd.SetErr(stderr)
				cmd.SetContext(context.WithValue(t.Context(), displayEnvironmentKey{}, displayEnvironment{
					environ: []string{"PAGER=exit 99", transport.noColor}, screen: display.TerminalScreen,
				}))
				err := writeReviewPostResult(cmd, "RND-123abc", test.result)
				out, diagnostics := readOut(), readErr()
				plain := regexp.MustCompile("\033\\[[0-9;]*m").ReplaceAllString(out, "")
				if err != nil || diagnostics != "" || plain != test.want || strings.ContainsRune(out, '\x1b') != transport.colour {
					t.Fatalf("%s: stdout %q, stderr %q, error %v; want %q", transport.name, out, diagnostics, err, test.want)
				}
				if transport.colour {
					if !strings.HasPrefix(out, test.role) {
						t.Errorf("missing semantic role: %q", out)
					}
					for _, id := range test.ids {
						if !strings.Contains(out, "\033[36m"+id+"\033[0m") {
							t.Errorf("missing ID role for %s: %q", id, out)
						}
					}
				}
			}
		})
	}
}

func TestReviewPostSealedNoOp(t *testing.T) {
	t.Parallel()
	f, task := judgeReady(t)
	in := judgeInput("HOLD")
	fields, _ := lifecycleResult(t, recordReviewTask(t, f, in, "sealed", "agent:sol-judge", task), "review.record")
	round := fields["round"].(map[string]any)["id"].(string)
	before := reviewProjection(t, f)
	result, _ := lifecycleResult(t, f.run("--json", "review", "post", round), "review.post")
	if len(result) != 2 || len(result["posted"].([]any)) != 0 || len(result["pending"].([]any)) != 0 {
		t.Fatalf("empty JSON changed: %v", result)
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "judge.json")
	writeBackupTestFile(t, path, string(raw))
	for _, noColor := range []string{"", "NO_COLOR=1"} {
		got := runPersonReceiptTerminal(t, f, []string{"review", "post", round}, &display.Screen{Width: 53, Height: 1}, noColor)
		plain := regexp.MustCompile("\033\\[[0-9;]*m").ReplaceAllString(got.stdout, "")
		if got.err != nil || got.stderr != "" || plain != "○ No pending PR comments for "+round+"\n" {
			t.Fatalf("sealed no-op: %#v", got)
		}
		got = runPersonReceiptTerminal(t, f, []string{"review", "record", task, "--input", path, "--actor", "agent:sol-judge", "--idempotency-key", "sealed"}, &display.Screen{Width: 53, Height: 1}, noColor)
		plain = regexp.MustCompile("\033\\[[0-9;]*m").ReplaceAllString(got.stdout, "")
		if got.err != nil || got.stderr != "" || strings.Join(strings.Fields(plain), " ") != "✓ Recorded review "+round+" · Judge call recorded and sealed" || reviewProjection(t, f) != before {
			t.Fatalf("sealed judge receipt changed: %#v", got)
		}
	}
}
