package status

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/mbell-nzl/fid/internal/decisionview"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/mergerecord"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
	"github.com/mbell-nzl/fid/internal/usagerecord"
)

// MergedTask describes a recorded merge, independently of task completion.
type MergedTask struct {
	Attribution string  `json:"attribution,omitempty"`
	Automatic   bool    `json:"automatic,omitempty"`
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Summary     *string `json:"summary"`
	Lane        string  `json:"lane"`
	PRNumber    int64   `json:"pr_number"`
	PRURL       string  `json:"pr_url"`
	MergedAt    string  `json:"merged_at"`
	JudgeCall   *string `json:"judge_call"`
	JudgeAgrees *bool   `json:"judge_agrees"`
	JudgeSealed bool    `json:"judge_sealed,omitempty"`
	HoldCount   int     `json:"hold_count"`
	ReworkCount int     `json:"rework_count"`
	Tokens      *int64  `json:"tokens"`
	Done        bool    `json:"done"`
	DoneState   string  `json:"done_state"`
	mergedAt    time.Time
}

func (result *Result) readMerged(q reviewrecord.Queryer, options Options) error {
	start, window, err := mergedWindow(options.Since, options.Now)
	if err != nil {
		return err
	}
	result.MergedSince, result.mergedWindow, result.Merged = start, window, []MergedTask{}
	candidates, err := readMergedCandidates(q, start, options.Now)
	if err != nil {
		return err
	}
	for _, c := range candidates {
		if err := c.task.readDetails(options.WorkspaceRoot, q, c.merge); err != nil {
			var failure *fingerprint.Failure
			if !errors.As(err, &failure) {
				return fmt.Errorf("merged task %s: %w", c.task.ID, err)
			}
			result.Warnings = append(result.Warnings, ApprovalUnavailableWarning(c.task.ID, err))
		}
		result.Merged = append(result.Merged, c.task)
	}
	slices.SortFunc(result.Merged, func(a, b MergedTask) int {
		if (a.HoldCount > 0) != (b.HoldCount > 0) {
			if a.HoldCount > 0 {
				return -1
			}
			return 1
		}
		if order := b.mergedAt.Compare(a.mergedAt); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return nil
}

type mergedCandidate struct {
	task  MergedTask
	merge mergerecord.Merge
}

// Pick each task's latest durable merge before applying the time window.
func readMergedCandidates(q reviewrecord.Queryer, start, now time.Time) ([]mergedCandidate, error) {
	rows, err := q.Query(`SELECT i.id,i.title,i.summary,i.status,m.record_json FROM issues i JOIN merge_observations m ON m.task_id=i.id WHERE i.kind='task' AND m.rowid=(SELECT max(rowid) FROM merge_observations WHERE task_id=i.id)`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	candidates := []mergedCandidate{}
	for rows.Next() {
		var c mergedCandidate
		var raw string
		if err := rows.Scan(&c.task.ID, &c.task.Title, &c.task.Summary, &c.task.DoneState, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &c.merge); err != nil {
			return nil, err
		}
		if err := c.merge.Validate(); err != nil {
			return nil, err
		}
		at, err := time.Parse(time.RFC3339, c.merge.MergedAt)
		if err != nil {
			return nil, err
		}
		if at.Before(start) || at.After(now) {
			continue
		}
		c.task.mergedAt, c.task.MergedAt = at, c.merge.MergedAt
		candidates = append(candidates, c)
	}
	return candidates, rows.Err()
}

func (task *MergedTask) readDetails(root string, q reviewrecord.Queryer, merge mergerecord.Merge) error {
	h, err := decisionview.ReadMergedHandoff(q, merge)
	if err != nil {
		return err
	}
	merge, err = mergerecord.ResolveAttribution(q, merge)
	if err != nil {
		return err
	}
	task.Automatic, task.Attribution = merge.Automatic, merge.Kind()
	task.Lane, task.PRNumber, task.PRURL = h.Lane, merge.Number, merge.PR
	task.Done = task.DoneState == "done"
	if !task.Done {
		state, err := mergerecord.ReadReviewState(q, task.ID)
		if err != nil {
			return err
		}
		if state != nil && state.Summary() != "" {
			task.DoneState = state.Summary()
		}
	}
	if err := q.QueryRow(`SELECT count(*) FROM merge_holds WHERE task_id=? AND at<=?`, task.ID, merge.MergedAt).Scan(&task.HoldCount); err != nil {
		return err
	}
	rounds, err := reviewrecord.Read(q, task.ID)
	if err != nil {
		return err
	}
	task.ReworkCount, err = mergerecord.CIFailureCount(q, task.ID)
	if err != nil {
		return err
	}
	for _, r := range rounds {
		if r.Verdict == "CHANGES" {
			task.ReworkCount++
		}
	}
	if err := task.readJudge(root, q, h, rounds); err != nil {
		return err
	}
	task.Tokens, err = mergedTokens(q, task.ID)
	if err != nil {
		return err
	}
	lane, err := mergedLane(root, q, h, task.Done)
	if err == nil {
		task.Lane = lane
	}
	return err
}

func (task *MergedTask) readJudge(root string, q reviewrecord.Queryer, h handoffrecord.Record, rounds []reviewrecord.Round) error {
	// A direct round needs no Git evidence, even if earlier rounds exist.
	for _, r := range rounds {
		if r.Stream == "judge" && r.HandoffID == h.ID {
			return task.setJudge(q, r)
		}
	}
	var fp reviewrecord.Binding
	for _, r := range rounds {
		if r.Stream != "judge" || r.Binding.Algorithm == "" {
			continue
		}
		if fp.Algorithm == "" {
			computed, err := fingerprint.Compute(root, h.Base, h.Head)
			if err != nil {
				return err
			}
			fp = reviewrecord.Bind(computed)
		}
		current, err := reviewrecord.JudgeCurrent(q, r, h, fp)
		if err != nil {
			return err
		}
		if !current {
			continue
		}
		return task.setJudge(q, r)
	}
	return nil
}

func (task *MergedTask) setJudge(q reviewrecord.Queryer, r reviewrecord.Round) error {
	view, err := reviewrecord.VisibleRound(q, r)
	if err != nil {
		return err
	}
	task.JudgeSealed = view.Sealed
	if !view.Sealed {
		task.JudgeCall, task.JudgeAgrees = &view.Verdict, view.Agrees
	}
	return nil
}

func mergedTokens(q reviewrecord.Queryer, task string) (*int64, error) {
	rows, err := q.Query(`SELECT record_json FROM usage_sessions WHERE task_id=? ORDER BY rowid`, task)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var total *int64
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r usagerecord.Record
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, err
		}
		if err := r.Validate(); err != nil {
			return nil, err
		}
		if total == nil {
			total = new(int64)
		}
		if *total > math.MaxInt64-r.Counts.Total {
			return nil, fmt.Errorf("task usage total exceeds signed 64-bit range")
		}
		*total += r.Counts.Total
	}
	return total, rows.Err()
}
