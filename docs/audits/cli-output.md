# Human CLI output audit

2026-12-18 · FID-b37c12 · Standard · source: `b1e8ea8c`

Most human output already has useful information, but only `status`, `show`
and `next` consistently use the display vocabulary. Receipts mix lowercase
plain text with uncoloured `✓` lines; refusals use a separate plain format.
The proposal below extends the existing vocabulary without boxing every
confirmation or changing JSON.

Authority at the time of the 2026-12-18 audit: the approved brief
(`git show db79923a:docs/briefs/FID-b37c12.md`),
[ADR-0013](../adr/0013-reset-fid-to-a-ledger-with-receipts.md),
[RESET](../../RESET.md), the display decisions under 1.3a/1.3b in
[`2026-10-31-reset-decisions.md`](../reset/2026-10-31-reset-decisions.md),
and [`06_DESIGN_PLAN_CLI.md`](../specs/06_DESIGN_PLAN_CLI.md), especially
sections 3, 7 and 8. The live help tree defines inventory coverage.

FID-194a01's five root help groups are merged and settled. FID-cb1a65 is
not in this source snapshot: the three renderers still use 72 columns.
Its approved brief (`git show 152c8484:docs/briefs/FID-cb1a65.md`) settles
terminal width, a tested minimum width, no upper cap, and a 72-column
fallback. That change
is the baseline for this proposal, not another follow-up. Its chosen floor
must be reused when it lands; this audit does not choose a competing one.
`review list` remains fixed at 72 and needs separate Assured work.

## Evidence and reading the inventory

The walk found **80 entries: the root, 35 top-level commands (including
`help` and `completion`), and 44 further subcommands**. Every entry has its
own row below. All help and grammar probes used a binary built from this
worktree and a temporary git repository. Additional success probes covered
planning commands, ledger operations, a tiny named check, hand-off, usage
and review/finding receipts. No real GitHub or agent process was invoked.

Evidence notation:

- **H**: reproduced `fid <row's command> --help`; for the root, `fid --help`.
  Bare root/parents also printed help and exited 0. All rows inherit H.
- **F**: reproduced a refusal with `fid <leaf> --bogus`, or
  `fid <parent> bogus` (`completion --bogus` for the generated parent).
  It prints plain stderr lines `error: …`,
  `reason: <code>; <details>`, optionally `next: …`. No colour roles,
  semantic symbols or terminal wrapping; the reason is cut after 200
  scalars plus `…`, and the shared message is bounded to 512 scalars.
  Every row inherits this grammar evidence except the explicit `help`
  exception. F also describes domain refusals routed through
  `internal/cli/human_failure.go`; extra evidence identifies exceptions.
- **P**: a success reproduction from the recipe below. **G**: a text
  golden relative to `cmd/fid/testdata/`. **T**: a test, with its source
  file relative to `cmd/fid/`. Tests/goldens were inspected; listing one
  here does not claim it ran in this session. Renderer source was checked
  alongside them, including prompts and variant output.
- **C/S** means display **colour roles / symbols**, on successful human
  output. `no/✓` means a literal mark without display colour. Refusals are
  uncoloured F unless stated otherwise. `—` means no next step. `F: some`
  means only the shared failure code's closed hint table supplies one;
  it is not a promise that every refusal includes a hint.
- **B** is a rounded overview/detail box, **L** plain lines, **R** a
  receipt, **H** plain Cobra help, **D** raw diagnostic JSON, **S** a
  generated shell script. Empty lists are silent unless stated otherwise.

For repeatable H/F/P probes, build outside the tree, then work only in a
temporary repository. Clear inherited Git repository selectors first:

```sh
go build -o /tmp/fid-cli-output ./cmd/fid
F=/tmp/fid-cli-output
audit_root=$(mktemp -d /tmp/fid-cli-output.XXXXXX)
unset GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR GIT_INDEX_FILE GIT_OBJECT_DIRECTORY
unset GIT_ALTERNATE_OBJECT_DIRECTORIES
export XDG_CONFIG_HOME="$audit_root/config" XDG_CACHE_HOME="$audit_root/cache"
export GIT_CEILING_DIRECTORIES="$audit_root" GIT_CONFIG_NOSYSTEM=1
export GIT_CONFIG_GLOBAL=/dev/null PAGER=cat
git init -q "$audit_root/repo"
cd "$audit_root/repo"
"$F" init --prefix AUD
```

Use `"$F"` wherever the tables say `fid`. Capture stdout and stderr
separately. The session additionally put refusing stubs named `gh`,
`codex` and `claude` first in `PATH`. Keep that guard for any workflow
reproduction; use the tests' stubs for successful delivery/remote states.
Never substitute this project's root for the temporary root.

P planning setup: create an epic with `issue create --kind epic --title
'Audit epic' --scheduling prioritised --actor human:audit
--idempotency-key epic`, then a task with `issue create --kind task --epic
<E> --title 'Audit task' --lane standard --actor human:audit
--idempotency-key task`. Substitute the printed IDs for `<E>` and `<T>`.
For P writes in the Plan work table and `epic validation add/update/remove`
use `--actor human:audit --idempotency-key <unique>`.
P commands name what to reproduce;
success fixtures for terminal approvals and remote completion are the named
tests, not instructions to contact a real service.

### See where things stand

| Command (after `fid`) | Success | Refusal | C/S | Width / paging | Next step | Success and exceptional refusal evidence (plus H/F) |
|---|---|---|---|---|---|---|
| `activity` | H | F, unknown child | no/no | No wrapping | Help footer | H |
| `activity list` | L: RFC3339 UTC timestamp and event name; empty is silent | F | no/no | No wrapping/pager | —; F: some | P: `activity list` after the planning writes; T `activity_test.go::TestActivityListAppliesFilters` |
| `artifact` | H | F, unknown child | no/no | No wrapping | Help footer | H |
| `artifact verify` | R: tab-separated Artifact ID and availability; `--example` emits an input template | F, input hint on invalid arguments | no/no | No wrapping/pager | —; F: help/template | T `artifact_compatibility_test.go::TestArtifactVerifyObservesLossAndRestorationWithoutIdentityMutation` asserts the human receipt; H and `artifact verify --example` show the template |
| `journal` | H | F, unknown child | no/no | No wrapping | Help footer | H |
| `journal inspect` | D: one JSON object, despite no `--json` | Missing event: plain `error:` and indented advice; missing positional: silent nonzero; grammar flags: F | no/no | No wrapping/pager | Missing event: check ID/journal directory | T `journal_test.go::TestJournalInspectCommandUsesDirectLegacyJSONWithoutRevert`; P: `journal inspect missing`, `journal inspect`; T `TestJournalInspectCommandRejectsMissingEventIDs` in that file |
| `show` | B: issue detail, labelled rows, criteria, children and evidence; title wraps | F | yes/✓ ✗ ⚠ ● ○ ◆ → as applicable | 72 now; settled terminal width; word/path/command wrapping; pager | Conditional actions in evidence/working rows; F missing ID: `fid issue list` | G `show/task.txt`, `show/wrap.txt`, `show/controls.txt`, `show/not-found.txt`; P: `show <T>` |
| `sql` | D: JSON array, including `[]`, despite no `--json` | SQL rejection: `error:` plus `rejected:`; other diagnostic errors plain; missing positional: silent nonzero; grammar flags: F | no/no | No wrapping/pager | Usually — | T `sql_test.go::TestSQLCommandAcceptsReadStatementsAsDirectLegacyJSON`, `TestSQLCommandRejectsMutationsWithDocumentedError`, `TestSQLCommandRequiresSingleQueryArgument`; P: `sql 'select 1 as n'`, `sql 'delete from issues'`, `sql` |
| `status` | B: needs you, merged, in progress, ready, backup/policy warnings; explicit empty hint | F | yes/✓ ✗ ⚠ ● ○ ◆ → | 72 now; settled terminal width; wraps prose/commands, cuts row titles; pager | Per actionable item; `--all` for hidden rows | G `status/work.txt`, `status/empty.txt`, `status/backup-failed.txt`, `status/policy-no-file.txt`; P: `status` |

### Plan work

| Command | Success | Refusal | C/S | Width / paging | Next step | Evidence (plus H/F) |
|---|---|---|---|---|---|---|
| `issue` | H | F | no/no | None | Help footer | H |
| `issue ac` | H | F | no/no | None | Help footer | H |
| `issue ac add` | R: `added AC <id> on <task> (ordinal N): "text"` | F | no/no | None | —; F: some | P: `issue ac add <T> --ordinal 1 --text 'Output is readable'`; T `issue_ac_test.go::TestIssueACAddCommandAddsAcceptanceCriterionAndPrintsConfirmation` |
| `issue ac list` | L: numbered criterion prose; empty silent | F | no/no | None | —; F: some | P: `issue ac list <T>`; T `issue_ac_test.go::TestIssueACListCommandMatchesClosedHumanAndJSONContracts` |
| `issue create` | R: lowercase `created issue`, ID, kind, quoted title, optional title-case lane | F; duplicate sequence can suggest retry sequence | no/no | None | —; F: some | P setup; T `issue_test.go::TestIssueCreateSupportsHierarchyAndAuthoringFlags`; `issue_create_sequence_test.go::TestIssueCreateTakenSequenceRefusal` |
| `issue get` | L: `ID \| raw_state \| title` | F | no/no | None | —; F: some | P: `issue get <T>`; T `issue_test.go::TestIssueGetHumanSuccessUsesStdout` |
| `issue label` | H | F | no/no | None | Help footer | H |
| `issue label add` | R: lowercase `added label "…" to <id>` | F | no/no | None | —; F: some | P: first `label add audit`, then `issue label add <T> audit`; T `issue_label_test.go::TestIssueLabelAddPreservesExistingLabelsAndProjectsActivity` |
| `issue label remove` | R: lowercase `removed label "…" from <id>` | F | no/no | None | —; F: some | P: `issue label remove <T> audit`; T `issue_label_test.go::TestIssueLabelRemovePreservesRemainingLabelsAndProjectsActivity` |
| `issue list` | L: one pipe-separated ID/state/title row per issue; empty silent | F | no/no | None | —; F: some | P: `issue list`; T `issue_list_test.go::TestIssueListFiltersAndOrdering` |
| `issue move` | R: `moved <task>: <old epic> → <new epic> · actor · reason` | F | no/→ separator | None | —; F: some | T `issue_move_test.go::TestIssueMovePersonJourney` supplies the move fixture; formatter `cmd/fid/issue_move.go` |
| `issue transition` | R: `transitioned …: raw_state → raw_state`; task/epic cancellation: `✓ Cancelled <id>` | F; protected task edges suggest the right command | no/→ or ✓ | None | —; F: some | P: `issue transition <T> --to cancelled --reason 'Fixture done'`; T `issue_transition_test.go::TestIssueTransitionChangesStateAndPrintsConfirmation`; G `hold-lifecycle/cancel.txt` |
| `issue update` | R/L: lowercase `updated <id>:` then changed fields with ASCII `->`; lane-only receipt uses `· Standard` | F | no/no | None | —; F: some | P: `issue update <T> --title 'Updated audit task'`; T `issue_update_test.go::TestIssueUpdateChangesFieldsAndPrintsConfirmation`, `TestIssueUpdateSingleFieldPrintsExactlyOneChangedFieldLine` |
| `label` | H | F | no/no | None | Help footer | H |
| `label add` | R: lowercase `created label "name"` | F | no/no | None | —; F: some | P: `label add audit`; T `label_test.go::TestLabelAddCreatesOneRowInOneEventWithoutActivityLog` |
| `label list` | L: one name per line; empty silent; stored label colour unused | F | no/no | None | —; F: some | P: `label list`; T `label_test.go::TestLabelListMatchesClosedHumanAndJSONContracts` |
| `link` | H | F | no/no | None | Help footer | H |
| `link add` | R/L: `linked …`, then indented inverse link | F | no/no | None | —; F: some | P: `link add <T> relates_to <E> --from-type issue --to-type issue`; T `link_test.go::TestLinkAddCreatesDeclaredAndInverseRowsInOneJournalEvent` |
| `link list` | L: direction, raw relation name, other ID; empty silent | F | no/no | None | —; F: some | P: `link list <T> --type issue`; T `link_test.go::TestLinkListEmptyResult` |
| `link remove` | R/L: `removed link …`, then indented inverse removal | F | no/no | None | —; F: some | P: `link remove <T> relates_to <E> --from-type issue --to-type issue`; T `link_test.go::TestLinkRemoveDeletesDeclaredAndInverseRowsInOneJournalEvent` |

### Work a task (agents and the loop)

| Command | Success | Refusal | C/S | Width / paging | Next step | Evidence (plus H/F) |
|---|---|---|---|---|---|---|
| `check` | R/L: `● Checking name…`, then ✓ passed/counts, ⚠ passed/not counting, or ✗ outcome; indented kept paths; empty set has receipt | F after unsuccessful results; slot waits on stderr | no/● ✓ ⚠ ✗ | No wrapping/pager; escaped child output streams only to a terminal | Counts-for-hand-off wording; F: some | G `check/passed.txt`, `check/failed.txt`, `check/dirty.txt`, `check/unknown.txt`; T `check_test.go::TestLeanCheckDefaultsToAnEmptyRequiredSetAndRecordsTheRetry`; source `cmd/fid/check.go` |
| `done` | R: `✓ Completed … · merged with CI green`, or `✓ Closed … · reason`; reconciliation: plain Completed/Waiting/Refused/GitHub unavailable rows; explicit no-tasks message | F for single task/epic; reconciliation carries refusals inside successful stdout | no/✓ for single receipt | None | Reconciliation appends repair advice inline; F: done hints | T `done_flow_test.go::TestDoneCompletesReviewedTasksAndReplays`; `reconcile_test.go::TestReconcileMixedOutcomesAndRetry` (human assertions); `epic_done_test.go::TestEpicDoneAllCancelledNeedsYouAndText`; formatter `cmd/fid/done.go` |
| `handoff` | R: `✓ Handed <task> to review · N checks passed · PR #N` | F | no/✓ | None | Result names review; F: check/policy repairs | G `handoff/passed.txt`, `handoff/checks-unsatisfied.txt` |
| `heartbeat` | R: `✓ Held <task> until <local clock>` | F | no/✓ | None | —; stale hold: `fid next` | G `hold-lifecycle/heartbeat.txt`, `hold-lifecycle/actor-mismatch.txt` |
| `next` | B for preview, take, resume, review, none and `--explain` | F | yes/○ ● ⚠ ◆ → | 72 now; settled terminal width; wraps/cuts like status; no pager | Usually `show` or `next --explain`; empty queue has none | G `next/next.txt`, `next/taken.txt`, `next/explain.txt`, `next/empty.txt`, `work-selection/primary.txt` |
| `park` | R: `✓ Parked <task> · back in the queue / kept for this worktree / waiting for a person's answer` | F | no/✓ | None | —; F: some | G `hold-lifecycle/park-started.txt`, `hold-lifecycle/park-unstarted.txt`, `waiting/park.txt`, `hold-lifecycle/bare-park.txt` |
| `review` | H | F | no/no | None | Help footer | H |
| `review list` | B: stream/verdict/freshness, reviewer/model/session, fingerprint, findings/closures; explicit empty | F | header role only/incidental → in closure prose | Fixed 72; prose wraps; no pager | —; F: some | G `review/list.txt`, `finding/responses-list.txt`; T `review_golden_test.go::TestReviewGolden`; source `internal/reviewwork/text.go` |
| `review post` | R/L: `✓ Posted <id>` and `⚠ Pending PR comment for <id>`; can print nothing if nothing needs posting | F for bad round; delivery pending is a successful result | no/✓ ⚠ | None | Pending line gives no retry command | T `review_post_test.go::TestReviewPostingPendingAndRetry` supplies offline/success delivery fixtures; formatter `cmd/fid/review_post.go`; pending reproduced with refusing `gh` stub |
| `review record` | R: `✓ Recorded review <id> · stream · verdict`; judge uses plain sealed/revealed text; `--example` emits input template | F, help/template hint for invalid input | no/✓ for ordinary review | None | —; F: help/template | T `review_round_test.go::TestReviewRoundCourierAndRetry` supplies round fixture; `judge_views_test.go::TestJudgeSealedSurfaces`; formatter `cmd/fid/review.go`; human ordinary receipt reproduced in temporary workflow |
| `start` | R: `✓ Started <task> · Lane`, or `✓ <task> is already started · Lane` | F | no/✓ | None | —; unset lane/stale hold: hint | G `start/start.txt`, `start/already-started.txt`, `start/lane-not-set.txt` |
| `usage` | H | F | no/no | None | Help footer | H |
| `usage record` | R: `✓ Recorded <integer> tokens for <task> (<role>)` | F | no/✓ | None | —; F: some | T `usage_test.go::TestUsageRecord` supplies fixture input `internal/usagerecord/testdata/codex.jsonl`; formatter `cmd/fid/usage.go`; human receipt reproduced with that input, no agent process |

### Decide as a person

| Command | Success | Refusal | C/S | Width / paging | Next step | Evidence (plus H/F) |
|---|---|---|---|---|---|---|
| `accept` | R: `✓ Accepted <issue> · decision <id>`, per argument | F | no/✓ | None | —; F: some | G `work-decisions/accept.txt`; T `accept_test.go` |
| `answer` | R: `✓ Answered <task> · it resumes in <path>` | F | no/✓ | None | Names resume worktree | G `waiting/answer.txt`, `waiting/agent-answer.txt` |
| `approve` | Plain evidence preview/typed-ID prompt on stderr; R `✓ Approved <task> · decision <id>` on stdout | F; declining/EOF prints `Approval cancelled; nothing recorded` on stderr and exits 0 | no/✓ receipt | None; diffstat and evidence unwrapped; no pager | `Type <ID> to approve:` | G `approve/prompt.txt`, `approve/earlier-current.txt`; T `approve_terminal_test.go::TestApproveRealTerminalBoundaries`; P: nonterminal `approve <T> --actor human:audit --reason Audit` |
| `epic` | H | F | no/no | None | Help footer | H |
| `epic approve` | Plain plan/VALIDATIONS/typed-ID preview on stderr; R `✓ epic.approve · <epic>` | F; declining/EOF prints cancellation on stderr, exit 0 | no/✓ receipt | None/pager absent | `Type <ID> to approve:` | T `epic_approval_test.go::TestEpicApprovalTerminalAndPersonBoundary`; formatter `cmd/fid/epic.go`; P: nonterminal `epic approve <E> --actor human:audit --reason Audit` |
| `epic validation` | H | F | no/no | None | Help footer | H |
| `epic validation add` | R: `✓ epic.validation.add · <epic>`; possible soft-cap ⚠ line | F | no/✓ ⚠ | None | —; F: some | P: `epic validation add <E> --claim Audited --verifier human --recipe docs/audit.md`; T `epic_validation_test.go::TestEpicValidationLifecycle` |
| `epic validation pass` | R: `✓ epic.validation.pass · <epic>` | F | no/✓ | None | —; F: some | T `epic_validation_test.go::TestEpicValidationPersonPassAndClose`, `epic_verify_test.go::TestEpicValidationPersonPassGuards`; common human formatter `cmd/fid/epic.go::writeEpicResult` |
| `epic validation remove` | R: `✓ epic.validation.remove · <epic>` | F | no/✓ | None | —; F: some | P after add: `epic validation remove <E> V1`; T `epic_validation_test.go::TestEpicValidationLifecycle` |
| `epic validation update` | R: `✓ epic.validation.update · <epic>` | F | no/✓ | None | —; F: some | P before remove: `epic validation update <E> V1 --claim 'Audited again' --verifier human --recipe docs/audit.md`; T `epic_validation_test.go::TestEpicValidationLifecycle` |
| `epic validation verify` | R/L: `✓ epic.validation.verify · <epic>` then `✓/✗ <validation> <outcome> · <commit>`; warnings; failed validation can still mean command succeeded | F for invalid invocation/environment; slot waits on stderr | no/✓ ✗ ⚠ | None | —; F: some | T `epic_verify_test.go::TestEpicValidationVerifyUsesCleanDefaultAndRecordsFailures` checks human passed/failed output; formatter `cmd/fid/epic.go::writeEpicResult` |
| `finding` | H | F | no/no | None | Help footer | H |
| `finding answer` | R: `✓ Answered <finding> · text` | F | no/✓ | None | —; F: some | G `finding/answer.txt`; T `finding_response_test.go::TestFindingResponseRefusals` |
| `finding close` | R: `✓ Closed <finding> · decision <id> · reason` | F | no/✓ | None | —; F: some | G `finding/close.txt`; T `finding_closure_test.go::TestFindingClosureRefusals` |
| `finding defer` | R: `✓ Deferred <finding> → <task> · title` | F | no/✓ → | None | Names new task; no command | G `finding/defer.txt`; T `finding_response_test.go::TestFindingResponseRefusals` |
| `hold` | R: `✓ Held <task> · reason` | F | no/✓ | None | —; F: some | T `judge_test.go::TestJudgeHoldRefusals`, `judge_views_test.go::TestPersonHoldBeforeReviews` supply fixtures; formatter `cmd/fid/hold.go`; human receipt reproduced on the temporary hand-off |
| `rework` | H | F | no/no | None | Help footer | H |
| `rework allow` | R: `✓ Allowed N more rework rounds for <task> · guidance` | F | no/✓ | None | —; F: some | G `work-decisions/allowance.txt`; T `rework_allowance_test.go::TestReworkAllowanceServesBuilderWithGuidance` |
| `takeover` | R: `✓ Took over <task> · it's yours in this worktree` | F | no/✓ | None | —; F: some | G `hold-lifecycle/takeover.txt`, `hold-lifecycle/agent-takeover.txt` |
| `waive` | Plain floor/path/lane/typed-ID preview on stderr; R `✓ Waived <task> · decision <id>` on stdout | F; declining/EOF prints `Waiver cancelled; nothing recorded` on stderr, exit 0 | no/✓ receipt, → lane separator | None/pager absent | `Type <ID> to waive:` | G `waive/prompt.txt`; T `waive_actions_test.go::TestWaiveRefusalsAndCancellation`, `waive_terminal_test.go::TestWaiveRealTerminalBoundaries`; human formatter `cmd/fid/waive.go`; P: nonterminal `waive <T> --actor human:audit --reason Audit --lane routine` |

### Look after the ledger

| Command | Success | Refusal | C/S | Width / paging | Next step | Evidence (plus H/F) |
|---|---|---|---|---|---|---|
| `backup` | R: lowercase `backup pushed:` or `backup unchanged:`, project folder and commit | F | no/no | None | —; F: some | T `backup_test.go::TestBackupTextOutputNamesFolderAndCommit`; `backup_failure_test.go::TestBackupUnreachableTargetNamesGitsReason` |
| `export` | H | F | no/no | None | Help footer | H |
| `export create` | R: tab-separated archive path/digest | F | no/no | None | —; F: some | P: `export create "$audit_root/archive.zip"`; T `export_test.go::TestExportCreateValidateAndImportUsesClosedTargetConflict` |
| `export import` | R: tab-separated target root/project ID | F | no/no | None | —; F: some | P: `git init -q "$audit_root/imported"`, then `export import "$audit_root/archive.zip" --repository "$audit_root/imported" --idempotency-key import` (no actor); T `export_test.go::TestExportCreateValidateAndImportUsesClosedTargetConflict` |
| `export validate` | R: tab-separated archive path/`valid` | F, invalid-archive summary; nested checks omitted from human reason | no/no | None | —; F: some | P: `export validate "$audit_root/archive.zip"`; T `export_test.go::TestExportValidateRendersInvalidArchiveChecks` |
| `init` | L: initialized ledger path, project ID, instruction to commit identity; optional backup question/save line on stdout | F; backup setup failure explicitly says ledger initialized | no/no | None | Commit `.fid.toml`; optional backup question | P: `init --prefix AUD` and repeat for refusal; T `init_backup_config_test.go::TestInitBackupTargetPrompt`, `init_backup_failure_test.go::TestInitReportsIdentityWhenBackupTargetSaveFails` |
| `maintenance` | H | F | no/no | None | Help footer | H |
| `maintenance check` | R: `maintenance check: pass` or `warn`; no finding details on warn success | F; journal divergence adds plain `error:`/`warning:` findings with locations | no/no | None | Usually — | P: `maintenance check`; T `maintenance_response_test.go::TestMaintenanceCheckHumanFindingsEscapeControls`; `journal_verify_test.go::TestJournalVerifyReportsEveryInvalidLineWithoutWriting` |
| `maintenance vacuum` | No reachable success; always refuses capability | F: capability-unavailable, including internal capability/phase detail | no/no | None | — | P: `maintenance vacuum`; T `maintenance_vacuum_test.go::TestMaintenanceVacuumCommandIsUnavailableAndPreservesState` |
| `rebuild` | L: `rebuilding <db> from journal...`, counts, schema, elapsed, optional upgrades, `rebuild complete`; printed after work | F | no/no | None | —; F: some | P: `rebuild`; T `rebuild_test.go::TestRebuildCommandReplaysJournalAndReportsCounts`, `TestRebuildHumanNamesAHeldLockByAbsolutePath` |
| `restore` | R: lowercase restored project folder, commit and ledger path | F | no/no | None | —; F: some | T `restore_test.go::TestRestoreTextOutputNamesFolderCommitAndLedger`; `restore_failure_test.go::TestRestoreFailuresAreTypedAndChangeNothing` |

### Root and additional commands

| Command | Success | Refusal | C/S | Width / paging | Next step | Evidence |
|---|---|---|---|---|---|---|
| root (`fid`) | H: purpose, status starting point, five groups, additional commands | F for unknown command | no/no | None/pager absent | `fid status`; help footer | H/F; T `root_help_test.go::TestRootHelpGroups` |
| `help` | H for root or requested path | `help bogus`: root help on stdout, exit 0; no refusal | no/no | None | Help footer | P: `help`, `help issue`, `help bogus`; H: `help --help` |
| `completion` | H, shell installation prose in long help | F | no/no | None | Choose shell, per-shell setup instructions | H/F |
| `completion bash` | S: bash completion script | F | no/no | Preserve script bytes; no wrapping/pager | Installation guidance in help, not script receipt | P: `completion bash`; H/F |
| `completion fish` | S: fish completion script | F | no/no | Preserve script bytes; no wrapping/pager | As above | P: `completion fish`; H/F |
| `completion powershell` | S: PowerShell completion script | F | no/no | Preserve script bytes; no wrapping/pager | As above | P: `completion powershell`; H/F |
| `completion zsh` | S: zsh completion script | F | no/no | Preserve script bytes; no wrapping/pager | As above | P: `completion zsh`; H/F |

`fid --version` is a flag, not another command: one plain build-information
line, no discovery, wrapping, colour or next step. T
`version_test.go::TestVersionFlagOutsideWorkspace` and
`TestFormatBuildVersion` cover it. The approved input-template outputs
(`artifact verify --example`, `review record --example`) and completion
scripts are data: decoration would corrupt their use.

Shared stderr warnings also matter: `cmd/fid/journal_warnings.go` prints
plain `warning: applied journal file … changed; rebuilding projection` (or
`projection needs rebuilding` for inspection), even before an eventual
refusal. Evidence: `journal_edits_test.go::TestJournalEditsCommandWarning`
and `journal_inspect_edits_test.go::TestJournalInspectEditedHistoryWarningMatchesProjection`.

## Proposed house style

These are proposals for Mark's choice, not new contracts implemented here.
Retain the existing stream and exit semantics, JSON, evidence selection,
ordering and action authority. Formatting work must not discard evidence.

| Element | Proposed rule | Basis / extension |
|---|---|---|
| Box | A read combining several sections or a decision preview earns a rounded box. Keep `status`, `show`, `next`, `review list`; give approval/waiver/epic previews the same frame. A simple list uses aligned rows without an outer frame. | Existing overview boxes; extending them to previews is a proposal (Q1). |
| Receipt | One `✓ Past-tense verb <ID> · useful result` line, with indented details only when needed. Multiple objects get one receipt each. Do not add a box or gratuitous next step. An update with several fields keeps its changed-value lines. | Existing `start`/`handoff`; extend to older lowercase/tab receipts. |
| Headings | Bold/header role for the view's title; uppercase section headings; label role for row labels. Two-space section/body indentation, continuations aligned under their own text, blank lines between sections. Put today's local `YYYY-MM-DD` in the view border when useful; `show` keeps ID/kind. | Existing status/show/next. |
| IDs and values | ID role (cyan) for identifiers wherever they appear, never cut an ID, fingerprint, command argument or structured path. Human states use `StateText`: `to do`, `in progress`, `in review`; lanes `Routine`, `Standard`, `Assured`. Use `·` between facts, `→` between changed states/objects, quote user titles when embedded in receipts. | Display roles, reference rows and state formatter already exist; several older outputs differ. |
| Times | Local `HH:MM` today, `YYYY-MM-DD HH:MM` on other days using `display.Clock`; keep date/time together when wrapping. View dates use `YYYY-MM-DD`. Relative backup age and the merged detail's explicit full date/time remain their useful existing forms. | Existing show/next/heartbeat, with activity and approval dates to align. |
| Roles | Header bold, ID cyan, error red, warning yellow, success green, muted dim, label magenta; normal text uncoloured. Use semantic roles, not literal ANSI. A stored label colour must not override meaning. | Exact roles in `internal/display/color.go`; stored-label decision is Q8. |
| Symbols | `✓` succeeded/completed, `✗` refusal/error or cancelled, `⚠` warning, `●` started, `○` unstarted/empty, `◆` epic, `→` next action. Cancelled is muted; a refusal is error red. Keep words as well as marks, so colour never carries meaning alone. | Existing symbols; colouring receipts/refusals is an extension. |
| Refusal | Unboxed stderr: `✗ error: <summary>`, then indented `reason: <code>; <key evidence>`, then `→ <action>` when known. Keep the typed reason visible, escape user controls first, and preserve the present message/reason budgets before wrapping. Empty positional errors must become visible. | Extends shared F; retain its useful labels and reason codes. Q2 settles exact glyph/label syntax. |
| Warning | Unboxed `⚠ <summary>` in the warning role, with an optional indented `→` step. Use the same shape inside boxes. Preserve the warning's current stream; pending delivery remains a warning on a successful canonical write. | Status warnings already use this vocabulary; shared journal warnings and delivery receipts do not. |
| Next step | One first-line `→` per independent action, indented under the item; continuation lines align with command text. Use the public CLI spelling and a concrete ID where available. Do not turn prose alternatives into one copyable shell command; explain alternatives, then show each command. | Existing status/next step layout; replace plain `next:` and ad hoc inline advice after Q2. |
| Width | Use FID-cb1a65's resolved terminal width and floor, without an upper cap; fallback **72** when stdout is not a terminal or size is unknown. Renderers receive width from the adapter. For stderr-only blocks/previews, resolve the destination terminal the same way (Q3). | Settled for status/show/next; proposed elsewhere. |
| Wrapping | Prose wraps at spaces with `Wrap`; structured paths with spaces stay whole via literal spans. Commands use `WrapCommand`, keeping flag/value and adding a trailing ` \` continuation. Titles in list/reference rows may end in `…`; a detail heading's title wraps in full. Long indivisible words/paths may exceed width; never silently cut evidence. | Current display helpers and show's full-title rule. |
| Nonterminal / `NO_COLOR` | No ANSI when the destination isn't a terminal, or `NO_COLOR` is nonempty; an empty value keeps automatic terminal colour. Keep Unicode symbols, borders and useful text in pipes. No pager off terminal. `NO_COLOR` removes colour only, not layout or symbols. | Existing `NewRenderer`; extend consistently to new output and stderr. |
| Pager | Keep the existing status/show pager. Propose it also for long read-only lists and `review list`, using `$PAGER` or `less`, `LESS=FRX` only if unset, direct output on unavailable pager. Keep receipts/check progress unpaged. Preview confirmation must stay visible outside any pager (Q4). | Existing `display.Page`; extra callers need Mark's decision. |
| Help | Imperative, sentence case, one line, no final full stop in `Short` or flag descriptions. Long prose uses sentences and punctuation; show actions/inputs/examples with actual command spellings. Preserve settled root groups, Cobra layout and generated templates/scripts. | Proposal (Q5): most hand-written Shorts currently end in `.`, Cobra's root `help`/`completion` Shorts do not. |
| Empty/data output | Name an empty human list (`○ No labels`, `○ No matching issues`, etc.). Preserve raw diagnostic JSON and input templates, completion scripts and the version line as explicit exceptions for now (Q6/Q7). | Existing boxes explain empty results; older lists are silent. |

Display width currently counts one column per rune, excluding ANSI; it is
not Unicode grapheme/cell width. FID-e48398 already owns wide characters
and the possible width dependency. Reuse that work; no new dependency or
duplicate follow-up is proposed here. Control escaping remains essential
before layout/colour, including user titles, paths, reasons and child output.

## Gaps by command

Every F caller inherits **G1** (plain refusal, no width-aware layout) and
every help entry inherits **G2** (help tone/punctuation policy). The table
spells out successes and exceptions. S = a local formatter/wording change;
M = several variants or a shared layout; L = a contract/design expansion
that must be split before implementation. These are effort estimates,
not quality gates. Rows group only identical gaps; each named command is
covered by the inventory above.

| Commands | Gap relative to proposal | Size | Follow-up |
|---|---|---|---|
| All F callers, including root/parents/completion grammar | G1: no error/warning roles or symbols, no terminal wrapping, plain `next:`; source budgets are cuts, not layout. Keep codes and bounded evidence. | M | 2, 3 |
| All help entries, including root/parents | G2: manual Shorts mostly end in `.`, generated Shorts do not; flag descriptions mix case; help never wraps to terminal width. Recommend punctuation/case cleanup, leave Cobra layout. `finding` says only person's decisions although it also accepts builder responses; epic validation verbs all say “Change”. | M | 1, 12, 13 |
| `status`, `show`, `next` | No additional success-style task: width is settled by FID-cb1a65. Preserve their distinct wrapping/cutting and pager rules. Shared F/G2 still apply. | — | 3, 13 only |
| `activity list` | Raw UTC time and raw event names; no header/ID roles or empty message; no width/pager. | M | 4 |
| `artifact verify` | Tab-separated observation rather than semantic receipt; missing availability should look like a warning without claiming command failure. Input template stays data. | S | 8 |
| `issue get`, `issue list` | Pipe separators, raw workflow states, no roles/marks, full unbounded row titles, silent empty list; no next step to detail. Avoid making `get` a second full `show`. | M | 4 |
| `issue ac list` | Unbounded plain prose, silent empty; no heading/roles or wrapped continuation. | S | 4 |
| `issue create`, `issue ac add`, `issue label add`, `issue label remove` | Lowercase plain receipts; no success/ID roles; potentially long quoted title/criterion. | S each | 5 |
| `issue move` | Lowercase uncoloured receipt; long reason unwrapped; keep source/target IDs and actor attribution. | S | 5 |
| `issue update` | Lowercase header, ASCII `->`, unwrapped changed values; lane-only variant differs. Preserve all before/after values. | M | 5 |
| `issue transition` | Plain lowercase state receipt vs literal `✓ Cancelled`; raw state spellings, no roles/wrapping. Cancelled-state rows must stay muted while successful cancellation receipt is success. | S | 5 |
| `label add`, `label list` | Plain receipt/name list, no semantic roles, empty message, wrapping/pager; stored label colour unused (Q8). | S | 6 |
| `link add`, `link remove` | Plain receipt/inverse detail; no roles or width-aware layout. Keep both directions. | S | 6 |
| `link list` | Raw directions/relation names, no ID roles/empty state/layout. | S | 6 |
| `start`, `heartbeat`, `park`, `takeover` | Already concise `✓` receipts; lack semantic colour/ID roles and wrapping. | S each | 7 |
| `handoff` | Same receipt gap; `1 checks passed` also needs singular agreement. | S | 7 |
| `check` | Progress/result marks have no colour roles; kept paths/warnings unwrapped; slot wait stderr is plain. Preserve escaped child stream and result qualification. | M | 7 |
| `done` | Single/epic receipts uncoloured; reconciliation lacks status marks/roles and embeds repair advice inline. Empty message differs from symbol vocabulary. | M | 7 |
| `usage record` | Literal success mark, no roles/wrapping; exact integer receipt vs abbreviated overview is useful, not a defect. | S | 7 |
| `accept`, `answer`, `hold`, `rework allow` | Literal `✓`, unwrapped reasons/guidance/worktree paths, no ID roles. Answer's resume path is useful but needs structured path protection. | S each | 7 |
| `review list` | Fixed 72; only header role, plain IDs/verdict/freshness/finding severity; no state marks or pager; location paths are ordinary wrapped prose. | M | 9 |
| `review record` | Literal `✓` for ordinary review; judge text has a different receipt shape. No ID/semantic roles/wrapping; template remains data. | S | 10 |
| `review post` | Literal ✓/⚠ without roles/wrapping; pending line has no `fid review post <round>` hint; successful no-op can be silent. | S | 10 |
| `finding answer`, `finding close`, `finding defer` | Literal marks, no roles/wrapping; long text/reason/title unbounded; deferral's new task could have a detail action when useful. | S each | 10 |
| `approve`, `waive` | Plain unwrapped previews despite multiple evidence sections; no roles; receipts literal `✓`; cancellation differs from warnings. Must retain full evidence, typed-ID prompt and stream/exit behaviour. | M | 11 |
| `epic approve` | Plain plan/VALIDATIONS preview, no roles/wrapping; receipt prints `epic.approve` instead of a human verb; generic failure advice can mention a review hand-off. | M | 12 |
| `epic validation add`, `update`, `remove`, `pass` | Dotted operation names, no validation ID/claim in receipt, no roles/wrapping; generic failure advice can name a review hand-off. | S each | 12 |
| `epic validation verify` | Same operation-name gap; `✓` summary can precede failed evidence rows. Distinguish “recorded verification” from “validation passed”; retain outcomes/commit. | M | 12 |
| `backup`, `restore` | Lowercase plain receipts, long full commit/path; no success/ID roles or wrapping. Keep complete recorded references, not arbitrary shortening. | S each | 8 |
| `export create`, `import`, `validate` | Tab receipts without labels/roles/wrapping. Invalid-archive human summary drops nested check evidence; propose retaining actionable check detail without changing JSON. | M | 8 |
| `init` | Plain multiline result/prompt/commit advice; no roles or arrow; long paths unwrapped. Distinguish initialized ledger from optional backup-setup failure. | M | 8 |
| `maintenance check` | Plain outcome; successful warning omits findings; journal errors use repeated plain severity labels. Other nested findings can disappear from human refusal. | M | 8 |
| `maintenance vacuum` | No success renderer to align; capability/phase nouns in refusal are less helpful than a public explanation. Do not implement vacuum as polish. | S wording only | 8 |
| `rebuild` | Plain summary, `...` vs `…`, “rebuilding” printed after completion, no roles/wrapping. Render an honest completed receipt plus counts. | S | 8 |
| `journal inspect`, `sql` | Diagnostic JSON is an explicit proposed exception pending Q6. Domain refusal styles diverge from F; missing positional silently exits 7; diagnostic root-flag errors are plain single-line errors. Human summary/table conversion would be L and requires a separate approved contract task. | M for refusals | 3 |
| Shared journal-change warnings | Plain `warning:`, no role/mark/wrapping/action layout across commands. | S | 3 |
| root, `help`, `completion` parent | Settled grouping is adequate. Preserve Cobra's `help bogus` fallback unless Mark separately wants a behaviour change; punctuation is G2. | S | 13 |
| `completion bash`, `fish`, `powershell`, `zsh` | Script bytes should stay data; no success gap. Only shared grammar/help wording applies. | — | 3, 13 |
| `--version`, input `--example` modes | Explicit data exceptions; no styling gap. Template help still follows G2. | — | 13 |

## Proposed follow-up PRs

File these after Mark answers the questions. The order puts the written
decision and shared building blocks before adopters. Each row is one PR;
sizes include focused human goldens/tests for success, refusal, empty/no-op
and long values, with nonterminal/terminal/`NO_COLOR` coverage where relevant.
No renderer migration should change JSON, gate results or evidence selection.
For trust-boundary files, retain the existing behaviour tests in addition to
new presentation assertions; do not replace them with snapshots alone.

Keep the current dependency direction: `internal/display` already imports
`internal/cli`. Compose refusal parts with display at the `cmd/fid` boundary;
the shared refusal task needs plain parts from `cli` and must route the
adapters that currently call `cli.WriteHumanFailure` directly through that
boundary too. This avoids a reverse import cycle.

Lane calculation uses the **full** `[lanes.assured].paths` and each check's
`defined_by` in [`.fid.toml`](../../.fid.toml): docs/Markdown are Routine;
unlisted Go paths are Standard. In particular `cmd/fid/check.go`, `done.go`,
`epic.go`, `review.go` and `hold.go` are Standard paths, while
`cmd/fid/approve.go`, `cmd/fid/waive.go`, `internal/approvalwork/**`,
`internal/waiverwork/**`, `internal/reviewwork/**` and
`internal/checkread/**` are Assured. Presentation is not grounds to lower
those lanes. No PR below needs to edit policy, migrations, dependencies,
CI, Makefile, `internal/journal/**`, check execution/receipt packages or
completion generation. If it does, rescope and raise its lane first.

| Order | Task / commands | Paths (plus focused tests/goldens) | Lane by those paths | Size / dependency |
|---|---|---|---|---|
| 1 | Record Mark's chosen human style; all commands | `docs/specs/06_DESIGN_PLAN_CLI.md`, this audit or a linked decisions entry | Routine | S; answers first |
| 2 | Shared receipt, warning, next-step and stream-width rendering; no command migration | `internal/display/**`, `cmd/fid/display_environment.go` | Standard | M; after 1 and FID-cb1a65; reuse its floor/width API |
| 3 | Consistent refusals and journal-change warnings; all F callers, diagnostic domain/positional/root-flag failures | `internal/cli/human_failure.go`, `cmd/fid/failure_writer.go`, `canonical_request.go`, `check.go`, `done.go`, `hold_lifecycle.go`, `maintenance.go`, `root.go`, `journal_warnings.go`, `sql.go`, `journal.go`; their focused tests | Standard | M; after 2; shared renderer migration and direct-caller routing plus the two diagnostic adapters; leave contracts/exit codes intact except explicitly approved silent-positional repair |
| 4 | Readable planning/activity rows; `issue get/list`, `issue ac list`, `activity list` | `cmd/fid/issue_get_list.go`, `issue_ac.go`, `activity.go`; display row helpers from 2 | Standard | M; after 2; prose wrapping, states, empty rows, chosen paging |
| 5 | Issue mutation receipts; `issue create/update/transition/move`, `issue ac add`, `issue label add/remove` | `cmd/fid/issue_mutation_response.go`, `issue_helpers.go`, `issue_move.go`, `issue_ac.go`, `issue_label.go` | Standard | M; after 2 and 4 (shared `issue_ac.go`); preserve changed values and cancellation variants |
| 6 | Label/link output; `label add/list`, `link add/list/remove` | `cmd/fid/label.go`, `link.go` | Standard | M; after 2; both link directions and label colour decision |
| 7a | Session receipts; `start`, `heartbeat`, `park`, `takeover`, `handoff`, `usage record` | `cmd/fid/start.go`, `hold_lifecycle.go`, `handoff.go`, `usage.go` | Standard | M; after 2; wrap text/paths, roles, singular check count |
| 7b | Person decision receipts; `accept`, `answer`, `hold`, `rework allow` | `cmd/fid/accept.go`, `answer.go`, `hold.go`, `rework.go` | Standard | S; after 2; rendering only, no decision/gate changes |
| 7c | Check/completion outcomes; `check`, `done` including reconciliation/epics | `cmd/fid/check.go`, `done.go`; leave `internal/checkrun/**`, `checkrecord/**`, `checkread/**`, `donework/**`, `doneeval/**` alone | Standard | M; after 2; progress, qualification, waits, reconciliation next steps; child bytes remain escaped |
| 8a | Recovery receipts; `backup`, `restore`, `export create/import/validate`, `artifact verify` | `cmd/fid/backup.go`, `restore.go`, `export.go`, `artifact.go` | Standard | M; after 2; labelled references and existing invalid-archive detail, no archive/Artifact semantics change |
| 8b | Setup and projection diagnostics; `init`, `rebuild`, `maintenance check/vacuum` | `cmd/fid/init.go`, `init_backup_config.go`, `rebuild.go`, `maintenance.go` | Standard | M; after 2; expose existing findings in text, keep vacuum unavailable |
| 9 | Review detail display; `review list` | `internal/reviewwork/text.go`, `cmd/fid/review.go` | **Assured**, `internal/reviewwork/**` | M; after 2; width, roles, severity/state marks, paths, chosen pager; full evidence retained |
| 10 | Review delivery/finding receipts; `review record/post`, `finding answer/close/defer` | `cmd/fid/review.go`, `review_post.go`, `finding.go`, `finding_response.go`; leave `internal/reviewwork/**`, `reviewrecord/**`, `github/**` alone | Standard | M; after 2 and 9 (shared `review.go`); sealed judges and pending/no-op variants |
| 11 | Approval/waiver previews and receipts; `approve`, `waive` | `cmd/fid/approve.go`, `waive.go`, `internal/approvalwork/preview.go`, `internal/waiverwork/preview.go` | **Assured**, both command files and both internal packages | M; after 2 and Q4; preserve full evidence, terminal requirement, typed-ID confirmation, cancellation and binding; include these two commands' help wording |
| 12 | Epic previews and validation receipts; `epic approve`, `epic validation add/update/remove/pass/verify` | `cmd/fid/epic.go`, `epic_verify.go`; leave `internal/epicwork/**` gate logic alone | Standard | M; after 2 and Q4; human verbs, validation ID/claim, correct outcome summary and command-specific refusal advice; include these commands' Shorts |
| 13 | Hand-written help wording; root, remaining parents/leaves/flags including descriptor help | `cmd/fid/root.go`, other Standard command constructors, `input_descriptor_command.go`, `input_descriptors.go`, `review_input.go`; `internal/cli/input_render.go` only if descriptor prose needs it; `docs/specs/06_DESIGN_PLAN_CLI.md` | Standard (docs Routine); exclude `approve.go`/`waive.go` handled in 11 | M; after 1, 11, 12; preserve groups/Cobra templates and script bytes; use table-driven wording assertions |

Orders 7 and 8 are split explicitly so a receipt cleanup does not become
one PR touching most adapters. There is no L implementation PR: a future
diagnostic human view, should Mark choose it, needs a separate brief and
contract decision first. Existing FID-e48398 remains the owner of Unicode
cell width. FID-194a01 and FID-cb1a65 are dependencies already settled in
this epic, not proposed tasks to file again.

## Open style questions for Mark

1. **Which outputs earn a box?** Options: all output; multi-section reads
   and decision previews only; keep boxes on current reads alone.
   **Recommend multi-section reads and decision previews**, with simple
   lists unboxed and receipts concise. This is the ideal proposed extension;
   preview boxes are not existing behaviour.
2. **How should a refusal read?** Options: keep exact plain
   `error:/reason:/next:`; add colour only; use `✗ error:` plus reason and
   `→` action. **Recommend the last**, retaining code labels, bounded
   evidence, existing channels and exit statuses. This is the proposed ideal;
   current F has no semantic symbols/colour. Also approve making diagnostic
   missing-positional failures visible while preserving their current exit
   code, rather than silently exiting.
3. **Which terminal controls stderr layout?** Options: stdout for everything;
   each destination's own terminal; fixed 72 for stderr. **Recommend each
   destination's terminal**, with the same settled floor, unknown/nonterminal
   fallback of 72 and nonempty `NO_COLOR` suppression. This is the ideal
   extension; current display boxes use stdout, and refusals/previews do
   not resolve width.
4. **Where should paging expand?** Options: status/show only; long reads
   including lists/reviews; long reads and confirmation previews.
   **Recommend long reads including lists/reviews**, with any preview body
   paging considered separately and its typed-ID prompt always visible
   afterwards. This is the ideal for reading; existing behaviour pages only
   status/show. The first preview migration can wrap directly and leave
   previews unpaged.
5. **Should a help summary end in a full stop?** Options: all Shorts end in
   `.`, none do, or retain the current mix. **Recommend no final full stop**
   for one-line command/flag descriptions, with imperative sentence case and
   normal punctuation in long prose. This is an ideal convention consistent
   with Cobra's generated summaries, not today's hand-written majority.
6. **Should diagnostics gain a human view?** Options: keep raw JSON for
   `sql`/`journal inspect`; add human table/detail views with an explicit
   data mode; always convert raw JSON. **Recommend retaining raw JSON as an
   explicit exception for this polish series**, aligning only their refusal
   presentation. This preserves existing behaviour, not the ideal human
   reading experience; the machine/data-mode contract needs a separate
   approved brief before conversion. Input templates, completion scripts and
   `--version` should also keep their existing data/plain form.
7. **Should empty successful lists speak?** Options: silence; one muted `○`
   message; boxes with an empty section. **Recommend one muted `○` message**
   and a useful creation/detail action only when appropriate. This is the
   ideal extended from the overview boxes; older lists and some delivery
   no-ops are currently silent.
8. **Should stored label colours colour label names?** Options: honour them;
   use the semantic label role; leave all label text normal. **Recommend the
   semantic label role**, preserving a consistent accessible meaning and
   keeping stored colour in data. This is the ideal proposal; current
   `label list` prints plain names and ignores their colour.
9. **How much should a write receipt repeat?** Options: verb/ID only; verb/ID
   plus the useful result, preserving detailed changed fields; full boxed
   object. **Recommend verb/ID plus useful result**, such as validation
   ID/claim, new task ID, review verdict or hand-off PR. This is an ideal
   generalisation of `start`/`handoff`; keep exact token integers and full
   recorded references in details, and omit routine “next” commands.
10. **How should cancelled confirmations look?** Options: current plain
    cancellation sentence; muted `○ … cancelled; nothing recorded`; warning
    `⚠`. **Recommend muted `○`**, keeping stderr, exit 0 and no receipt.
    This is the proposed ideal, distinguishing an ordinary declined prompt
    from a failed command while preserving current confirmation semantics.
