package mergerecord

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/policy"
)

// CIFailure identifies a failed required check on a handed-off head.
type CIFailure struct {
	HandoffID string `json:"handoff_id"`
	Head      string `json:"head"`
	Check     string `json:"check"`
	RunID     int64  `json:"run_id"`
	Attempt   int64  `json:"attempt"`
	URL       string `json:"url"`
}

// CIReturn is an observation, attributed to its recorder. The trusted
// effective policy at recording time is kept for offline admission.
type CIReturn struct {
	CIFailure
	ID     string           `json:"id"`
	TaskID string           `json:"task_id"`
	Actor  string           `json:"actor"`
	At     string           `json:"at"`
	Policy policy.Effective `json:"policy"`
	Source policy.Source    `json:"source"`
}

var jobLinkSuffix = regexp.MustCompile(`^/jobs?/[1-9][0-9]*$`)
var legacyJobLinkSuffix = regexp.MustCompile(`^/jobs/[1-9][0-9]*$`)

func (f CIFailure) Validate(h handoffrecord.Record) error {
	if f.HandoffID != h.ID || f.Head != h.Head || !shaPattern.MatchString(f.Head) {
		return fmt.Errorf("CI failure must name the latest hand-off and its exact head")
	}
	if f.RunID < 1 || f.Attempt < 1 || strings.TrimSpace(f.Check) == "" {
		return fmt.Errorf("CI failure requires a check, positive run and attempt")
	}
	pr, err := github.ParsePRURL(h.PR)
	if err != nil {
		return err
	}
	if !f.validRunLink(pr.Repository) {
		return fmt.Errorf("CI failure link must name the hand-off repository's run or job")
	}
	return nil
}

func (f CIFailure) validRunLink(repo github.Repository) bool {
	link, err := url.Parse(f.URL)
	if err != nil || !strings.EqualFold(link.Scheme, "https") || !strings.EqualFold(link.Host, "github.com") || link.User != nil {
		return false
	}
	path := strings.ToLower(link.EscapedPath())
	run := fmt.Sprintf("/%s/actions/runs/%d", repo.String(), f.RunID)
	if suffix, found := strings.CutPrefix(path, run); found && (suffix == "" || suffix == fmt.Sprintf("/attempts/%d", f.Attempt) || jobLinkSuffix.MatchString(suffix)) {
		return true
	}
	// The Actions REST job examples also use /runs/{run}/jobs/{job}.
	legacy := fmt.Sprintf("/%s/runs/%d", repo.String(), f.RunID)
	suffix, found := strings.CutPrefix(path, legacy)
	return found && legacyJobLinkSuffix.MatchString(suffix)
}

func (r CIReturn) Validate(h handoffrecord.Record) error {
	if err := r.CIFailure.Validate(h); err != nil {
		return err
	}
	if r.TaskID != h.TaskID || r.ID == "" || !policy.Allows(r.Actor, policy.WorkSet) || r.At < h.At {
		return fmt.Errorf("CI return identity, actor or time does not match hand-off")
	}
	if err := validateTimes(r.At); err != nil {
		return err
	}
	if !strings.HasPrefix(r.Source.Ref, "origin/") || r.Source.Ref == "origin/" || r.Source.Ref == "origin/HEAD" || !shaPattern.MatchString(r.Source.Commit) {
		return fmt.Errorf("CI return requires the trusted default-branch policy source")
	}
	if err := r.Policy.ValidateRecorded(); err != nil {
		return err
	}
	if !slices.Contains(r.Policy.RequiredGitHubChecks, r.Check) {
		return fmt.Errorf("CI failure must name a required GitHub check")
	}
	return nil
}

// ExistingCIReturn also recognizes the same failed attempt after an unchanged
// hand-off, so the loop cannot charge it to the cap a second time.
func ExistingCIReturn(conn Reader, task string, f CIFailure) (string, error) {
	var id string
	err := conn.QueryRow(`SELECT id FROM ci_rework_returns WHERE task_id=?
 AND json_extract(record_json,'$.head')=? AND json_extract(record_json,'$.run_id')=?
 AND json_extract(record_json,'$.attempt')=? AND json_extract(record_json,'$.check')=?`,
		task, f.Head, f.RunID, f.Attempt, f.Check).Scan(&id)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return id, err
}

// LatestCIFailure follows the latest hand-off, including after a replacement
// hold. A subsequent hand-off ends this guidance.
func LatestCIFailure(conn Reader, task string) (*CIFailure, error) {
	var raw string
	err := conn.QueryRow(`SELECT record_json FROM ci_rework_returns WHERE task_id=?
 AND handoff_id=(SELECT id FROM handoffs WHERE task_id=? ORDER BY rowid DESC LIMIT 1)`, task, task).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r CIReturn
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, fmt.Errorf("decode CI return: %w", err)
	}
	return &r.CIFailure, nil
}

func CIFailureCount(conn Reader, task string) (int, error) {
	var count int
	err := conn.QueryRow(`SELECT count(*) FROM ci_rework_returns WHERE task_id=?`, task).Scan(&count)
	return count, err
}
