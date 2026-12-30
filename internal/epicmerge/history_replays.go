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

type recordedChange struct {
	historyChange
	Subject string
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

func (h BranchHistory) accountRecordedChanges(root string, newOnMain map[string]bool, main []historyChange) error {
	accountedBases := map[string]bool{h.Start: true}
	mergedHeads := map[string]bool{}
	for _, merge := range h.Merges {
		accountedBases[merge.SHA] = true
		mergedHeads[merge.Parents[1]] = true
	}
	var changes []recordedChange
	handedOff := map[taskHead]bool{}
	for _, record := range h.Handoffs {
		if newOnMain[record.Head] {
			return fmt.Errorf("task %s commit %s already reached %s; reconcile the run", record.TaskID, record.Head, h.Default.Ref)
		}
		handedOff[taskHead{TaskID: record.TaskID, Commit: record.Head}] = true
		// Keep the complete hand-off comparison (squash) and its individual
		// commits (cherry-picks), including superseded hand-offs.
		comparison := historyChange{Base: record.Base, Head: record.Head}
		changes = append(changes, recordedChange{historyChange: comparison, Subject: "task " + record.TaskID})
		// A pending branch built on an accounted merge can be squashed
		// onto main together with the preceding epic work.
		if record.Base != h.Start && accountedBases[record.Base] && !mergedHeads[record.Head] {
			cumulative := historyChange{Base: h.Start, Head: record.Head}
			changes = append(changes, recordedChange{historyChange: cumulative, Subject: "task " + record.TaskID})
		}
		commits, err := historyChanges(root, record.Base, record.Head)
		if err != nil {
			return fmt.Errorf("cannot account for task %s hand-off %s: %w", record.TaskID, record.ID, err)
		}
		for _, commit := range commits {
			if newOnMain[commit.Head] {
				return fmt.Errorf("task %s commit %s already reached %s; reconcile the run", record.TaskID, commit.Head, h.Default.Ref)
			}
			changes = append(changes, recordedChange{historyChange: commit, Subject: "task " + record.TaskID})
		}
	}
	// A squash of multiple epic merges can differ from every individual
	// task. Compare each accounted prefix from the original run base too.
	for _, merge := range h.Merges {
		change := historyChange{Base: h.Start, Head: merge.SHA}
		changes = append(changes, recordedChange{historyChange: change, Subject: "epic run " + h.RunID})
	}
	// A check start records a head but no comparison base. Its own delta
	// is evidence. Include the full comparison when its common ancestor
	// with the epic is an accounted first-parent commit of this run.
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
		if accountedBases[common] {
			change := historyChange{Base: common, Head: checked.Commit}
			changes = append(changes, recordedChange{historyChange: change, Subject: "task " + checked.TaskID})
			if common != h.Start {
				cumulative := historyChange{Base: h.Start, Head: checked.Commit}
				changes = append(changes, recordedChange{historyChange: cumulative, Subject: "task " + checked.TaskID})
			}
		}
		parents, err := historyGit(root, "show", "-s", "--no-notes", "--no-show-signature", "--format=%P", checked.Commit)
		if err != nil {
			return fmt.Errorf("cannot account for checked commit %s of task %s: %w", checked.Commit, checked.TaskID, err)
		}
		if fields := strings.Fields(parents); len(fields) > 0 {
			change := historyChange{Base: fields[0], Head: checked.Commit}
			changes = append(changes, recordedChange{historyChange: change, Subject: "task " + checked.TaskID})
		}
	}
	return accountReplayedChanges(root, h.Default.Ref, main, changes)
}

// Match exact changes independently of commit identity, using the same
// pinned, verbatim fingerprint as reviews. Changed paths index the fast
// fingerprint comparison. Source markers provide additional evidence of a
// cherry-pick. A clean replay can change different paths after a rename, so
// use the recorded delta and candidate tree even when the path keys differ.
func accountReplayedChanges(root, ref string, main []historyChange, changes []recordedChange) error {
	candidates := map[string][]recordedChange{}
	var replayable []recordedChange
	sources := map[string]string{}
	seen := map[recordedChange]bool{}
	for _, change := range changes {
		if seen[change] {
			continue
		}
		seen[change] = true
		paths, err := changedPathKey(root, change.historyChange)
		if err != nil {
			return fmt.Errorf("cannot account for %s change %s: %w", change.Subject, change.Head, err)
		}
		if paths != "" {
			candidates[paths] = append(candidates[paths], change)
			replayable = append(replayable, change)
			sources[change.Head] = change.Subject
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
			for _, change := range samePaths {
				original, err := fingerprint.Compute(root, change.Base, change.Head)
				if err != nil {
					return fmt.Errorf("cannot account for %s change %s: %w", change.Subject, change.Head, err)
				}
				if original.Fingerprint == fp.Fingerprint {
					return replayRefusal(change, ref, commit.Head)
				}
			}
		}
		for _, change := range replayable {
			matches, err := fingerprint.MatchesReplay(root, change.Base, change.Head, commit.Base, commit.Head)
			if err != nil {
				return fmt.Errorf("cannot account for %s change %s against %s commit %s: %w", change.Subject, change.Head, ref, commit.Head, err)
			}
			if matches {
				return replayRefusal(change, ref, commit.Head)
			}
		}
	}
	return nil
}

func replayRefusal(change recordedChange, ref, commit string) error {
	return fmt.Errorf("%s change %s already reached %s as commit %s; reconcile the run", change.Subject, change.Head, ref, commit)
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
		if subject := sources[source]; prefix && suffix && subject != "" {
			return fmt.Errorf("%s commit %s is named as a cherry-pick source by %s commit %s; reconcile the run", subject, source, ref, commit)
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
