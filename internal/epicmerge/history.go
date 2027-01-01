package epicmerge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/epicrun"
	"github.com/mbell-nzl/fid/internal/github"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

// BranchHistory binds the branch accounting to exact fetched tips and the
// ledger snapshot that supplied its merge receipts and task PRs. The remote
// gate must confirm both tips and inspect the remaining PRs before use.
// HistoryError reports a positively identified unaccounted change, rather
// than an unavailable observation. It warrants a durable run stop.
type HistoryError struct {
	Message string
	// Wrong-target PR observations are independent of tracking tips and
	// cannot be accounted for by a merge receipt into the epic branch.
	WrongTargetPR bool
}

func (e *HistoryError) Error() string { return e.Message }
func historyErrorf(format string, args ...any) error {
	return &HistoryError{Message: fmt.Sprintf(format, args...)}
}

type BranchHistory struct {
	RunID, ApprovalID, Start, Repository string
	Default, Epic                        policy.Source
	Merges                               []recordedMerge
	Handoffs                             []taskHandoff
	CheckedHeads                         []taskHead
	CountedPRs                           []string
	Repairs                              map[string]epicrun.Update
}

// A verified merge receipt identifies the task as well as its Git object.
type recordedMerge struct {
	github.CommitFacts
	TaskID string
	Main   string
	Clean  bool
}

// Historical hand-offs can have older check-evidence formats. Branch
// accounting requires their recorded identities and comparison only.
type taskHandoff struct {
	handoffrecord.View
	TaskID string `json:"task_id"`
}

type taskHead struct {
	TaskID, Commit string
}

// CaptureBranchHistory reads the receipts and accounts for the first-parent
// line from the original run base. Every accepted merge contributes exactly
// one commit in order. Call AccountMain on this snapshot outside the ledger
// lock, then compare against a fresh capture before using the result.
// Updates from main and whole-epic fixes will extend the recorded merge list
// when their receipts are introduced.
func CaptureBranchHistory(q reviewrecord.Queryer, root string, run epicrun.Permission, main, epic policy.Source) (BranchHistory, error) {
	h := BranchHistory{RunID: run.ID, ApprovalID: run.ApprovalID, Start: run.Base.Commit, Repository: run.Repository, Default: main, Epic: epic}
	if main.Ref != run.Base.Ref || epic.Ref != "origin/"+run.Branch || !oid.MatchString(main.Commit) || !oid.MatchString(epic.Commit) || !oid.MatchString(h.Start) {
		return h, fmt.Errorf("epic run %s has unavailable or different branch identities; fetch both branches", run.ID)
	}
	shallow, err := historyGit(root, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return h, err
	}
	if shallow != "false" {
		return h, fmt.Errorf("epic run %s requires complete Git history; fetch both branches", run.ID)
	}
	if err := h.readMerges(q); err != nil {
		return h, err
	}
	if err := h.accountEpic(root); err != nil {
		return h, err
	}
	repairs, err := epicrun.Repairs(q, run.ID)
	if err != nil {
		return h, err
	}
	h.Repairs = map[string]epicrun.Update{}
	for _, repair := range repairs {
		h.Repairs[repair.RepairID] = repair.Update
	}
	members, err := coveredTaskIDs(run, repairs)
	if err != nil {
		return h, err
	}
	if err := h.readHandoffs(q, run, members); err != nil {
		return h, err
	}
	if err := h.readCheckedHeads(q, run, members); err != nil {
		return h, err
	}
	return h, nil
}

func (h *BranchHistory) readMerges(q reviewrecord.Queryer) error {
	receipts, err := RunReceipts(q, h.RunID)
	if err != nil {
		return err
	}
	for _, r := range receipts {
		o := r.Observation
		if o == nil {
			return fmt.Errorf("epic merge attempt %s awaits GitHub observation; reconcile the run", r.Attempt.ID)
		}
		if o.State == "CLOSED" {
			return fmt.Errorf("epic merge attempt %s closed without merging; reconcile the run", r.Attempt.ID)
		}
		if !o.InEpic || o.Validate(r.Attempt) != nil || !o.Matches(r.Attempt) {
			return fmt.Errorf("epic merge attempt %s requires reconciliation (commit %s)", r.Attempt.ID, o.Commit.SHA)
		}
		merge := recordedMerge{CommitFacts: o.Commit, TaskID: r.Attempt.Permit.TaskID}
		if u := r.Attempt.Permit.Update; u != nil {
			merge.Main = u.Main.Commit
			merge.Clean = r.Attempt.Permit.CleanUpdate()
		}
		h.Merges = append(h.Merges, merge)
		h.CountedPRs = append(h.CountedPRs, o.PR)
	}
	return nil
}

// requireAccountedBase is the part of branch accounting that journal
// admission can check without any Git objects. A subsequent attempt must
// continue the recorded first-parent chain, including during replay.
func requireAccountedBase(q reviewrecord.Queryer, run epicrun.Permission, base string) error {
	h := BranchHistory{RunID: run.ID, Start: run.Base.Commit}
	if err := h.readMerges(q); err != nil {
		return err
	}
	tip := h.Start
	for _, merge := range h.Merges {
		if merge.Parents[0] != tip {
			return fmt.Errorf("unaccounted base %s before recorded epic merge %s; expected %s", merge.Parents[0], merge.SHA, tip)
		}
		tip = merge.SHA
	}
	if base != tip {
		return fmt.Errorf("epic merge base %s differs from the accounted run tip %s; reconcile the epic branch", base, tip)
	}
	return nil
}

func (h BranchHistory) accountEpic(root string) error {
	line, err := historyGit(root, "rev-list", "--first-parent", "--reverse", "--parents", h.Start+".."+h.Epic.Commit)
	if err != nil {
		return err
	}
	var commits []string
	if line != "" {
		commits = strings.Split(line, "\n")
	}
	parent := h.Start
	for i, line := range commits {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			return fmt.Errorf("invalid Git first-parent history for %s", h.Epic.Ref)
		}
		commit := fields[0]
		if i >= len(h.Merges) || commit != h.Merges[i].SHA {
			return historyErrorf("unaccounted commit %s on %s; reconcile the epic branch", commit, h.Epic.Ref)
		}
		if len(fields) < 2 || fields[1] != parent || !slices.Equal(fields[1:], h.Merges[i].Parents) {
			return historyErrorf("unaccounted parent history at commit %s on %s; reconcile the epic branch", commit, h.Epic.Ref)
		}
		tree, err := historyGit(root, "rev-parse", "--verify", commit+"^{tree}")
		if err != nil {
			return err
		}
		if tree != h.Merges[i].Tree {
			return historyErrorf("unaccounted tree at commit %s on %s; reconcile the epic branch", commit, h.Epic.Ref)
		}
		if merge := h.Merges[i]; merge.Main != "" {
			common, err := historyGit(root, "merge-base", commit, merge.Main)
			if err != nil || common != merge.Main {
				return fmt.Errorf("recorded update %s does not include main %s; reconcile the run", commit, merge.Main)
			}
			if merge.Clean {
				if err := VerifyCleanUpdate(root, fields[1], merge.Main, fields[2], UpdateTree{Tree: merge.Tree}); err != nil {
					return fmt.Errorf("recorded clean update %s: %w", commit, err)
				}
			}
		}
		parent = commit
	}
	if len(commits) < len(h.Merges) {
		return historyErrorf("recorded merge %s is missing from %s at %s; fetch and reconcile the epic branch", h.Merges[len(commits)].SHA, h.Epic.Ref, h.Epic.Commit)
	}
	if parent != h.Epic.Commit {
		return historyErrorf("unaccounted %s tip %s before run base %s; reconcile the epic branch", h.Epic.Ref, h.Epic.Commit, h.Start)
	}
	return nil
}

// Use the same approved membership for both histories, including all
// records written before this run and those superseded by later work.
func coveredTaskIDs(run epicrun.Permission, repairs []epicrun.Repair) (string, error) {
	var tasks []string
	for _, task := range run.Plan.Snapshot.Tasks {
		if task.Kind == "task" {
			tasks = append(tasks, task.ID)
		}
	}
	for _, repair := range repairs {
		tasks = append(tasks, repair.RepairID)
	}
	members, err := json.Marshal(tasks)
	return string(members), err
}

func (h *BranchHistory) readHandoffs(q reviewrecord.Queryer, run epicrun.Permission, members string) error {
	rows, err := q.Query(`SELECT task_id,record_json FROM handoffs WHERE task_id IN (SELECT value FROM json_each(?)) ORDER BY rowid`, members)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var task, raw string
		if err := rows.Scan(&task, &raw); err != nil {
			return err
		}
		var record taskHandoff
		if err := json.Unmarshal([]byte(raw), &record); err != nil {
			return fmt.Errorf("read hand-off for %s: %w", task, err)
		}
		if record.TaskID != task || !handoffrecord.ValidPR(record.PR) || !oid.MatchString(record.Base) || !oid.MatchString(record.Head) || record.Target != nil && !record.Target.Valid() {
			return fmt.Errorf("invalid hand-off for %s in epic run %s", task, run.ID)
		}
		h.Handoffs = append(h.Handoffs, record)
	}
	return rows.Err()
}

// A task can have been checked but not yet handed off when its commit
// reaches main. Checks of every covered task count, even before approval
// and after a newer check or hand-off has been recorded.
func (h *BranchHistory) readCheckedHeads(q reviewrecord.Queryer, run epicrun.Permission, members string) error {
	rows, err := q.Query(`SELECT DISTINCT task_id,json_extract(start_json,'$.tree.head') AS head FROM check_starts
 WHERE task_id IN (SELECT value FROM json_each(?)) ORDER BY task_id,head`, members)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var head taskHead
		if err := rows.Scan(&head.TaskID, &head.Commit); err != nil {
			return err
		}
		_, repair := h.Repairs[head.TaskID]
		if !repair && !run.ContainsTask(head.TaskID) || !oid.MatchString(head.Commit) {
			return fmt.Errorf("invalid checked head for task %s in epic run %s", head.TaskID, run.ID)
		}
		h.CheckedHeads = append(h.CheckedHeads, head)
	}
	return rows.Err()
}

// AccountMain compares immutable Git commits from the captured history. Its
// replay comparisons can be expensive and must run outside the ledger lock.
func (h BranchHistory) AccountMain(root string) error {
	common, err := historyMergeBase(root, h.Start, h.Default.Commit)
	if err != nil {
		return fmt.Errorf("cannot establish %s history at %s from run base %s: %w", h.Default.Ref, h.Default.Commit, h.Start, err)
	}
	if common != h.Start {
		return historyErrorf("%s at %s no longer descends from run base %s; reconcile the run", h.Default.Ref, h.Default.Commit, h.Start)
	}
	for _, merge := range h.Merges {
		if merge.Main == "" {
			continue
		}
		common, err := historyMergeBase(root, merge.Main, h.Default.Commit)
		if err != nil {
			return fmt.Errorf("cannot establish ancestry of recorded update source %s: %w", merge.Main, err)
		}
		if common != merge.Main {
			return historyErrorf("%s no longer includes recorded update source %s; reconcile the run", h.Default.Ref, merge.Main)
		}
	}
	// All newly reachable commits are relevant, including second-parent
	// histories. A merge by hand can hide a task's head off the first-parent line.
	reachable, err := historyChanges(root, h.Start, h.Default.Commit)
	if err != nil {
		return err
	}
	newOnMain := map[string]bool{}
	for _, commit := range reachable {
		newOnMain[commit.Head] = true
	}
	var latest string
	var tasks []string
	for _, commit := range h.Merges {
		if newOnMain[commit.SHA] {
			latest = commit.SHA
			tasks = append(tasks, commit.TaskID)
		}
	}
	if latest != "" {
		return historyErrorf("epic merge %s of run %s already reached %s (tasks %s); reconcile the run", latest, h.RunID, h.Default.Ref, strings.Join(tasks, ", "))
	}
	if len(newOnMain) == 0 {
		return nil
	}
	for _, head := range h.CheckedHeads {
		if newOnMain[head.Commit] {
			return historyErrorf("task %s checked commit %s already reached %s; reconcile the run", head.TaskID, head.Commit, h.Default.Ref)
		}
	}
	return h.accountRecordedChanges(root, newOnMain, reachable)
}

// CheckPRs checks the remaining known PRs, including squash merges where
// the task's recorded head would not be reachable from the default branch.
func (h BranchHistory) CheckPRs(ctx context.Context, root string, client *github.Client) error {
	seen := map[github.PRIdentity]bool{}
	for _, pr := range h.CountedPRs {
		identity, err := github.ParsePRURL(pr)
		if err != nil {
			return err
		}
		seen[identity] = true
	}
	for _, record := range slices.Backward(h.Handoffs) {
		identity, err := github.ParsePRURL(record.PR)
		if err != nil {
			return err
		}
		if seen[identity] {
			continue
		}
		seen[identity] = true
		pr, err := client.PRAtAnyBase(ctx, record.PR)
		if err != nil {
			return fmt.Errorf("check epic task %s PR %s: %w", record.TaskID, record.PR, err)
		}
		current := record.Target != nil && record.Target.RunID == h.RunID
		if err := h.CheckObservedPR(root, record.TaskID, record.PR, current, pr); err != nil {
			return err
		}
	}
	return nil
}

// CheckObservedPR accounts for a validated observation of an uncounted PR.
// Both the run-wide history scan and an exact permission read use this rule.
func (h BranchHistory) CheckObservedPR(root, task, url string, current bool, pr github.PullRequest) error {
	defaultBranch := strings.TrimPrefix(h.Default.Ref, "origin/")
	epicBranch := strings.TrimPrefix(h.Epic.Ref, "origin/")
	if !pr.Merged {
		if pr.State == "OPEN" && (pr.BaseRef == defaultBranch || current && pr.BaseRef != epicBranch) {
			return &HistoryError{WrongTargetPR: true, Message: fmt.Sprintf("task %s PR %s base-branch mismatch: expected %s, got %s; reconcile the run", task, url, h.Epic.Ref, pr.BaseRef)}
		}
		return nil
	}
	if !current {
		// An earlier hand-off matters here if its PR reached main
		// during this run. The branch graph accounts for epic commits.
		if pr.BaseRef != defaultBranch {
			return nil
		}
		common, err := historyMergeBase(root, h.Start, pr.MergeCommit)
		if err != nil {
			return fmt.Errorf("cannot establish ancestry of task %s PR %s merge %s from run base %s: %w", task, url, pr.MergeCommit, h.Start, err)
		}
		if common == pr.MergeCommit {
			return nil
		}
	}
	return &HistoryError{WrongTargetPR: pr.BaseRef != epicBranch, Message: fmt.Sprintf("task %s PR %s merged as unaccounted commit %s into %s; reconcile the run", task, url, pr.MergeCommit, pr.BaseRef)}
}

// CaptureBranchHistory requires complete history. merge-base exit status 1
// means no common ancestor; other failures leave ancestry unavailable.
func historyMergeBase(root, a, b string) (string, error) {
	common, err := historyGit(root, "merge-base", a, b)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	return common, err
}

func historyGit(root string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", root, "-c", "advice.graftFileDeprecated=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_GRAFT_FILE="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("read epic branch history: git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}
