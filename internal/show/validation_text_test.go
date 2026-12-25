package show

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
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
			},
		},
	}
	for _, width := range []int{53, 72, 120} {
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
		})
	}
}
