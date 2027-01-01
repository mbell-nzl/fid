package epiclanding

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/policy"
)

type Record struct {
	ID           string                    `json:"id"`
	Binding      epicrecord.LandingBinding `json:"binding"`
	Actor        string                    `json:"actor"`
	At           string                    `json:"at"`
	Check        *Check                    `json:"check,omitempty"`
	CI           *CI                       `json:"ci,omitempty"`
	Requirements *Requirements             `json:"review_requirements,omitempty"`
}

type Check struct {
	Name       string                 `json:"name"`
	Definition checkrecord.Definition `json:"definition"`
	Start      checkrecord.Tree       `json:"start"`
	Result     checkrecord.Result     `json:"result"`
}

type CI struct {
	PR             string               `json:"pr"`
	RequiredChecks []string             `json:"required_checks"`
	Result         github.EpicCI        `json:"result"`
	DefaultCI      []github.WorkflowRun `json:"default_ci"`
}

// Admit validates immutable landing evidence against the ledger. The owning
// command proves its local Git and GitHub observations before recording.
func Admit(q epicplan.Queryer, r Record) error {
	t, err := time.Parse(time.RFC3339, r.At)
	if !strings.HasPrefix(r.ID, "ELE-") || len(r.ID) == 4 || err != nil || t.IsZero() ||
		!strings.HasSuffix(r.At, "Z") || !policy.Allows(r.Actor, policy.WorkSet) || (r.Check == nil) == (r.CI == nil) {
		return fmt.Errorf("invalid epic landing evidence identity")
	}
	run, err := epicmerge.AdmitLanding(q, r.Binding)
	if err != nil {
		return err
	}
	if r.Check != nil {
		if r.Requirements != nil {
			return fmt.Errorf("review requirements belong to the landing CI receipt")
		}
		return r.Check.validate(r.Binding)
	}
	if err := admitRequirements(q, r); err != nil {
		return err
	}
	ci := r.CI
	pr, err := github.ParsePRURL(ci.PR)
	if err != nil || pr.Repository.String() != run.Repository || len(ci.RequiredChecks) == 0 {
		return fmt.Errorf("landing CI requires a pull request and required checks in the run's repository")
	}
	if err := github.ValidateGreenCI(pr.Repository, strings.TrimPrefix(run.Base.Ref, "origin/"), r.Binding.Base, ci.DefaultCI); err != nil {
		return err
	}
	return epicmerge.ValidateCI(ci.Result, r.Binding.Tree)
}

func (c Check) validate(b epicrecord.LandingBinding) error {
	result := c.Result
	if c.Name == "" || len(c.Definition.Run) == 0 || c.Definition.Timeout <= 0 ||
		c.Start != (checkrecord.Tree{Head: b.Head, Tree: b.Tree}) ||
		!slices.Contains([]string{"passed", "failed", "signaled", "spawn-failed", "timed-out", "cancelled"}, result.Outcome) {
		return fmt.Errorf("invalid landing check execution")
	}
	reasons := Qualification(b, c.Start, result)
	if !slices.Equal(reasons, result.Reasons) || result.Counts != (result.Outcome == "passed" && len(reasons) == 0) ||
		result.Counts && (result.ExitCode == nil || *result.ExitCode != 0 || result.Signal != nil) {
		return fmt.Errorf("landing check result does not qualify")
	}
	return nil
}

func Qualification(b epicrecord.LandingBinding, start checkrecord.Tree, result checkrecord.Result) []string {
	reasons := checkrecord.Qualification(start, result.Tree, result.Outcome, true, len(result.RefusedArtifacts) == 0)
	if start.Head != b.Head || result.Tree.Head != b.Head || start.Tree != b.Tree || result.Tree.Tree != b.Tree {
		reasons = append(reasons, "landing-commit-changed")
	}
	return reasons
}
