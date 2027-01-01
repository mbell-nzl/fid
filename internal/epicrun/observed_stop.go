package epicrun

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/policy"
)

const MainCIRed = "main-ci-red"
const HistoryViolation = "history-violation"
const RestrictedUpdate = "restricted-update"

// ObservedStop preserves a refusal based on external observations, whose
// facts might no longer be available after a fetch, rerun or restart.
type ObservedStop struct {
	ID         string               `json:"id"`
	RunID      string               `json:"run_id"`
	ApprovalID string               `json:"approval_id"`
	Repository string               `json:"repository"`
	Default    policy.Source        `json:"default"`
	Epic       policy.Source        `json:"epic"`
	Kind       string               `json:"kind"`
	Reason     string               `json:"reason"`
	CI         []github.WorkflowRun `json:"ci,omitempty"`
	Conflict   *UpdateConflict      `json:"conflict,omitempty"`
	Actor      string               `json:"actor"`
	At         string               `json:"at"`
}

var stopOID = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// Validate checks the approval that was in force when the observation was
// made. A later approval of the same run does not erase external failures.
func (s ObservedStop) Validate(run Record, history []Reapproval) error {
	approved := Approved(run, nil)
	if s.ApprovalID != run.ID {
		index := slices.IndexFunc(history, func(a Reapproval) bool {
			return a.RunID == run.ID && a.ID == s.ApprovalID
		})
		if index < 0 {
			return fmt.Errorf("epic stop approval is not recorded for the run")
		}
		approved = Approved(run, history[:index+1])
	}
	if s.ID == "" || s.RunID != run.ID || s.Repository != run.Repository || s.Default.Ref != run.Base.Ref || s.Epic.Ref != "origin/"+run.Branch || !stopOID.MatchString(s.Default.Commit) || !stopOID.MatchString(s.Epic.Commit) || !policy.Allows(s.Actor, policy.WorkSet) || strings.TrimSpace(s.Reason) == "" {
		return fmt.Errorf("epic stop differs from the current run or has incomplete observations")
	}
	if s.Kind != RestrictedUpdate && s.Conflict != nil {
		return fmt.Errorf("unexpected update conflict evidence")
	}
	switch s.Kind {
	case MainCIRed:
		repo, err := github.ParseOrigin("https://github.com/" + s.Repository)
		if err != nil {
			return err
		}
		ci, err := github.ValidateDefaultCI(repo, strings.TrimPrefix(s.Default.Ref, "origin/"), s.Default.Commit, s.CI)
		if err != nil {
			return err
		}
		if ci.Verdict != github.NotGreen || s.Reason != (&github.DefaultCIRed{CI: ci}).Error() {
			return fmt.Errorf("epic default CI stop requires a completed non-green workflow")
		}
	case HistoryViolation:
		if len(s.CI) != 0 {
			return fmt.Errorf("history stop cannot carry CI evidence")
		}
	case RestrictedUpdate:
		if s.Conflict == nil || len(s.CI) != 0 || s.Default.Commit == s.Epic.Commit {
			return fmt.Errorf("restricted update stop requires conflicting update evidence")
		}
		reason, err := s.Conflict.Problem(approved)
		if err != nil {
			return err
		}
		if reason == "" || reason != s.Reason {
			return fmt.Errorf("restricted update stop requires a matching path restriction")
		}
	default:
		return fmt.Errorf("unknown epic stop kind %q", s.Kind)
	}
	return nil
}

// ActiveObservedStop reads the oldest unresolved external refusal. Earlier
// archives have no stop storage and cannot contain these events.
func ActiveObservedStop(q epicplan.Queryer, runID string) (*ObservedStop, error) {
	return ActiveObservedStopOfKind(q, runID, "")
}

// ActiveObservedStopOfKind selects the oldest unresolved stop of the given
// kind (or any kind if empty). A CI clear must address CI evidence even if
// a concurrent history violation also stops the run.
func ActiveObservedStopOfKind(q epicplan.Queryer, runID, kind string) (*ObservedStop, error) {
	var installed bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='epic_run_stops')`).Scan(&installed); err != nil || !installed {
		return nil, err
	}
	var raw, id string
	err := q.QueryRow(`SELECT s.record_json,s.id FROM epic_run_stops s
 LEFT JOIN epic_run_stop_clears c ON c.stop_id=s.id
 WHERE s.epic_run_id=? AND c.stop_id IS NULL AND (?='' OR json_extract(s.record_json,'$.kind')=?)
 ORDER BY s.rowid LIMIT 1`, runID, kind, kind).Scan(&raw, &id)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var stop ObservedStop
	if err := json.Unmarshal([]byte(raw), &stop); err != nil {
		return nil, err
	}
	if stop.ID != id || stop.RunID != runID || (stop.Kind != MainCIRed && stop.Kind != HistoryViolation && stop.Kind != RestrictedUpdate) {
		return nil, fmt.Errorf("invalid recorded epic stop %s", id)
	}
	if stop.Kind == MainCIRed {
		repo, err := github.ParseOrigin("https://github.com/" + stop.Repository)
		if err != nil {
			return nil, err
		}
		ci, err := github.ValidateDefaultCI(repo, strings.TrimPrefix(stop.Default.Ref, "origin/"), stop.Default.Commit, stop.CI)
		if err != nil {
			return nil, err
		}
		if ci.Verdict != github.NotGreen {
			return nil, fmt.Errorf("recorded epic CI stop %s has no failed workflow", id)
		}
	}
	return &stop, nil
}

func (s ObservedStop) View(run Permission) *Stop {
	if s.Kind == MainCIRed {
		ci := github.EvaluateCI(s.Default.Commit, s.CI)
		if len(ci.NotGreen) > 0 {
			failed := ci.NotGreen[0]
			return &Stop{Summary: fmt.Sprintf("default branch CI is not green at %s (%s run %d attempt %d: %s), so restore green CI and have a person clear the stop %s.", s.Default.Commit, failed.Name, failed.ID, failed.Attempt, failed.Conclusion, s.ID), Action: clearCIAction}
		}
		return &Stop{Summary: fmt.Sprintf("default branch CI stop %s has unreadable failure evidence and needs a person's attention.", s.ID), Action: clearCIAction}
	}
	if s.Kind == RestrictedUpdate {
		return &Stop{Summary: fmt.Sprintf("epic update from %s into %s: %s, so withdraw the run to resolve the restricted conflict.", s.Default.Commit, s.Epic.Commit, s.Reason), Action: withdrawAction(run)}
	}
	return &Stop{Summary: s.Reason + ", then withdraw the run to resolve the unaccounted history.", Action: withdrawAction(run)}
}
