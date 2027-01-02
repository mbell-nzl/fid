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
	Merge      bool
}

type recordedChange struct {
	historyChange
	Subject string
	TaskID  string
	// A repair comparison can select only its resolved and edited paths.
	PathScope  string
	RepairMain string
	BaseTree   bool
}

// historyChanges reads the delta against each commit's first parent, even for
// commits reached through other parents of a merge. A root has no such delta.
func historyChanges(root, base, head string, exclude ...string) ([]historyChange, error) {
	args := []string{"rev-list", "--reverse", "--parents", base + ".." + head}
	for _, commit := range exclude {
		args = append(args, "^"+commit)
	}
	list, err := historyGit(root, args...)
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
			change := historyChange{Head: fields[0], Merge: len(fields) > 2}
			if len(fields) > 1 {
				change.Base = fields[1]
			}
			changes = append(changes, change)
		}
	}
	return changes, nil
}

func (h BranchHistory) accountRecordedChanges(root string, newOnMain map[string]bool, main []historyChange) error {
	changes, err := h.recordedTaskChanges(root, newOnMain)
	if err != nil {
		return err
	}
	// Prefer the latest recorded merge in the diagnosis, and keep earlier
	// prefixes too, since a later task can undo part of an earlier change.
	for _, merge := range slices.Backward(h.Merges) {
		change := historyChange{Base: h.incorporatedMain(merge.SHA), Head: merge.SHA}
		changes = append(changes, recordedChange{historyChange: change, Subject: "epic run " + h.RunID})
	}
	changes, exempt, err := h.repairComparisons(root, changes)
	if err != nil {
		return err
	}
	return accountReplayedChanges(root, h.Default.Ref, main, changes, exempt)
}

func (h BranchHistory) recordedTaskChanges(root string, newOnMain map[string]bool) ([]recordedChange, error) {
	accountedBases := map[string]bool{h.Start: true}
	mergedHeads := map[string]bool{}
	for _, merge := range h.Merges {
		accountedBases[merge.SHA] = true
		mergedHeads[merge.Parents[1]] = true
	}
	var changes []recordedChange
	handedOff := map[recordedChange]bool{}
	for _, record := range h.Handoffs {
		if newOnMain[record.Head] {
			return nil, historyErrorf("task %s commit %s already reached %s; reconcile the run", record.TaskID, record.Head, h.Default.Ref)
		}
		singles, err := h.singleTaskChanges(root, record.TaskID, record.Base, record.Head, newOnMain)
		if err != nil {
			return nil, err
		}
		// A hand-off whose entire history was on main at the run base
		// contributes no task delta or explicit cherry-pick source.
		if len(singles) == 0 {
			continue
		}
		comparison := recordedChange{historyChange: historyChange{Base: h.taskComparisonBase(record.TaskID, record.Base), Head: record.Head}, Subject: "task " + record.TaskID, TaskID: record.TaskID}
		handedOff[comparison] = true
		changes = append(changes, comparison)
		// The pending branch's net change can survive even when later
		// changes undo part of the earlier tasks. Once merged, the epic's
		// cumulative comparison accounts for that branch instead.
		if record.Base != h.Start && accountedBases[record.Base] && !mergedHeads[record.Head] {
			cumulative := historyChange{Base: h.taskComparisonBase(record.TaskID, h.incorporatedMain(record.Base)), Head: record.Head}
			changes = append(changes, recordedChange{historyChange: cumulative, Subject: "task " + record.TaskID, TaskID: record.TaskID})
		}
		changes = append(changes, singles...)
	}
	// A check start records a head but no comparison base. Use the full
	// comparison from the latest accounted ancestor, or from where the
	// old task branch left main before the run. Keep that comparison even
	// after the checked version becomes part of the epic.
	// An equal hand-off head can have a different recorded base, so
	// deduplicate the actual comparisons rather than the head IDs.
	for _, checked := range h.CheckedHeads {
		common, err := h.checkedComparisonBase(root, checked.Commit, accountedBases)
		if err != nil {
			return nil, fmt.Errorf("cannot account for checked commit %s of task %s: %w", checked.Commit, checked.TaskID, err)
		}
		if common == checked.Commit {
			continue
		}
		change := recordedChange{historyChange: historyChange{Base: h.taskComparisonBase(checked.TaskID, common), Head: checked.Commit}, Subject: "task " + checked.TaskID, TaskID: checked.TaskID}
		if handedOff[change] {
			continue
		}
		changes = append(changes, change)
		if common != h.Start && accountedBases[common] {
			cumulative := historyChange{Base: h.taskComparisonBase(checked.TaskID, h.incorporatedMain(common)), Head: checked.Commit}
			changes = append(changes, recordedChange{historyChange: cumulative, Subject: "task " + checked.TaskID, TaskID: checked.TaskID})
		}
		singles, err := h.singleTaskChanges(root, checked.TaskID, common, checked.Commit, newOnMain)
		if err != nil {
			return nil, err
		}
		changes = append(changes, singles...)
	}
	return changes, nil
}

// A checked head can be inside a merged task's history. Its common
// ancestor with today's epic tip is then the head itself, or another task
// commit. Walk back through the accounted first-parent line to recover the
// comparison base that preceded that work.
func (h BranchHistory) checkedComparisonBase(root, head string, accountedBases map[string]bool) (string, error) {
	common, err := historyGit(root, "merge-base", h.Epic.Commit, head)
	if err != nil || accountedBases[common] {
		return common, err
	}
	for _, merge := range slices.Backward(h.Merges) {
		common, err = historyGit(root, "merge-base", merge.Parents[0], head)
		if err != nil || accountedBases[common] {
			return common, err
		}
	}
	return common, nil
}

// Keep every task commit for exact identity and explicit source checks.
// A merge's first-parent delta can contain main's work, so only its
// identity contributes evidence from the individual commit.
func (h BranchHistory) singleTaskChanges(root, task, base, head string, newOnMain map[string]bool) ([]recordedChange, error) {
	// Earlier work already reachable from the run's original main tip
	// is exempt, even for a hand-off with a still older comparison base.
	exclude := []string{h.Start}
	if repair, ok := h.Repairs[task]; ok && repair.LandingFix == nil {
		exclude = append(exclude, repair.Main.Commit)
	}
	commits, err := historyChanges(root, base, head, exclude...)
	if err != nil {
		return nil, fmt.Errorf("cannot account for task %s history at %s: %w", task, head, err)
	}
	var changes []recordedChange
	for _, commit := range commits {
		if newOnMain[commit.Head] {
			return nil, historyErrorf("task %s commit %s already reached %s; reconcile the run", task, commit.Head, h.Default.Ref)
		}
		changes = append(changes, recordedChange{historyChange: commit, Subject: "task " + task, TaskID: task})
	}
	return changes, nil
}

// A nonempty recorded change has reached main when applying it to the
// candidate commit leaves that tree unchanged, but it was not already
// present in the candidate's first parent. This also detects a replay that
// contains independent edits, a rename, or other tasks' changes.
func accountReplayedChanges(root, ref string, main []historyChange, changes []recordedChange, exempt map[string]map[string]bool) error {
	var replayable []recordedChange
	sources := map[string][]recordedChange{}
	seen := map[recordedChange]bool{}
	for _, change := range changes {
		if seen[change] {
			continue
		}
		seen[change] = true
		// Explicit provenance is evidence even for a merge or empty commit.
		sources[change.Head] = append(sources[change.Head], change)
		if change.Merge || change.Base == "" {
			continue
		}
		paths, err := policy.ChangedPaths(root, change.Base, change.Head)
		if err != nil {
			return fmt.Errorf("cannot account for %s change %s: %w", change.Subject, change.Head, err)
		}
		if change.PathScope != "" {
			scope := strings.Split(change.PathScope, "\x00")
			paths = slices.DeleteFunc(paths, func(path string) bool { return !slices.Contains(scope, path) })
		}
		if len(paths) == 0 {
			continue
		}
		// A repair delta can restore content already present on pinned
		// main, either in the resolution or in a follow-up edit. Its
		// later restoration on main is independent of the repair. Deltas
		// already compared against the pin have passed the nonempty check.
		if change.RepairMain != "" && change.Base != change.RepairMain {
			present, err := change.matchesReplay(root, change.RepairMain)
			if err != nil {
				return fmt.Errorf("compare %s repair delta %s with pinned main: %w", change.Subject, change.Head, err)
			}
			if present {
				continue
			}
		}
		replayable = append(replayable, change)
	}
	if len(sources) == 0 {
		return nil
	}
	for _, commit := range main {
		matches, err := replayEvidence(root, commit, replayable, sources, exempt)
		if err != nil {
			return fmt.Errorf("cannot account for %s commit %s: %w", ref, commit.Head, err)
		}
		if len(matches) > 0 {
			return historyErrorf("%s in %s commit %s; reconcile the run", strings.Join(matches, ", "), ref, commit.Head)
		}
	}
	return nil
}

func replayEvidence(root string, commit historyChange, changes []recordedChange, sources map[string][]recordedChange, exempt map[string]map[string]bool) ([]string, error) {
	markers, err := cherryPickSources(root, commit.Head, sources)
	if err != nil {
		return nil, err
	}
	var matches []string
	named := map[string]bool{}
	// Prefer the replay evidence, so a source marker for an earlier
	// epic merge cannot hide the latest matching merge.
	if commit.Base != "" {
		for _, change := range changes {
			if named[change.Subject] || exempt[change.RepairMain][commit.Head] {
				continue
			}
			present, err := change.matchesReplay(root, commit.Head)
			if err != nil {
				return nil, fmt.Errorf("apply %s change %s: %w", change.Subject, change.Head, err)
			}
			if !present {
				continue
			}
			alreadyPresent, err := change.matchesReplay(root, commit.Base)
			if err != nil {
				return nil, fmt.Errorf("apply %s change %s to first parent: %w", change.Subject, change.Head, err)
			}
			if !alreadyPresent {
				matches = append(matches, fmt.Sprintf("%s change %s already reached main", change.Subject, change.Head))
				named[change.Subject] = true
			}
		}
	}
	for _, change := range markers {
		if !named[change.Subject] {
			matches = append(matches, fmt.Sprintf("%s commit %s named as a cherry-pick source", change.Subject, change.Head))
			named[change.Subject] = true
		}
	}
	return matches, nil
}

// A cherry-pick can declare its source even if the resulting patch differs.
// Treat that explicit provenance as reason to stop for reconciliation.
func cherryPickSources(root, commit string, sources map[string][]recordedChange) ([]recordedChange, error) {
	// Pin the output encoding so the repository's log display settings
	// cannot change the interpretation of the source line.
	message, err := historyGit(root, "show", "-s", "--no-notes", "--no-show-signature", "--encoding=UTF-8", "--format=%B", commit)
	if err != nil {
		return nil, err
	}
	var matches []recordedChange
	for _, line := range strings.Split(message, "\n") {
		source, prefix := strings.CutPrefix(line, "(cherry picked from commit ")
		source, suffix := strings.CutSuffix(source, ")")
		if prefix && suffix {
			matches = append(matches, sources[source]...)
		}
	}
	return matches, nil
}

// Prefix comparisons exclude the main commits that were incorporated by
// recorded updates. Otherwise an ordinary change on main would be mistaken
// for a replay of the epic's work.
func (h BranchHistory) incorporatedMain(base string) string {
	main := h.Start
	for _, merge := range h.Merges {
		if merge.Main != "" {
			main = merge.Main
		}
		if merge.SHA == base {
			return main
		}
	}
	return h.Start
}

func (h BranchHistory) taskComparisonBase(task, base string) string {
	if repair, ok := h.Repairs[task]; ok && repair.LandingFix == nil {
		return repair.Main.Commit
	}
	return base
}

func (change recordedChange) matchesReplay(root, candidate string) (bool, error) {
	if change.BaseTree {
		return fingerprint.MatchesReplayTree(root, change.Base, change.Head, candidate, candidate)
	}
	if change.PathScope != "" {
		return fingerprint.MatchesReplayPaths(root, change.Base, change.Head, candidate, candidate, strings.Split(change.PathScope, "\x00"))
	}
	return fingerprint.MatchesReplay(root, change.Base, change.Head, candidate, candidate)
}
