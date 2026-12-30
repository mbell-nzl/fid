package mergework

import (
	"fmt"
	"slices"

	"github.com/mbell-nzl/fid/internal/checkread"
	"github.com/mbell-nzl/fid/internal/checkrecord"
	"github.com/mbell-nzl/fid/internal/doneeval"
	"github.com/mbell-nzl/fid/internal/handoffrecord"
	"github.com/mbell-nzl/fid/internal/pathglob"
	"github.com/mbell-nzl/fid/internal/policy"
	"github.com/mbell-nzl/fid/internal/reviewrecord"
)

func verifyEpicPaths(root string, h handoffrecord.Record, protected []string, target policy.Source, frozen, current policy.Effective) error {
	paths, err := policy.ChangedPaths(root, h.Base, h.Head)
	if err != nil {
		return err
	}
	if !slices.Equal(paths, h.Paths()) {
		return fmt.Errorf("committed paths differ from the hand-off")
	}
	basePaths, err := policy.EpicBlockedPathsAt(root, target)
	if err != nil {
		return fmt.Errorf("epic branch path protection: %w", err)
	}
	// The first version cannot run both versions of changed checks. Refuse
	// paths from either branch's definitions, including the CI gate itself.
	patterns := append(slices.Clone(protected), basePaths...)
	patterns = append(patterns, frozen.EpicBlockedPaths()...)
	patterns = append(patterns, current.EpicBlockedPaths()...)
	slices.Sort(patterns)
	patterns = slices.Compact(patterns)
	globs := make([]pathglob.Glob, 0, len(patterns))
	for _, pattern := range patterns {
		glob, err := pathglob.Compile(pattern)
		if err != nil {
			return err
		}
		globs = append(globs, glob)
	}
	for _, path := range paths {
		if !pathglob.ValidPath(path) {
			return fmt.Errorf("cannot establish protection of unsupported changed path %q", path)
		}
		for i, glob := range globs {
			if glob.Match(path) {
				return fmt.Errorf("epic merge changes protected path %q (matches %s)", path, patterns[i])
			}
		}
	}
	return nil
}

// Reviews use the actual task lane, regardless of a person's check waiver.
// An Assured hand-off always needs both approving sessions, including in
// projects with a one-review policy for ordinary work.
func epicApprovingReviews(q reviewrecord.Queryer, s doneeval.Snapshot, current policy.Effective) ([]string, error) {
	if len(s.OpenMajors) != 0 {
		return nil, fmt.Errorf("epic merge has open major review findings")
	}
	h := *s.Handoff
	profiles, err := reviewrecord.RequiredProfiles(h, *s.Policy)
	if err != nil {
		return nil, err
	}
	latestProfiles, err := reviewrecord.RequiredProfiles(h, current)
	if err != nil {
		return nil, err
	}
	profiles = append(profiles, latestProfiles...)
	latest := map[string]reviewrecord.Round{}
	// Reviews retain their ordinary fingerprint currency. The exact current
	// hand-off's comparison and tree are checked separately for the merge.
	for _, view := range s.Rounds {
		if view.Current && view.Stream != "judge" {
			latest[view.Stream] = view.Round
		}
	}
	// Use raw rounds for the judge, whose call may be sealed in the ordinary
	// presentation view. Run work needs a MERGE on its current hand-off.
	rounds, err := reviewrecord.Read(q, s.Task.ID)
	if err != nil {
		return nil, err
	}
	for _, round := range rounds {
		if round.Stream == "judge" && round.HandoffID == h.ID && round.Binding == reviewrecord.Bind(s.Fingerprint) {
			latest["judge"] = round
		}
	}
	ids := []string{}
	if len(profiles) != 0 {
		if !approvesProfiles(latest["primary"], profiles) {
			return nil, fmt.Errorf("epic merge requires an approving primary review with all required profiles")
		}
		ids = append(ids, latest["primary"].ID)
	}
	if h.Lane == "assured" {
		separate := latest["separate"]
		if !approvesProfiles(separate, profiles) || separate.Reviewer.SessionID == latest["primary"].Reviewer.SessionID {
			return nil, fmt.Errorf("assured epic merge requires an approving separate review in its own session")
		}
		ids = append(ids, separate.ID)
	}
	judge := latest["judge"]
	if judge.Verdict != "MERGE" {
		return nil, fmt.Errorf("epic merge requires the current judge's MERGE")
	}
	independent, err := reviewrecord.RecordedJudgeIndependent(q, judge)
	if err != nil {
		return nil, err
	}
	if !independent {
		return nil, fmt.Errorf("epic merge judge must be independent of every builder and reviewer")
	}
	return append(ids, judge.ID), nil
}

func approvesProfiles(round reviewrecord.Round, profiles []string) bool {
	return round.ID != "" && round.Verdict == "APPROVE" && round.Reviewer.SessionID != "" && !slices.ContainsFunc(profiles, func(profile string) bool { return !slices.Contains(round.Profiles, profile) })
}

func epicCountingChecks(root string, q reviewrecord.Queryer, h handoffrecord.Record, checkLane string, frozen, current policy.Effective) ([]string, error) {
	required, err := policy.Required(frozen, h.Lane, h.TaskID, h.Paths())
	if err != nil || !slices.Equal(required, h.RequiredChecks) {
		return nil, fmt.Errorf("frozen check policy differs from hand-off")
	}
	for _, name := range required {
		if h.DefinitionDigests[name] != checkrecord.Digest(checkrecord.DefinitionFor(frozen.Checks[name])) {
			return nil, fmt.Errorf("hand-off check definition differs for %s", name)
		}
	}
	records, err := checkread.Read(q, h.TaskID)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, p := range []policy.Effective{frozen, current} {
		floor, err := policy.ComputeFloor(p, h.Paths())
		if err != nil || floor.Raise(h.Lane) != h.Lane || floor.HardFloor != nil && checkLane != "assured" {
			return nil, fmt.Errorf("epic merge lane no longer meets the path floor")
		}
		names, err := policy.Required(p, checkLane, h.TaskID, h.Paths())
		if err != nil {
			return nil, err
		}
		evaluation := checkread.EvaluateTarget(h.TaskID, h.Tree, h.Target, names, p.Checks, records)
		if len(evaluation.Missing) != 0 {
			return nil, fmt.Errorf("epic merge checks unsatisfied: %v", evaluation.Missing)
		}
		problems, err := checkread.VerifyKept(root, evaluation)
		if err != nil {
			return nil, err
		}
		if len(problems) != 0 {
			return nil, fmt.Errorf("epic merge check artifacts unavailable: %v", problems)
		}
		for _, name := range names {
			ids = append(ids, evaluation.LatestResultIDs[name])
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}
