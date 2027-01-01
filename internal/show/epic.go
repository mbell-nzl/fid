package show

import (
	"strings"

	"github.com/mbell-nzl/fid/internal/cli"
	"github.com/mbell-nzl/fid/internal/display"
	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/reviewwork"
)

type EpicPlan struct {
	PreApproval *epicrun.View     `json:"pre_approval,omitempty"`
	Approval    epicplan.Approval `json:"approval"`
	Plan        epicplan.Plan     `json:"plan"`
	Validations []Validation      `json:"validations"`
}

// Validation adds locally committed recipe text only for human validations.
type Validation struct {
	epicplan.View
	*RecipeContent
}

type RecipeContent struct {
	Text  *string `json:"recipe_text"`
	Error *string `json:"recipe_error"`
}

func (r *Result) readEpic(root string) error {
	if r.Issue.Kind != "epic" {
		return nil
	}
	q, err := reviewwork.OpenProjection(root)
	if err != nil {
		return err
	}
	defer func() { _ = q.Close() }()
	e := &EpicPlan{}
	e.Plan, err = epicplan.PreviewWithSummaries(q, r.Issue.ID)
	if err != nil {
		return err
	}
	e.Approval, err = epicplan.Current(q, r.Issue.ID, root)
	if err != nil {
		return err
	}
	views, err := epiclanding.ValidationViews(q, root, r.Issue.ID)
	if err != nil {
		return err
	}
	e.PreApproval, err = epicrun.Current(q, root, r.Issue.ID)
	if err != nil {
		return err
	}
	e.Validations = []Validation{}
	for _, view := range views {
		v := Validation{View: view}
		if view.Verifier == "human" {
			recipe := readRecipe(root, view.Recipe)
			v.RecipeContent = &recipe
		}
		e.Validations = append(e.Validations, v)
	}
	r.EpicPlan = e
	return err
}

func (text textWriter) epic(e *EpicPlan) []string {
	if e == nil {
		return nil
	}
	a := e.Approval.State
	if e.Approval.ID != "" {
		a += " · " + e.Approval.Actor + " · " + e.Approval.At
	}
	lines := text.value("Approval", a)
	if v := e.PreApproval; v != nil {
		lines = append(lines, text.value("Pre-approval", v.State+" · "+v.Run.ID+" · "+v.Run.Branch+" · "+v.Run.Base.Commit)...)
		if len(v.Reapprovals) != 0 {
			a := v.Reapprovals[len(v.Reapprovals)-1]
			lines = append(lines, text.value("Re-approved", a.ID+" · "+a.Actor+" · "+a.At+" · "+a.Reason)...)
		}
		for _, change := range v.Changes {
			lines = append(lines, text.value("", change)...)
		}
		if v.Withdrawal != nil {
			lines = append(lines, text.value("Withdrawn", v.Withdrawal.Actor+" · "+v.Withdrawal.At+" · "+v.Withdrawal.Reason)...)
		}
	}
	lines = append(lines, "", indent+"VALIDATIONS")
	idWidth := 0
	for _, v := range e.Validations {
		idWidth = max(idWidth, display.VisibleWidth(v.ID))
	}
	for i, v := range e.Validations {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, text.validation(v, idWidth)...)
	}
	return lines
}

func (text textWriter) validation(v Validation, idWidth int) []string {
	state := "[" + cli.EscapeControlText(v.State) + "]"
	role := display.RoleNormal
	switch v.State {
	case "missing", "stale", "failed":
		role = display.RoleWarning
	}
	prefix := indent + text.renderer.Colorize(display.RoleLabel, display.PadRight(v.ID, idWidth)) + "  " +
		text.renderer.Colorize(role, state) + strings.Repeat(" ", max(len("[missing]")-display.VisibleWidth(state), 0)) + "  "
	claimIndent := display.VisibleWidth(prefix)
	continuation := strings.Repeat(" ", claimIndent)
	value := v.Claim + " · " + v.Verifier
	if v.Recipe != "" {
		value += " · " + v.Recipe
	}
	if v.Pass != nil {
		value += " · " + v.Pass.Commit
	}
	if len(v.Rounds) > 0 {
		value += " · rounds " + strings.Join(v.Rounds, ", ")
	}
	value += " · " + v.Timing()
	lines := []string{}
	width := text.rowWidth - claimIndent
	for _, line := range display.Wrap(cli.EscapeControlText(value), width, width, text.paths...) {
		lines = append(lines, prefix+line)
		prefix = continuation
	}
	if v.RecipeContent != nil && v.Error != nil {
		// Keep the diagnostic on one line, even for long paths.
		lines = append(lines, continuation+cli.EscapeControlText(v.Recipe+": recipe unavailable: "+*v.Error))
	}
	return lines
}
