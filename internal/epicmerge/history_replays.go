package epicmerge

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mbell-nzl/fid/internal/fingerprint"
	"github.com/mbell-nzl/fid/internal/policy"
)

type historyChange struct {
	Base, Head string
}

type taskChange struct {
	historyChange
	TaskID string
}

// historyChanges reads the delta against each commit's first parent, even for
// commits reached through other parents of a merge. A root has no such delta.
func historyChanges(root, base, head string) ([]historyChange, error) {
	list, err := historyGit(root, "rev-list", "--reverse", "--parents", base+".."+head)
	if err != nil {
		return nil, err
	}
	var changes []historyChange
	if list != "" {
		for _, line := range strings.Split(list, "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				return nil, fmt.Errorf("invalid Git history between %s and %s", base, head)
			}
			change := historyChange{Head: fields[0]}
			if len(fields) > 1 {
				change.Base = fields[1]
			}
			changes = append(changes, change)
		}
	}
	return changes, nil
}

func (h BranchHistory) accountTaskChanges(root string, newOnMain map[string]bool, main []historyChange) error {
	var changes []taskChange
	handedOff := map[taskHead]bool{}
	for _, record := range h.Handoffs {
		if newOnMain[record.Head] {
			return fmt.Errorf("task %s commit %s already reached %s; reconcile the run", record.TaskID, record.Head, h.Default.Ref)
		}
		handedOff[taskHead{TaskID: record.TaskID, Commit: record.Head}] = true
		// Keep the complete hand-off comparison (squash) and its individual
		// commits (cherry-picks), including superseded hand-offs.
		comparison := historyChange{Base: record.Base, Head: record.Head}
		changes = append(changes, taskChange{historyChange: comparison, TaskID: record.TaskID})
		commits, err := historyChanges(root, record.Base, record.Head)
		if err != nil {
			return fmt.Errorf("cannot account for task %s hand-off %s: %w", record.TaskID, record.ID, err)
		}
		for _, commit := range commits {
			if newOnMain[commit.Head] {
				return fmt.Errorf("task %s commit %s already reached %s; reconcile the run", record.TaskID, commit.Head, h.Default.Ref)
			}
			changes = append(changes, taskChange{historyChange: commit, TaskID: record.TaskID})
		}
	}
	// A check start records a head but no comparison base. Its own delta
	// is evidence; earlier commits might belong to unrelated work.
	for _, checked := range h.CheckedHeads {
		if handedOff[checked] {
			continue
		}
		common, err := historyGit(root, "merge-base", h.Epic.Commit, checked.Commit)
		if err != nil {
			return fmt.Errorf("cannot account for checked commit %s of task %s: %w", checked.Commit, checked.TaskID, err)
		}
		if common == checked.Commit {
			continue
		}
		parents, err := historyGit(root, "show", "-s", "--no-notes", "--no-show-signature", "--format=%P", checked.Commit)
		if err != nil {
			return fmt.Errorf("cannot account for checked commit %s of task %s: %w", checked.Commit, checked.TaskID, err)
		}
		if fields := strings.Fields(parents); len(fields) > 0 {
			change := historyChange{Base: fields[0], Head: checked.Commit}
			changes = append(changes, taskChange{historyChange: change, TaskID: checked.TaskID})
		}
	}
	return accountReplayedChanges(root, h.Default.Ref, main, changes)
}

// Match exact changes independently of commit identity, using the same
// pinned, verbatim fingerprint as reviews. Changed paths index the fast
// fingerprint comparison. Source markers provide additional evidence of a
// cherry-pick. A clean replay can change different paths after a rename, so
// use the recorded delta and candidate tree even when the path keys differ.
func accountReplayedChanges(root, ref string, main []historyChange, tasks []taskChange) error {
	candidates := map[string][]taskChange{}
	var replayable []taskChange
	sources := map[string]string{}
	seen := map[taskChange]bool{}
	for _, task := range tasks {
		if seen[task] {
			continue
		}
		seen[task] = true
		paths, err := changedPathKey(root, task.historyChange)
		if err != nil {
			return fmt.Errorf("cannot account for task %s change %s: %w", task.TaskID, task.Head, err)
		}
		if paths != "" {
			candidates[paths] = append(candidates[paths], task)
			replayable = append(replayable, task)
			sources[task.Head] = task.TaskID
		}
	}
	if len(replayable) == 0 {
		return nil
	}
	for _, commit := range main {
		if err := checkCherryPickSource(root, ref, commit.Head, sources); err != nil {
			return err
		}
		paths, err := changedPathKey(root, commit)
		if err != nil {
			return err
		}
		if paths == "" {
			continue
		}
		if samePaths := candidates[paths]; len(samePaths) > 0 {
			fp, err := fingerprint.Compute(root, commit.Base, commit.Head)
			if err != nil {
				return fmt.Errorf("cannot account for %s commit %s: %w", ref, commit.Head, err)
			}
			for _, task := range samePaths {
				original, err := fingerprint.Compute(root, task.Base, task.Head)
				if err != nil {
					return fmt.Errorf("cannot account for task %s change %s: %w", task.TaskID, task.Head, err)
				}
				if original.Fingerprint == fp.Fingerprint {
					return replayRefusal(task, ref, commit.Head)
				}
			}
		}
		for _, task := range replayable {
			matches, err := fingerprint.MatchesReplay(root, task.Base, task.Head, commit.Base, commit.Head)
			if err != nil {
				return fmt.Errorf("cannot account for task %s change %s against %s commit %s: %w", task.TaskID, task.Head, ref, commit.Head, err)
			}
			if matches {
				return replayRefusal(task, ref, commit.Head)
			}
		}
	}
	return nil
}

func replayRefusal(task taskChange, ref, commit string) error {
	return fmt.Errorf("task %s change %s already reached %s as commit %s; reconcile the run", task.TaskID, task.Head, ref, commit)
}

// A cherry-pick can declare its source even if the resulting patch differs.
// Treat that explicit provenance as reason to stop for reconciliation.
func checkCherryPickSource(root, ref, commit string, sources map[string]string) error {
	message, err := historyGit(root, "show", "-s", "--no-notes", "--no-show-signature", "--format=%B", commit)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(message, "\n") {
		source, prefix := strings.CutPrefix(line, "(cherry picked from commit ")
		source, suffix := strings.CutSuffix(source, ")")
		if task := sources[source]; prefix && suffix && task != "" {
			return fmt.Errorf("task %s commit %s is named as a cherry-pick source by %s commit %s; reconcile the run", task, source, ref, commit)
		}
	}
	return nil
}

func changedPathKey(root string, change historyChange) (string, error) {
	if change.Base == "" || change.Base == change.Head {
		return "", nil
	}
	paths, err := policy.ChangedPaths(root, change.Base, change.Head)
	if err != nil {
		return "", fmt.Errorf("read changed paths for commit %s: %w", change.Head, err)
	}
	slices.Sort(paths)
	return strings.Join(paths, "\x00"), nil
}
