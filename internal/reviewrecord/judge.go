package reviewrecord

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/waiverrecord"
)

// PersonCall is the first approval or hold for this hand-off. Historical
// observations could also supply a call.
// Its order comes from journal projection, never timestamps across tables.
type PersonCall struct {
	HandoffID string `json:"handoff_id"`
	Verdict   string `json:"verdict"`
	Actor     string `json:"actor"`
	Reason    string `json:"reason"`
	SourceID  string `json:"source_id"`
	At        string `json:"at"`
}

func FirstCall(conn Queryer, handoff string) (*PersonCall, error) {
	var installed int
	if err := conn.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='merge_calls'`).Scan(&installed); err != nil || installed == 0 {
		return nil, err
	}
	rows, err := conn.Query(`SELECT handoff_id,verdict,actor,reason,source_id,at FROM merge_calls WHERE handoff_id=?`, handoff)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var c PersonCall
	err = rows.Scan(&c.HandoffID, &c.Verdict, &c.Actor, &c.Reason, &c.SourceID, &c.At)
	return &c, err
}

// JudgeDue shares the frozen profile and fingerprint rules with ordinary
// review admission. A shadow round adds no review gate or finding.
func JudgeDue(conn Queryer, h handoffrecord.Record, fp Binding) (bool, error) {
	var state, raw string
	if err := conn.QueryRow(`SELECT status FROM issues WHERE id=?`, h.TaskID).Scan(&state); err != nil {
		return false, err
	}
	if state != "in_review" {
		return false, nil
	}
	if err := conn.QueryRow(`SELECT effective_json FROM policy_snapshots WHERE sequence=?`, h.PolicySnapshot).Scan(&raw); err != nil {
		return false, err
	}
	var p policy.Effective
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return false, err
	}
	w, err := waiverrecord.Current(conn, h.TaskID, fingerprint.Result{Algorithm: fp.Algorithm, Fingerprint: fp.Fingerprint})
	if err != nil {
		return false, err
	}
	if w.State == "current" {
		h.Lane = w.Decision.Binding.Lane
	}
	profiles, err := RequiredProfiles(h, p)
	if err != nil {
		return false, err
	}
	rounds, err := Read(conn, h.TaskID)
	if err != nil {
		return false, err
	}
	satisfied := map[string]bool{}
	for _, r := range rounds {
		if r.Stream == "judge" {
			current, err := JudgeCurrent(conn, r, h, fp)
			if err != nil || current {
				return false, err
			}
		}
		if r.Stream == "judge" || r.Binding.Algorithm != fp.Algorithm || r.Binding.Fingerprint != fp.Fingerprint {
			continue
		}
		satisfied[r.Stream] = true
		for _, profile := range profiles {
			satisfied[r.Stream] = satisfied[r.Stream] && slices.Contains(r.Profiles, profile)
		}
	}
	majors, err := OpenMajors(conn, h.TaskID)
	if err != nil {
		return false, err
	}
	separateRequired := h.Lane == "assured" && p.Lanes["assured"].SeparateReviewRequired()
	return len(majors) == 0 && (len(profiles) == 0 || satisfied["primary"]) && (!separateRequired || satisfied["separate"]), nil
}

func JudgeIndependent(conn Queryer, task, actor, session string) (bool, error) {
	return judgeIndependent(conn, task, actor, session, "")
}

// RecordedJudgeIndependent rechecks a recorded call against the current
// history, without treating the judge's own round as session reuse.
func RecordedJudgeIndependent(conn Queryer, judge Round) (bool, error) {
	return judgeIndependent(conn, judge.TaskID, judge.Reviewer.Actor, judge.Reviewer.SessionID, judge.ID)
}

func judgeIndependent(conn Queryer, task, actor, session, excludedRound string) (bool, error) {
	built, err := BuiltBy(conn, task, actor)
	if err != nil || built {
		return false, err
	}
	rounds, err := Read(conn, task)
	if err != nil {
		return false, err
	}
	for _, r := range rounds {
		if r.ID == excludedRound {
			continue
		}
		if r.Stream != "judge" && r.Reviewer.Actor == actor || session != "" && r.Reviewer.SessionID == session {
			return false, nil
		}
	}
	return true, nil
}

func admitJudge(conn Queryer, r Round, h handoffrecord.Record, _ policy.Effective) error {
	independent, err := JudgeIndependent(conn, r.TaskID, r.Reviewer.Actor, r.Reviewer.SessionID)
	if err != nil {
		return err
	}
	if !independent {
		return fmt.Errorf("judge must be independent of every builder and reviewer")
	}
	due, err := JudgeDue(conn, h, r.Binding)
	if err != nil {
		return err
	}
	if !due {
		return fmt.Errorf("judge requires satisfied reviews and no judge round for this hand-off")
	}
	if r.LaneRaise != nil {
		rank := map[string]int{"routine": 0, "standard": 1, "assured": 2}
		if rank[r.LaneRaise.Lane] <= rank[h.Lane] {
			return fmt.Errorf("judge may only recommend a lane raise")
		}
	}
	return nil
}

func VisibleRound(conn Queryer, r Round) (RoundView, error) {
	v := RoundView{Round: r, Findings: []FindingView{}}
	if r.Stream != "judge" {
		return v, nil
	}
	// The hand-off's immutable target determines visibility. A later
	// withdrawal or ordinary hand-off cannot change the published call.
	var runTask bool
	if err := conn.QueryRow(`SELECT json_extract(record_json,'$.target.run_id') IS NOT NULL FROM handoffs WHERE id=? AND task_id=?`, r.HandoffID, r.TaskID).Scan(&runTask); err != nil {
		return v, fmt.Errorf("read judge hand-off target: %w", err)
	}
	if runTask {
		return v, nil
	}
	call, err := firstJudgeCall(conn, r)
	if err != nil {
		return v, err
	}
	v.PersonCall = call
	if call == nil {
		v.Sealed = true
		v.Round = Round{ID: r.ID, TaskID: r.TaskID, HandoffID: r.HandoffID, Stream: "judge", Profiles: []string{"merge"}, Findings: []Finding{}}
	} else {
		agree := call.Verdict == r.Verdict
		v.Agrees = &agree
	}
	return v, nil
}

func (v RoundView) JudgeText() string {
	if v.Sealed {
		return "Judge call recorded and sealed"
	}
	if v.PersonCall == nil {
		message := fmt.Sprintf("Judge %s: %s", v.Verdict, v.Reason)
		if v.LaneRaise != nil {
			message += "; recommended lane " + v.LaneRaise.Lane + ": " + v.LaneRaise.Reason
		}
		return message
	}
	comparison := "disagree"
	if v.Agrees != nil && *v.Agrees {
		comparison = "agree"
	}
	message := fmt.Sprintf("Judge %s: %s; %s: %s (%s); calls %s", v.Verdict, v.Reason, v.PersonCall.Actor, v.PersonCall.Verdict, v.PersonCall.Reason, comparison)
	if v.LaneRaise != nil {
		message += "; recommended lane " + v.LaneRaise.Lane + " (shadow only): " + v.LaneRaise.Reason
	}
	return message
}

// JudgeViews retains direct hand-off currency without git. Inherited calls
// require the latest comparison objects to establish an unchanged fingerprint.
func JudgeViews(root string, conn Queryer, task string) ([]RoundView, error) {
	rounds, err := Read(conn, task)
	if err != nil {
		return nil, err
	}
	views := []RoundView{}
	for _, r := range rounds {
		if r.Stream != "judge" {
			continue
		}
		v, err := VisibleRound(conn, r)
		if err != nil {
			return nil, err
		}
		h, err := LatestHandoff(conn, task)
		if err != nil {
			return nil, err
		}
		var fp fingerprint.Result
		if r.HandoffID != h.ID {
			fp, _ = epicrun.ReviewFingerprint(root, conn, h.TaskID, h.Base, h.Head)
		}
		v.Current, err = JudgeCurrent(conn, r, h, Bind(fp))
		if err != nil {
			return nil, err
		}
		views = append(views, v)
	}
	return views, nil
}

func RoundSealed(conn Queryer, id string) (bool, error) {
	var raw string
	if err := conn.QueryRow(`SELECT record_json FROM review_rounds WHERE id=?`, id).Scan(&raw); err != nil {
		return false, err
	}
	var r Round
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return false, err
	}
	if r.Stream != "judge" {
		return false, nil
	}
	v, err := VisibleRound(conn, r)
	return v.Sealed, err
}

// LatestHold drives waiting display independently of the first-call comparison.
func LatestHold(conn Queryer, handoff string) (*PersonCall, error) {
	var c PersonCall
	err := conn.QueryRow(`SELECT handoff_id,actor,reason,id,at FROM merge_holds WHERE handoff_id=? ORDER BY rowid DESC LIMIT 1`, handoff).Scan(&c.HandoffID, &c.Actor, &c.Reason, &c.SourceID, &c.At)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	c.Verdict = "HOLD"
	return &c, err
}
