package epicrun

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/mbell-nzl/fid/internal/epicplan"
	"github.com/mbell-nzl/fid/internal/epicrecord"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/policy"
)

// CheckPathReturn attests the restriction read from both branches and the
// hand-off's policy. Its ID is the exact returned hand-off. It creates no
// review finding or judge call.
type CheckPathReturn struct {
	TaskID              string                `json:"task_id"`
	HandoffID           string                `json:"handoff_id"`
	Target              epicrecord.TaskTarget `json:"target"`
	Reason              string                `json:"reason"`
	CurrentBlockedPaths []string              `json:"current_blocked_paths"`
	TargetBlockedPaths  []string              `json:"target_blocked_paths"`
}

func frozenPolicy(q epicplan.Queryer, h handoffrecord.Record) (policy.Effective, error) {
	var raw string
	var p policy.Effective
	if err := q.QueryRow(`SELECT effective_json FROM policy_snapshots WHERE sequence=?`, h.PolicySnapshot).Scan(&raw); err != nil {
		return p, err
	}
	err := json.Unmarshal([]byte(raw), &p)
	return p, err
}

// PathProblem distinguishes a forbidden change to pre-approval itself from
// a check definition the first version must return for repair. The latter
// can be returned once. Unsupported changed paths are hard stops.
func PathProblem(q epicplan.Queryer, h handoffrecord.Record, run Permission, frozen policy.Effective, current, target []string) (reason string, hard bool, err error) {
	paths := h.Paths()
	repair, err := ReadRepair(q, h.TaskID)
	if err != nil {
		return "", false, err
	}
	if repair != nil {
		paths = policy.PathsFromBytes(h.RepairPathBytes)
	}
	reason, err = policy.EpicPathProblem(paths, policy.JoinEpicPaths(run.ProtectedPaths, frozen.EpicProtectedPaths))
	if err != nil || reason != "" {
		return reason, true, err
	}
	if repair != nil {
		if doc := RestrictedPlanDocument(run, paths); doc != "" {
			return fmt.Sprintf("epic update repair changes approved plan document %q", doc), true, nil
		}
	}
	reason, err = policy.EpicPathProblem(paths, policy.JoinEpicPaths(frozen.EpicBlockedPaths(), current, target))
	if reason != "" {
		reason = "check definition: " + reason
	}
	return reason, false, err
}

// ReadPathProblem uses only the trusted default policy and the restrictions
// from the epic comparison branch. Neither a proposed branch nor a working
// tree can remove a restriction.
func ReadPathProblem(q epicplan.Queryer, root string, run Permission, h handoffrecord.Record) (*CheckPathReturn, bool, error) {
	if !run.Target().Equal(h.Target) {
		return nil, false, fmt.Errorf("hand-off does not belong to the current epic run")
	}
	frozen, err := frozenPolicy(q, h)
	if err != nil {
		return nil, false, err
	}
	loaded, err := policy.Load(root)
	if err != nil {
		return nil, false, err
	}
	source, err := policy.ComparisonSource(root, run.Target())
	if err != nil {
		return nil, false, err
	}
	target, err := policy.EpicBlockedPathsAt(root, source)
	if err != nil {
		return nil, false, err
	}
	current := loaded.Effective.EpicBlockedPaths()
	reason, hard, err := PathProblem(q, h, run, frozen, current, target)
	if err != nil || reason == "" {
		return nil, hard, err
	}
	return &CheckPathReturn{TaskID: h.TaskID, HandoffID: h.ID, Target: *h.Target, Reason: reason, CurrentBlockedPaths: current, TargetBlockedPaths: target}, hard, nil
}

func LatestCheckPathReturn(q epicplan.Queryer, task string, target epicrecord.TaskTarget) (*CheckPathReturn, error) {
	var installed bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='epic_check_path_returns')`).Scan(&installed); err != nil || !installed {
		return nil, err
	}
	var raw string
	err := q.QueryRow(`SELECT record_json FROM epic_check_path_returns WHERE task_id=? AND epic_run_id=? ORDER BY rowid DESC LIMIT 1`, task, target.RunID).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r CheckPathReturn
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func ValidateCheckPathReturn(q epicplan.Queryer, run Permission, h handoffrecord.Record, r CheckPathReturn) error {
	if r.TaskID != h.TaskID || r.HandoffID != h.ID || !r.Target.Equal(h.Target) || !r.Target.Equal(run.Target()) || !slices.IsSorted(r.CurrentBlockedPaths) || !slices.IsSorted(r.TargetBlockedPaths) || len(r.CurrentBlockedPaths) == 0 || len(r.TargetBlockedPaths) == 0 {
		return fmt.Errorf("check path return differs from the current run hand-off")
	}
	prior, err := LatestCheckPathReturn(q, h.TaskID, r.Target)
	if err != nil {
		return err
	}
	if prior != nil {
		return fmt.Errorf("check definition already returned once")
	}
	frozen, err := frozenPolicy(q, h)
	if err != nil {
		return err
	}
	reason, hard, err := PathProblem(q, h, run, frozen, r.CurrentBlockedPaths, r.TargetBlockedPaths)
	if err != nil {
		return err
	}
	if hard || reason == "" || reason != r.Reason {
		return fmt.Errorf("check path return requires a matching check definition restriction")
	}
	return nil
}

// ReturnedCheckPath supplies the recorded restriction to the builder until
// the returned hand-off is superseded, including after a restart.
func ReturnedCheckPath(q epicplan.Queryer, task string, target epicrecord.TaskTarget) (*CheckPathReturn, error) {
	r, err := LatestCheckPathReturn(q, task, target)
	if err != nil || r == nil {
		return nil, err
	}
	h, err := handoffrecord.Latest(q, task)
	if err != nil {
		return nil, err
	}
	if h.ID != r.HandoffID || !target.Equal(h.Target) {
		return nil, nil
	}
	return r, nil
}
