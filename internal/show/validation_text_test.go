package show

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/issues"
)

func TestEpicValidationTextGoldens(t *testing.T) {
	t.Parallel()
	recipe := "Inspect the completed fixture.\n"
	unavailable := "not readable as text"
	result := Result{
		IssueView: issues.IssueView{
			Issue: issues.IssueDetail{IssueSummary: issues.IssueSummary{
				ID: "FID-e3a1c0", Kind: "epic", Title: "Recipes", Status: "todo", StatusCategory: "unstarted",
			}},
		},
		EpicPlan: &EpicPlan{
			Approval: epicplan.Approval{State: "missing"},
			Validations: []Validation{
				{
					View: epicplan.View{
						Validation: epicplan.Validation{ID: "V1", Claim: "Confirm the first result", Verifier: "human", Recipe: "docs/recipe.md"},
						State:      "current",
						Pass:       &epicplan.Pass{Commit: "0123456789abcdef0123456789abcdef01234567"},
					},
					RecipeContent: &RecipeContent{Text: &recipe},
				},
				{
					View: epicplan.View{
						Validation: epicplan.Validation{ID: "V2", Claim: "Confirm the second result", Verifier: "human", Recipe: "docs/recipe.md"},
						State:      "missing",
					},
					RecipeContent: &RecipeContent{Text: &recipe},
				},
				{
					View: epicplan.View{
						Validation: epicplan.Validation{ID: "V3", Claim: "Inspect another result", Verifier: "human", Recipe: "other.md"},
						State:      "missing",
					},
					RecipeContent: &RecipeContent{Error: &unavailable},
				},
				{
					View: epicplan.View{
						Validation: epicplan.Validation{ID: "V4", Claim: "Review complete", Verifier: "review:code"},
						State:      "missing",
						Rounds:     []string{"REV-123456"},
					},
				},
				{
					View: epicplan.View{
						Validation: epicplan.Validation{ID: "V5", Claim: "The full test suite passes after the work in this epic is merged", Verifier: "check:test"},
						State:      "stale",
						Pass:       &epicplan.Pass{Commit: "0123456789abcdef0123456789abcdef01234567"},
					},
				},
				{
					View: epicplan.View{
						Validation: epicplan.Validation{ID: "V10", Claim: "The binary builds", Verifier: "check:build"},
						State:      "failed",
						Pass:       &epicplan.Pass{Commit: "0123456789abcdef0123456789abcdef01234567"},
					},
				},
			},
		},
	}
	for _, width := range []int{53, 60, 72, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			t.Parallel()
			want, err := os.ReadFile(filepath.Join("testdata", fmt.Sprintf("validations-%d.txt", width)))
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := WriteText(&out, result, display.Renderer{}, width); err != nil {
				t.Fatal(err)
			}
			if got := out.String(); got != string(want) {
				t.Fatalf("validation layout differs:\n%s\nwant:\n%s", got, want)
			}
			out.Reset()
			if err := WriteText(&out, result, display.Renderer{Color: true}, width); err != nil {
				t.Fatal(err)
			}
			colored := out.String()
			if fidColors.Replace(colored) != string(want) {
				t.Fatalf("colour changed validation layout:\n%s", colored)
			}
			for _, state := range []string{"missing", "stale", "failed"} {
				if !strings.Contains(colored, "\033[33m["+state+"]\033[0m") {
					t.Errorf("validation state %s lacks warning colour:\n%q", state, colored)
				}
			}
			if strings.Contains(colored, "\033[33m[current]\033[0m") {
				t.Errorf("current validation has warning colour:\n%q", colored)
			}
		})
	}
}
