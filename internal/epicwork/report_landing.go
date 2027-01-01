package epicwork

import (
	"strings"

	"github.com/mbell-nzl/fid/internal/epiclanding"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
)

func (r *reportReader) reportLandingEvidence(run *epicrun.View) error {
	var binding *epicrecord.LandingBinding
	if run.State == "current" {
		b, err := epiclanding.Binding(r.conn, r.root, epicrun.Approved(run.Run, run.Reapprovals))
		if err == nil {
			binding = &b
		}
	}
	e, err := epiclanding.Read(r.conn, r.root, run.Run.ID, binding)
	if err != nil {
		return err
	}
	for _, v := range e.Records {
		state := "stale"
		if binding == nil {
			state = "currency unavailable"
		} else if v.Current {
			state = "current for observed head"
		}
		if c := v.Check; c != nil {
			r.add(reportChecks, "", "whole epic · %s · %s · %s · %s · receipt counts: %t · %s", c.Name, v.ID, v.Binding.Head, c.Result.Outcome, c.Result.Counts, state)
		} else if ci := v.CI; ci != nil {
			r.add(reportCI, "", "whole epic · %s · %s · %s · run %d attempt %d · tested tree %s · %s", v.ID, v.Binding.Head, ci.PR, ci.Result.RunID, ci.Result.Attempt, ci.Result.Tree, state)
		}
	}
	if binding == nil {
		if len(e.Records) != 0 {
			r.add(reportChecks, "", "whole-epic landing evidence needs a current approval, completed epic branch and fetched tips")
		}
		return nil
	}
	if len(e.MissingChecks) > 0 {
		r.add(reportChecks, "", "whole epic · counting passes needed for %s · %s", binding.Head, strings.Join(e.MissingChecks, ", "))
	}
	if !e.CICurrent {
		r.add(reportCI, "", "whole epic · draft CI evidence needed for %s", binding.Head)
	}
	return nil
}
