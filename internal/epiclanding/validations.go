package epiclanding

import (
	"strings"

	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/policy"
)

// ValidationViews retains the ordinary result history and applies exact-head
// currency for a pre-approved run. Commit ancestry cannot make a landing
// result current for a later head.
func ValidationViews(q epicplan.Queryer, root, epic string) ([]epicplan.View, error) {
	views, err := epicplan.Views(q, epic, root)
	if err != nil {
		return nil, err
	}
	run, err := epicrun.Current(q, root, epic)
	if err != nil || run == nil || run.State == "withdrawn" {
		return views, err
	}
	var binding *epicrecord.LandingBinding
	var effective policy.Effective
	if run.State == "current" {
		b, err := Binding(q, root, epicrun.Approved(run.Run, run.Reapprovals))
		if loaded, loadErr := policy.Load(root); err == nil && loadErr == nil && loaded.Source.Commit == b.Base {
			binding, effective = &b, loaded.Effective
		}
	}
	return views, ApplyValidationCurrency(views, binding, effective, root)
}

// ApplyValidationCurrency uses an already observed landing binding and policy.
// A report can use the same observations for checks, reviews and validations.
func ApplyValidationCurrency(views []epicplan.View, binding *epicrecord.LandingBinding, effective policy.Effective, root string) error {
	for i := range views {
		v := &views[i]
		if v.Pass == nil {
			continue
		}
		v.State = "stale"
		p := v.Pass
		if binding != nil && p.Landing != nil && *p.Landing == *binding && p.Generation == v.Generation && v.AfterLanding == "" {
			if name, check := strings.CutPrefix(v.Verifier, "check:"); check {
				definition, ok := effective.Checks[name]
				if !ok || p.Definition == nil || checkrecord.Digest(*p.Definition) != checkrecord.Digest(checkrecord.DefinitionFor(definition)) {
					continue
				}
			}
			v.State = "failed"
			if p.Outcome == "passed" {
				if p.Check != nil {
					available, err := kept(root, p.Check)
					if err != nil {
						return err
					}
					if !available {
						v.State = "stale"
						continue
					}
				}
				v.State = "current"
			}
		}
	}
	return nil
}
