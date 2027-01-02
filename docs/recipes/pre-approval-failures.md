# A pre-approved run stops when it should

The orchestrator rehearses each failure below on a practice repository, one at a time,
and saves what fid and the loop said. fid's own ledger and `main` aren't touched.

The pre-approval command and plan-currency journeys can be run now with the
rehearsal build tag and a stub GitHub reader. The normal-build recovery journey
proves the restored record cannot grant permission.

```sh
go test -tags fid_epic_rehearsal ./cmd/fid -run '^Test(PreApproval|Reapproval)Rehearsal' -count=1 -timeout=30m
go test ./cmd/fid -run '^TestPreApprovalDisabled' -count=1
go test ./internal/mergework -run '^TestEpicMergePermissionDisabledInNormalBuild$' -count=1
```

The task-target journeys also use two linked worktrees, check and hand-off receipts,
export/import and backup/restore. They refuse PRs targeting the default or another
epic branch, refuse ordinary merging and completion of run work, and prove that an
ordinary epic can still finish on the default branch. They cover a plan edit, a move
of a signed task, and withdrawal while a PR observation is being read. They
withdraw and rebuild at each work entry, test later claims when the clock
moves backwards, and keep newly confirmed tasks on their run after re-approval.
The task-comparison journey advances a local epic tracking branch to stand in
for earlier task merges. A new task's changed paths, required checks, lane and
judge fingerprint describe its own change. It deliberately changes the epic's
policy to confirm that only the default branch supplies rules, and moves both
branches separately to test conflict and base currency. Missing and symbolic
target refs, and a GitHub base tip different from the locally known epic tip,
refuse hand-off. Earlier rehearsal records using default-branch comparisons
are refused on portable recovery.

The merge-permission journey verifies the current pre-approval, checks and reviews
of a task, its exact hand-off and GitHub's effective protections on both branches.
It reads the successful workflow attempt's six required jobs and the retained
`ci-tree.json`, then checks the tested merge commit's parents and tree. It changes
ledger and GitHub conditions between the initial read and the final gate, and
withdraws permission and changes a PR during that final read. The simulated merge
attempt is called only when the same proposal still qualifies.

The task merge receipt journeys (`TestPreApprovalRehearsalEpicTaskMerge`)
record the intent before the simulated merge reply, reconcile a lost or
unconfirmed reply without allowing a second send, and refuse to count a
wrong head, parent, tree, target or branch tip. They withdraw the approval
while an attempt is pending, then observe its result. They refuse task
cancellation while the outcome is pending or a merge requires reconciliation,
and retain the uncounted observation and replacement hold after takeover.
A fresh run for the same epic is refused until the earlier attempt is
reconciled. A verified merge releases the worktree and satisfies dependencies within its run,
while outside work remains blocked. The journeys check the state, attribution,
exact Event Effects and portable recovery. They use the same rehearsal tag
and stub GitHub reader as the preceding journeys.

The loop journey (`TestPreApprovalRehearsalLoopBuildsTwoTasks`) runs the
actual loop against a throwaway ledger and a stateful GitHub stub backed by
local Git objects. It accepts one independently built, VCS-stamped rehearsal
executable before launching, and verifies that the acceptance record never
changes. It builds an Assured task followed by a Standard task, both into
the recorded epic branch, even though the first task changes loop code,
role prompts, instructions, settings and fid source. The actual loop code
comes from the default commit, every role uses the accepted executable,
and no build installation occurs. The Assured task receives two reviews
despite the ordinary policy switch being off. The stub loses the first
successful merge reply and the ledger still counts it exactly once before
the second task begins. Both tasks remain in the epic and the default branch
is unchanged. The command and judge journeys check immediate task-judge
visibility, unsettled CI, refusal without permission, and exact reconciliation.
The normal-build command test checks that the loop-facing operations remain
disabled.

The branch-accounting journeys (`TestPreApprovalRehearsalUnaccountedEpicHistory`
and `TestPreApprovalRehearsalEpicHistory`) use real commit graphs and stubbed
GitHub responses. They refuse a direct commit and a merge made without a
recorded attempt, identify the first unaccounted commit after a verified
merge, and check the exact fetched tips, parents and trees, including a
tracking tip that changes during GitHub observation and a fetched merge with
an incorrect second parent. They refuse a default tip with the same tree
as the run's starting commit but divergent ancestry, and allow an independent
descendant. They catch a checked task commit, a whole individual commit of a
handed-off or checked task, a task reached through a merge's second parent
and an entire epic merge that reach the default branch before landing. A
shallow history hiding the task behind that second parent is refused before
the task can be missed. They also refuse marked cherry-picks and matching
unmarked replays, including an amended cherry-pick that retains its source marker, a
marked pick of an intermediate task merge, a marked pick of an empty checked
commit, a clean cherry-pick after a nearby context edit or a file rename,
manual squashes with independent additions, and copies of checked work
before hand-off. An intermediate checked version is also
caught after its task has merged into the epic, including work checked from
a later recorded merge. The independent context edit, rename and isolated
task-branch merge delta preserve permission. When a copied commit
contains several tasks, the refusal names each task and, if the entire
recorded epic is present, the run and its latest merge. The exact-history
journey reaches one, then both recorded epic merges through a second parent
and names the run, latest reachable merge and affected tasks. Cumulative
branch comparisons also catch a squash where a later task undid part of an
earlier one. Main takes changes through pull requests. For other manual
copies, replay matching covers the whole unedited change of a recorded
hand-off, checked version, individual non-merge commit or cumulative
recorded epic comparison when Git can apply it cleanly to the candidate
without changing its tree and the first parent did not already contain it.
A conflict applying the change to the candidate falls outside content
matching even if the task's own lines are identical (Mark, 2026-12-31,
PDN-b040fd). The adjacent-line copy rehearsal
(`TestPreApprovalRehearsalEpicHistoryAdjacentLineCopy`) edits the comment
immediately preceding the task's changed line on the default branch, then
copies that line unchanged in a separate commit without a source marker.
It confirms that Git reports a conflict applying the task change to the
copied commit and that the run gate, merge permit and attempt writer allow
the work with the known PR still open against the epic. Other manual copies
that match none of the complete changes also fall outside content matching,
including copies with edits to the task's own changed lines, partial copies
of a change, or copies of a merge commit's own delta without a source line.
Exact commit IDs, cherry-pick source lines and known PRs are independent
reasons for refusal. The known PRs stay open in the hand-off cases. A
retargeted PR is also detected when its squash merge has a different SHA
from the task head, including another task's PR and a retarget after the
merge attempt was recorded. Journal admission refuses an attempt whose base
precedes an already recorded merge. An earlier ordinary
PR that gains another file and edits the task's own lines after hand-off
is still caught if GitHub reports its squash merge during the run. The
recorded-version rehearsal exercises checks and hand-offs made before the
run, in a withdrawn earlier run and during the current run, including when
later checks or distinct replacement PRs supersede them. Each is tested
against exact commit history, source markers, a single-commit replay and
a replay of the net complete change with independent additions. Known
PRs are also independently retargeted and reported merged into main while
their replacement stays open against the epic. Earlier checked branches
can start at an older main commit. Work already on main when the run
starts, records of tasks outside the plan, and an earlier open PR aimed at
another branch preserve permission. An ordinary PR merged before the run,
independently advancing the default branch, renewing the plan and rebuilding
the ledger also preserve permission for fully accounted history.

The run-stop journeys (`TestPreApprovalRehearsalJudgeReturnsOnce`,
`TestPreApprovalRehearsalLoopJudgeHoldsTwice`,
`TestPreApprovalRehearsalLoopJudgeHoldBudgetPerTask`,
`TestPreApprovalRehearsalRedMainStopsUntilClear`,
`TestPreApprovalRehearsalHistoryViolationStopsRun`,
`TestPreApprovalRehearsalUnaccountedCommitStopsRun`,
`TestPreApprovalRehearsalProtectedChangeStopsRun`,
`TestPreApprovalRehearsalCheckDefinitionReturnsOnce`,
`TestPreApprovalRehearsalCheckDefinitionRepairResumesRun`,
`TestPreApprovalRehearsalWaitingMainDoesNotLatchStop`,
`TestPreApprovalRehearsalUncountedMergeStopsRun`,
`TestPreApprovalRehearsalExistingProjectStopPausesRun`,
`TestPreApprovalRehearsalPersonHoldStopsRun`,
`TestPreApprovalRehearsalRunWaitsForAnswer`,
`TestPreApprovalRehearsalRunReworkCap` and
`TestPreApprovalRehearsalWithdrawalStatusNamesDecision`) exercise the stop
and return gates in their own temporary repositories. The first judge HOLD
must return the work with the reason, and the second must stop the run after
rebuild. Red default-branch push CI must stop the run until a person clears
it, including after a green rerun and portable recovery. Pending CI cannot
create that stop. The loop rehearsal uses a stub judge with two HOLDs and
checks the builder receives the first reason and nothing is merged.

The landing-evidence journeys (`TestPreApprovalRehearsalLanding`) admit
before-landing check, review and human passes while tasks remain in the
epic. They require a draft with the exact endpoints, observe pending CI and
refuse a wrong tested tree, a ready PR or a different commit. Local checks
run on the epic head and a check that moves HEAD without changing its tree
does not count. The journeys retain the receipts through rebuild, export
and import, backup and restore. They bring a new same-tree main commit into
the epic through a recorded update and require fresh checks, CI and
validations on the new head. The two-task loop journey also leaves a
single landing draft open with whole-epic checks, CI and automatic
validation evidence. The loop's publication tests refuse to make the
landing draft ready through the ordinary path. A fetched default advance
during pending draft CI returns landing to `not-due`. A recorded red-CI run
stop refuses whole-epic checks, CI and validation evidence even after CI
turns green, until a person clears the stop.

`TestPreApprovalRehearsalLandingDecisionPage` also refuses incomplete commit
accounting, absent or unconfirmed later validation reasons on an approval,
a stale binding and out-of-order reviews. It keeps the primary opinion
separate from fid's facts, shows missing validation evidence and leaves the
judge sealed. Rebuild, export/import and backup/restore preserve the page
receipts, and a same-tree update requires a new page. The two-task loop
journey runs all three fresh whole-epic sessions using trusted instructions
on the exact detached head, after checks and draft CI, and retains their
receipts without landing the branch.

The whole-epic fix journeys
(`TestPreApprovalRehearsalLandingReviewSchedulesFix`,
`TestPreApprovalRehearsalLandingSeparateReviewSchedulesFix`,
`TestPreApprovalRehearsalLandingCISchedulesFix`,
`TestPreApprovalRehearsalLandingFailureMustBeCurrent`,
`TestPreApprovalRehearsalLandingFailureWhileWorkflowFinishes`,
`TestPreApprovalRehearsalLandingFixCombinesSources`,
`TestPreApprovalRehearsalLandingFixRequiresFinishedPlan` and
`TestPreApprovalRehearsalLandingFixStopsOnRedMain`) use the run's
repair work item for a current changes review or a twice-confirmed failed
draft job. An unrecorded or approving review, a different tested base,
a mismatched check-run link or a changed job on confirmation cannot
reserve repair work. Each repair needs its own Assured task evidence,
and rebuild, export/import and backup/restore retain the source and
resolution. The landing cap journeys
(`TestPreApprovalRehearsalLandingFixRespectsZeroReworkCap`,
`TestPreApprovalRehearsalLandingFixCapAcrossMerges` and
`TestPreApprovalRehearsalLandingFixUsesCurrentDefaultCap`) refuse an excess
automatic return on the original or recovered ledger. They count a combined
review and CI return once, retain the count after verified merges, and use
the current default policy even before a green draft receipt.
`TestPreApprovalRehearsalLoopRepairsLanding` runs the actual loop through
a failing local check and an unsettled failing draft, then a whole-epic
finding. It requires two fix PRs into the epic, one open landing draft,
historical failed local evidence and fresh evidence for the final head.

The practice repository is a local Git repository with its own copy of fid's ledger
and a stand-in for GitHub. Nothing is created on GitHub. For the unaccounted-commit
failure below, push the commit straight to the local repository's epic branch.

| What goes wrong | What should happen |
| --- | --- |
| You withdraw while a merge is on its way | No new merge, and fid says how that one ended |
| `main` moves after the page was made | Accepting is refused, and a new page is made |
| CI fails on a task | It goes back to its builder |
| CI fails on `main` after landing | Every automatic merge stops until a person clears it |
| GitHub's reply to a merge is lost | fid looks at GitHub, and doesn't merge twice |
| Someone pushes a commit to the epic branch by hand | The run stops and names the commit |
| A pull request is pointed at another branch at the last moment | The run stops and names the merge |
| A task changes a protected path | It isn't merged |
| A criterion is edited in the middle of a run | The run pauses, a new pre-approval shows only the changes, every started or built task needs a confirmation and a brief choice, and a task cannot be removed from the run |

1. For each row, read what fid said. Without other help, say what stopped and what would
   clear it.
2. Compare it with the right-hand column.

Pass if all nine did what the table says, and fid's words were enough each time.

```sh
fid epic validation pass FID-2ce33f V2 --actor human:mark --reason '<what you saw>'
```
