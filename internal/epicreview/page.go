package epicreview

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// Assessment is the primary reviewer's opinion of the combined change. The
// commit and validation keys must match the independently collected facts.
type Assessment struct {
	Commits          map[string]string          `json:"commits"`
	LaterValidations map[string]LaterAssessment `json:"later_validations"`
	CheckEffect      string                     `json:"check_effect"`
	CheckReason      string                     `json:"check_reason"`
	Rollback         string                     `json:"rollback"`
}

type LaterAssessment struct {
	Confirmed bool   `json:"confirmed"`
	Reason    string `json:"reason"`
}

// Submission is the loop's input for exactly one review or rollback receipt.
type Submission struct {
	Binding    epicrecord.LandingBinding `json:"binding"`
	Review     *reviewrecord.Input       `json:"review,omitempty"`
	Assessment *Assessment               `json:"assessment,omitempty"`
	Rollback   string                    `json:"rollback,omitempty"`
}

func ReviewBinding(b epicrecord.LandingBinding) Binding {
	return Binding{EpicID: b.EpicID, RunID: b.RunID, ApprovalID: b.ApprovalID, Head: b.Head}
}

func (a Assessment) validate(verdict string) error {
	if a.Commits == nil || a.LaterValidations == nil || strings.TrimSpace(a.CheckReason) == "" || strings.TrimSpace(a.Rollback) == "" ||
		(a.CheckEffect != "weakened" && a.CheckEffect != "not-weakened") {
		return fmt.Errorf("primary epic review requires commit accounting, later validation assessments, check effect and rollback")
	}
	for commit, note := range a.Commits {
		if !oid.MatchString(commit) || strings.TrimSpace(note) == "" {
			return fmt.Errorf("epic review requires an explanation for each commit")
		}
	}
	for _, later := range a.LaterValidations {
		if strings.TrimSpace(later.Reason) == "" {
			return fmt.Errorf("epic review requires a reason for each later validation")
		}
		if !later.Confirmed && verdict == "APPROVE" {
			return fmt.Errorf("cannot approve while a later validation reason is unconfirmed")
		}
	}
	return nil
}

func (a Assessment) validateLater(validations []epicplan.Validation) error {
	count := 0
	for _, v := range validations {
		if v.AfterLanding == "" {
			continue
		}
		count++
		if _, ok := a.LaterValidations[v.ID]; !ok {
			return fmt.Errorf("primary epic review must assess every later validation (missing %s)", v.ID)
		}
	}
	if count != len(a.LaterValidations) {
		return fmt.Errorf("primary epic review must assess every later validation and only those validations")
	}
	return nil
}

func (a Assessment) CheckCommits(commits []string) error {
	if len(a.Commits) != len(commits) {
		return fmt.Errorf("primary epic review must account for every epic commit")
	}
	for _, commit := range commits {
		if _, ok := a.Commits[commit]; !ok {
			return fmt.Errorf("primary epic review must account for every epic commit (missing %s)", commit)
		}
	}
	return nil
}

// Page is the work still needed for the decision page's exact binding. The
// plan and commit list are facts; the review receipts are attributed opinions.
type Page struct {
	Next             string            `json:"next"`
	Commits          []string          `json:"commits"`
	ApprovedPlan     epicplan.Snapshot `json:"approved_plan"`
	RequiredProfiles []string          `json:"required_profiles"`
	Records          []View            `json:"records"`
}

func ReadPage(q reviewrecord.Queryer, root string, b epicrecord.LandingBinding, profiles []string) (Page, error) {
	p := Page{RequiredProfiles: profiles}
	run, err := epicrun.ValidateRecordedApproval(q, b.EpicID, b.RunID, b.ApprovalID)
	if err != nil {
		return p, err
	}
	p.ApprovedPlan = *run.Plan.Snapshot
	p.Commits, err = pageCommits(root, b)
	if err != nil {
		return p, err
	}
	records, err := read(q, b.RunID)
	if err != nil {
		return p, err
	}
	p.Records = []View{}
	current := map[string]Record{}
	for _, r := range records {
		if *r.Landing != b {
			continue
		}
		if err := p.CheckProfiles(r.Review); err != nil {
			return p, err
		}
		if r.Assessment != nil {
			if err := r.Assessment.CheckCommits(p.Commits); err != nil {
				return p, err
			}
		}
		v, err := Visible(q, r, &b)
		if err != nil {
			return p, err
		}
		p.Records = append(p.Records, v)
		current[r.Kind] = r
	}
	p.Next = nextReview(current)
	return p, nil
}

func RequiredProfiles(paths []string, effective policy.Effective) ([]string, error) {
	return reviewrecord.RequiredProfiles(handoffrecord.Record{Lane: "assured", ChangedPaths: paths}, effective)
}

func (p Page) CheckProfiles(in *reviewrecord.Input) error {
	if in == nil || in.Stream == Judge {
		return nil
	}
	for _, profile := range p.RequiredProfiles {
		if !slices.Contains(in.Profiles, profile) {
			return fmt.Errorf("whole-epic review missing required profile %s", profile)
		}
	}
	return nil
}

func nextReview(current map[string]Record) string {
	for _, kind := range []string{Primary, Rollback, Separate, Judge} {
		r, ok := current[kind]
		if !ok {
			return kind
		}
		if (kind == Primary || kind == Separate) && !approved(r) {
			return "changes"
		}
	}
	return "complete"
}

func pageCommits(root string, b epicrecord.LandingBinding) ([]string, error) {
	cmd := exec.Command("git", "-C", root, "rev-list", "--reverse", "--topo-order", b.Base+".."+b.Head)
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_GRAFT_FILE="+os.DevNull)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("read whole-epic commits: %w", err)
	}
	commits := strings.Fields(string(out))
	if commits == nil {
		commits = []string{}
	}
	if (b.Base != b.Head && !slices.Contains(commits, b.Head)) || slices.ContainsFunc(commits, func(commit string) bool { return !oid.MatchString(commit) }) {
		return nil, fmt.Errorf("whole-epic commit history unavailable")
	}
	return commits, nil
}
