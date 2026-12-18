package reviewwork

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func TestReviewTextRolesAndStates(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, verdict, severity, state, mark string
		current, open                        bool
		role                                 display.Role
	}{
		{"major", "CHANGES", "major", "current", "●", true, true, display.RoleError},
		{"minor", "APPROVE", "minor", "stale", "●", false, true, display.RoleWarning},
		{"nit", "APPROVE", "nit", "current", "●", true, true, display.RoleMuted},
		{"closed", "APPROVE", "major", "current", "✓", true, false, display.RoleError},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			view := textRound()
			view.Verdict, view.Current = test.verdict, test.current
			view.Findings[0].Severity, view.Findings[0].Open = test.severity, test.open
			renderer := display.NewRenderer(true, "")
			got := renderReviewText(t, []RoundView{view}, renderer)
			for _, want := range []string{
				renderer.Colorize(display.RoleID, "FID-123abc"),
				renderer.Colorize(display.RoleID, view.ID),
				renderer.Colorize(display.RoleID, view.Reviewer.Actor),
				renderer.Colorize(display.RoleID, view.Reviewer.SessionID),
				renderer.Colorize(display.RoleID, view.Binding.Fingerprint),
				renderer.Colorize(display.RoleID, view.Findings[0].ID),
				renderer.Colorize(test.role, test.severity), test.state,
			} {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q in %q", want, got)
				}
			}
			plain := renderReviewText(t, []RoundView{view}, display.Renderer{})
			findingState := "open"
			if !test.open {
				findingState = "closed"
			}
			if !strings.Contains(plain, test.mark+" "+view.Findings[0].ID+" · "+test.severity+" · "+findingState) {
				t.Errorf("missing finding state mark: %s", plain)
			}
			mark := "✓"
			if test.verdict == "CHANGES" {
				mark = "⚠"
			}
			if !strings.Contains(plain, mark+" "+view.ID+" · primary · "+test.verdict+" · "+test.state) {
				t.Errorf("missing round mark: %s", plain)
			}
		})
	}
}

func TestReviewTextPreservesEvidenceAndPaths(t *testing.T) {
	t.Parallel()
	path := "a directory with spaces/" + strings.Repeat("long filename ", 8) + "test.go"
	for _, closure := range []*reviewrecord.Closure{
		{RoundID: "RND-abcdef", Disposition: "resolved", Reason: "Regression verified"},
		{DecisionID: "PDN-abcdef", Disposition: "not-applicable", Reason: "Accepted risk"},
		{ResponseID: "FRS-abcdef", DeferredTaskID: "FID-fedcba", Disposition: "deferred", Reason: "Follow up later"},
	} {
		t.Run(closure.Disposition, func(t *testing.T) {
			t.Parallel()
			view := textRound()
			view.Findings[0].Open = false
			view.Findings[0].Closure = closure
			view.Findings[0].Location = &reviewrecord.Location{File: path, Line: 123}
			view.Findings[0].Summary = "Untrusted\nsummary\x1b[31m"
			view.Findings[0].Responses = []reviewrecord.Response{{Actor: "agent:builder", Text: "Added regression\tcoverage"}}
			later := textRound()
			later.ID, later.Stream, later.Current = "RND-fedcba", "separate", false
			got := renderReviewText(t, []RoundView{view, later}, display.Renderer{})
			for _, want := range []string{path + ":123", cli.EscapeControlText(view.Findings[0].Summary),
				"Answer by agent:builder · Added regression\\tcoverage", closure.Disposition, closure.Reason,
				closure.RoundID, closure.DecisionID, closure.ResponseID, closure.DeferredTaskID,
				"RND-fedcba · separate · APPROVE · stale", "other model: true", "Session session-1", "profiles: code, test-adequacy",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("missing evidence %q: %s", want, got)
				}
			}
			if strings.Contains(got, "\x1b") {
				t.Errorf("unescaped controls: %q", got)
			}
		})
	}
}

func TestReviewTextEmpty(t *testing.T) {
	t.Parallel()
	renderer := display.NewRenderer(true, "")
	got := renderReviewText(t, nil, renderer)
	if !strings.Contains(got, renderer.Colorize(display.RoleMuted, "○ No reviews recorded")) {
		t.Fatalf("empty list: %q", got)
	}
}

func TestReviewTextWidths(t *testing.T) {
	t.Parallel()
	for _, width := range []int{53, 72, 100, 240} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			t.Parallel()
			view := textRound()
			word := strings.Repeat("x", 130)
			view.Findings[0].Summary = strings.Repeat("Keep every word of the review summary ", 6) + word
			var plain, coloured strings.Builder
			for _, output := range []struct {
				text     *strings.Builder
				renderer display.Renderer
			}{{&plain, display.Renderer{}}, {&coloured, display.NewRenderer(true, "")}} {
				if err := WriteText(output.text, "FID-123abc", []RoundView{view}, output.renderer, time.Time{}, width); err != nil {
					t.Fatal(err)
				}
			}
			if stripped := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(coloured.String(), ""); stripped != plain.String() {
				t.Fatal("colour changed layout or evidence")
			}
			lines := strings.Split(strings.TrimSuffix(plain.String(), "\n"), "\n")
			if display.VisibleWidth(lines[0]) != width || display.VisibleWidth(lines[len(lines)-1]) != width {
				t.Fatalf("border width: %s", plain.String())
			}
			for _, line := range lines[1 : len(lines)-1] {
				if display.VisibleWidth(line) > width-2 && !strings.Contains(line, word) && !strings.Contains(line, view.Binding.Fingerprint) {
					t.Errorf("prose exceeds width: %q", line)
				}
			}
			if !strings.Contains(strings.Join(strings.Fields(plain.String()), " "), view.Findings[0].Summary) {
				t.Fatal("wrapping lost long summary text")
			}
		})
	}
}

func TestReviewTextJudgeVisibility(t *testing.T) {
	t.Parallel()
	for _, sealed := range []bool{true, false} {
		t.Run(fmt.Sprint(sealed), func(t *testing.T) {
			t.Parallel()
			view := textRound()
			view.Stream, view.Sealed, view.Verdict, view.Reason = "judge", sealed, "HOLD", "Judge reason\nkept"
			view.PersonCall = &reviewrecord.PersonCall{Actor: "human:mark", Verdict: "MERGE", Reason: "Person reason"}
			view.LaneRaise = &reviewrecord.LaneRaise{Lane: "assured", Reason: "Raise reason"}
			got := renderReviewText(t, []RoundView{view}, display.Renderer{})
			if sealed {
				if !strings.Contains(got, "Judge call recorded and sealed") || strings.Contains(got, "reason") || strings.Contains(got, "HOLD") || strings.Contains(got, view.ID) {
					t.Fatalf("sealed judge: %q", got)
				}
			} else if !strings.Contains(strings.Join(strings.Fields(got), " "), cli.EscapeControlText(view.JudgeText())) {
				t.Fatalf("revealed judge lost evidence: %q", got)
			}
		})
	}
}

func renderReviewText(t *testing.T, views []RoundView, renderer display.Renderer) string {
	t.Helper()
	var text strings.Builder
	if err := WriteText(&text, "FID-123abc", views, renderer, time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC), 72); err != nil {
		t.Fatal(err)
	}
	return text.String()
}

func textRound() RoundView {
	return RoundView{Round: reviewrecord.Round{
		ID: "RND-123abc", Stream: "primary", Verdict: "APPROVE",
		Reviewer: reviewrecord.Reviewer{Actor: "agent:reviewer", Model: "family/model", SessionID: "session-1"},
		Profiles: []string{"code", "test-adequacy"},
		Binding:  reviewrecord.Binding{Algorithm: "patch-id-verbatim-per-file-v1", Fingerprint: strings.Repeat("a", 64)},
	}, Current: true, OtherModel: true, Findings: []FindingView{{
		Finding: reviewrecord.Finding{ID: "RND-123abc-1", FindingInput: reviewrecord.FindingInput{Severity: "major", Summary: "Retry coverage"}}, Open: true,
	}}}
}
