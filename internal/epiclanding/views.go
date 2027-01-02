package epiclanding

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/epicmerge"
	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/epicreview"
	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/policy"
)

type View struct {
	Record
	Current bool `json:"current"`
}

type ValidationNeed struct {
	ID       string `json:"id"`
	Verifier string `json:"verifier"`
	State    string `json:"state"`
}

type Evidence struct {
	State              string                     `json:"state"`
	Binding            *epicrecord.LandingBinding `json:"binding,omitempty"`
	RequiredChecks     []string                   `json:"required_checks"`
	MissingChecks      []string                   `json:"missing_checks"`
	MissingValidations []ValidationNeed           `json:"missing_validations"`
	CICurrent          bool                       `json:"ci_current"`
	Records            []View                     `json:"records"`
	RepairID           string                     `json:"repair_id,omitempty"`
	WholeReview        *epicreview.Page           `json:"whole_review,omitempty"`
}

func notDue() Evidence {
	return Evidence{State: "not-due", RequiredChecks: []string{}, MissingChecks: []string{}, MissingValidations: []ValidationNeed{}, Records: []View{}}
}

func ReadRecords(q epicplan.Queryer, runID string) ([]View, error) {
	rows, err := q.Query(`SELECT record_json FROM epic_landing_evidence WHERE epic_run_id=? ORDER BY rowid`, runID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	records := []View{}
	for rows.Next() {
		var raw string
		var r View
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &r.Record); err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, rows.Err()
}

// Plan reads the run's current landing requirements without granting any
// merge permission. A run can collect evidence only at a finished task
// boundary once its branch contains the fetched default tip.
func Plan(q epicplan.Queryer, root, epic, runID string) (Evidence, error) {
	run, err := epicrun.RequireCurrent(q, root, epic, runID)
	if err != nil {
		return Evidence{}, err
	}
	finished, err := epicmerge.UpdateSlot(q, run)
	if err != nil {
		// Busy is expected while builders or reviewers still own work.
		if _, busy := err.(*epicrun.UpdateBusy); busy {
			return notDue(), nil
		}
		return Evidence{}, err
	}
	if !finished {
		return notDue(), nil
	}
	main, err := policy.DefaultSource(root)
	if err != nil {
		return Evidence{}, err
	}
	target, err := policy.ComparisonSource(root, run.Target())
	if err != nil {
		return Evidence{}, err
	}
	needed, err := epicmerge.UpdateNeeded(root, target.Commit, main.Commit)
	if err != nil {
		return Evidence{}, err
	}
	if needed {
		return notDue(), nil
	}
	b, err := Binding(q, root, run)
	if err != nil {
		return Evidence{}, err
	}
	return Read(q, root, runID, &b)
}

// Read keeps historical receipts readable when no current binding is
// available. Only the most recent applicable observation of each kind counts.
func Read(q epicplan.Queryer, root, runID string, binding *epicrecord.LandingBinding) (Evidence, error) {
	e := notDue()
	e.Binding = binding
	records, err := ReadRecords(q, runID)
	if err != nil {
		return e, err
	}
	e.Records = records
	if binding == nil {
		return e, nil
	}
	loaded, err := policy.Load(root)
	if err != nil {
		return e, err
	}
	if loaded.Source.Commit != binding.Base {
		return e, fmt.Errorf("default branch changed while reading landing evidence")
	}
	paths, err := policy.ChangedPaths(root, binding.Base, binding.Head)
	if err != nil {
		return e, err
	}
	e.RequiredChecks, err = policy.Required(loaded.Effective, "assured", binding.EpicID, paths)
	if err != nil {
		return e, err
	}
	latest, ci := latestObservations(e.Records, *binding, loaded.Effective)
	for _, name := range e.RequiredChecks {
		i, ok := latest[name]
		if !ok {
			e.MissingChecks = append(e.MissingChecks, name)
			continue
		}
		e.Records[i].Current = true
		available, err := kept(root, &e.Records[i].Check.Result)
		if err != nil {
			return e, err
		}
		if !available {
			e.MissingChecks = append(e.MissingChecks, name)
		}
	}
	if ci >= 0 && slices.Equal(policy.PathsFromBytes(e.Records[ci].Requirements.Paths), paths) {
		e.CICurrent = true
		e.Records[ci].Current = true
	}
	views, err := epicplan.Views(q, binding.EpicID, root)
	if err != nil {
		return e, err
	}
	if err := ApplyValidationCurrency(views, binding, loaded.Effective, root); err != nil {
		return e, err
	}
	for _, v := range views {
		if v.AfterLanding == "" && v.State != "current" {
			e.MissingValidations = append(e.MissingValidations, ValidationNeed{ID: v.ID, Verifier: v.Verifier, State: v.State})
		}
	}
	profiles, err := epicreview.RequiredProfiles(paths, loaded.Effective)
	if err != nil {
		return e, err
	}
	page, err := epicreview.ReadPage(q, root, *binding, profiles)
	if err != nil {
		return e, err
	}
	e.WholeReview = &page
	e.State = "collect"
	if len(e.MissingChecks) == 0 && len(e.MissingValidations) == 0 && e.CICurrent {
		e.State = "complete"
	}
	return e, nil
}

// latestObservations selects matching exact-binding receipts under the observed policy.
func latestObservations(records []View, binding epicrecord.LandingBinding, effective policy.Effective) (map[string]int, int) {
	latest := map[string]int{}
	ci := -1
	digest := effective.Digest()
	for i := range records {
		r := &records[i]
		if r.Binding != binding {
			continue
		}
		if r.Check != nil {
			definition, ok := effective.Checks[r.Check.Name]
			if ok && checkrecord.Digest(r.Check.Definition) == checkrecord.Digest(checkrecord.DefinitionFor(definition)) {
				latest[r.Check.Name] = i
			}
		} else if r.CI != nil && r.Requirements != nil && r.Requirements.PolicyDigest == digest && slices.Equal(r.CI.RequiredChecks, effective.RequiredGitHubChecks) {
			ci = i
		}
	}
	return latest, ci
}
