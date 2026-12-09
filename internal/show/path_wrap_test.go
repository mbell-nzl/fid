package show

import (
	"strings"
	"testing"

	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/holds"
	"github.com/mbell-nzl/fid/internal/policy"
)

func TestWriteTextKeepsSpecAndWorkingPathsWhole(t *testing.T) {
	t.Parallel()
	for _, path := range []string{
		"docs/design notes/long specification for this task.md",
		"/tmp/" + strings.Repeat("long directory ", 6) + "work tree",
		"/tmp/a  b/space at the end ",
		"/tmp/odd\tcontrol and space/work tree",
		// Force wrapping even when this escaped path is the entire Spec value.
		"/tmp/odd\t" + strings.Repeat("long directory ", 4) + "work tree",
	} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			for _, source := range []string{"spec", "live", "lapsed", "rework", "parked"} {
				t.Run(source, func(t *testing.T) {
					t.Parallel()
					result := textTask()
					switch source {
					case "spec":
						result.Issue.SpecMDPath = &path
					case "live", "lapsed":
						result.Working = &holds.Working{Worktree: path, Actor: "agent:builder", Lapsed: source == "lapsed"}
					case "rework":
						result.Kept = &holds.Kept{Mode: "rework", Worktree: path, Actor: "agent:builder"}
					case "parked":
						reason := "Usage limit"
						result.Kept = &holds.Kept{Mode: "interrupted", Worktree: path, Actor: "agent:builder", Reason: &reason}
					}
					for _, renderer := range []display.Renderer{{}, {Color: true}} {
						got := fidColors.Replace(writeText(t, result, renderer))
						want := strings.ReplaceAll(path, "\t", `\t`)
						if !strings.Contains(got, want) {
							t.Fatalf("path %q was split:\n%s", want, got)
						}
					}
				})
			}
		})
	}
}

func TestWriteTextKeepsFloorAndRecipePathsWhole(t *testing.T) {
	t.Parallel()
	path := "docs/" + strings.Repeat("design notes ", 5) + "spec.md"
	for _, name := range []string{"floor", "recipe"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			result := textTask()
			if name == "floor" {
				assured, standard := "assured", "standard"
				result.Issue.Lane = &assured
				result.Handoff = &handoffrecord.View{Head: strings.Repeat("a", 40), RaisedFrom: &standard, Floor: &policy.Floor{Lane: &assured, Paths: []string{path}}}
			} else {
				result.EpicPlan = &EpicPlan{Validations: []Validation{{View: epicplan.View{Validation: epicplan.Validation{ID: "VAL-1", Claim: "Inspect", Verifier: "human", Recipe: path}}}}}
			}
			got := writeText(t, result, display.Renderer{})
			if !strings.Contains(got, path) {
				t.Fatalf("path %q was split:\n%s", path, got)
			}
		})
	}
}
