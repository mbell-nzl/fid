# fid's first loop

`python3 -E -s /path/to/fid/loops/loop.py` runs in the build worktree, or
invoke the executable script directly. Use Python 3.9 or later, git, fid, gh and
the configured agent executable. The interpreter flags ignore Python environment
overrides and user site packages from startup, including for the private epic
loop and the agents' fid helper. The launcher refuses a manual
Python invocation without those flags before importing its loop modules.
Python uses only the standard library. This is fid's own copy, which RESET 3.3
promotes to the kit. The loop has no physical line limit and its prompts stay
short. The test-only Go package runs `selftest.sh` in `make test` and CI.
`make check-loop-selftest` runs the same guards alone.

`sh loops/selftest.sh` uses up to four test processes. Set `FID_SELFTEST_JOBS=1`,
`2`, or `3` to use fewer. Run one case with
`sh loops/selftest.sh Selftest.test_initial_heartbeat_precedes_agent`.
The pre-approval instruction rehearsal is
`sh loops/selftest.sh Selftest.test_agents_take_instructions_from_default_branch`.
It commits rewritten instructions, skills and settings in a task checkout,
moves the declared default branch, then checks what each stub agent sees at
launch and in the task's Git diff.

The self-test launches small stubs from `selftest_stubs.py`, so each fid,
gh or agent call avoids importing the test framework. Heartbeat scenarios
coordinate through FIFOs in their temporary repository instead of sleeps.
Scenarios have no separate wall-clock timeout: the enclosing Go test or fid
check owns the watchdog. The loop's five-second version probe and three-minute
retry budget are unchanged.

The self-test's `isolated_env`, adapted from jig v0.1.1, removes inherited
`GIT_*`, `LOOP_*` and `STUB_*` settings and ignores global and system git
configuration, including signing. Fixtures use temporary XDG directories.
`maintenance.auto=false` and `gc.auto=0` are passed through git's environment
configuration to every fixture command and descendant, starting with `git init`.
This prevents background maintenance from racing fixture cleanup over
`.git/objects/maintenance.lock`.

Invoke the loop launcher from your accepted copy of the default-branch code.
Before starting, initialise fid, configure a backup target and git identity, authenticate gh,
and refresh `origin/<default>` yourself (`git fetch origin`). The loop reads
that local policy and base. It fetches the default branch only immediately
before an automatic merge; fid itself never fetches. Set `origin/HEAD` to the default
branch. Briefs must already be on that branch, as described in
[docs/briefs/README.md](../docs/briefs/README.md). Start with a clean build
worktree for new work; interrupted work may have changes to resume.

Several loops may run, each in its own build worktree. Give each its own
`LOOP_EPIC` to scope work selection and draft PR readiness to that epic.
fid's check slots keep full suites from overlapping by default. User config
`[checks] max_parallel` can raise the number of concurrent checks per ledger
for faster hardware (default 1).
Builders run targeted tests while working, and full suites only through
`fid check` after their last commit, as `prompts/builder.md` requires.
People and an orchestrator may use fid at the same time as the loops: reads, issue writes,
acceptance and interactive approvals share the ledger across worktrees.
Prompts and network calls hold no journal write lock. Writes and reads that
need catch-up wait up to 30 seconds; fresh reads do not wait.

Every fid call uses `--json` and is checked against
[fid-cli.v2](../docs/specs/LOOP_CONTRACT.md). A contract mismatch, unknown
kind or waiting kind, missing declared field, invalid/empty JSON or unexpected
nonzero exit stops the loop with the reply quoted. Empty output never means
no work. Every batch `done` outcome is printed, including refusals and
unavailable GitHub observations; a batch's exit 0 does not imply completion.
A valid refusal with `error.retryable: true` retries the exact same command,
including its retry key, after 1, 2, 4, 8, 16 and then 30 seconds. Each retry
is printed. A three-minute elapsed budget includes the refused calls and
backoff; exhaustion stops loudly, using the usual interruption handling.
A retryable `repository-unavailable` with details reason
`changed-during-capture` instead gets one immediate retry outside the
three-minute budget. For `check`, the retry uses a fresh key because an
earlier attempt may have already recorded a non-counting receipt. Builders
running checks directly follow the same rule. If the repository still cannot
be observed, the loop stops and parks active build work with fid's reason.
Other failures stop immediately. The retryable public codes are
`lock-unavailable`, `repository-unavailable`, `done-not-merged`,
`done-ci-waiting`, `done-ci-not-green`, `done-observation-stale` and
`github-unavailable`. Batch `done` returns its per-task refusals in a
successful result (exit 0), so those outcomes are printed and reconciled on a
later batch call without entering the top-level refusal retry path. Contract
and operation mismatches are never retried. This does not change `fid-cli.v2`.

`usage record` is the one non-gating call: its failures are printed and the
loop continues, because usage is insight rather than an evidence gate.

A run proceeds as follows:

1. Read `next` to check the contract, then reconcile completed work with
   batch `done`. Keep a detached review worktree beside the build worktree,
   outside git metadata. Each build worktree has its own review worktree
   and outputs. At startup and idle, make merge/approval PRs ready within
   `LOOP_EPIC`, when set. For a task listed for merge, attempt the automatic
   merge described below. At startup, after each session and at idle, observe
   the required GitHub checks on each unmerged hand-off in scope, including
   Assured work. A confirmed failure returns the task to its kept builder
   worktree. If the loop finds the failure at idle, it selects work again
   in the same invocation.
2. Peek in the review worktree as the reviewer. Claim primary reviews as the
   reviewer, separate reviews as the separate reviewer, and judge work as the
   judge. Claim other work in the build worktree as the builder. `LOOP_EPIC` scopes
   all selections. fid keeps a handed-off task in its build worktree for
   rework, so the second worktree is necessary.
3. For `new`, start the task and create `reset-<brief stem, else fid ID>-<title
   slug>` from `origin/HEAD`, dropping a leading stem from the title before
   making the slug (`2.6 Usage capture` becomes `reset-2.6-usage-capture`).
   For `resume`, continue the kept work. A pending `default-behind` return
   retains its `rework` metadata through linked holds, so restart can retry
   the clean-update path even after an interrupted merge or check. For
   `rework` caused by `default-conflict` or `default-behind`, merge the declared default ref
   first; the fixer resolves any merge conflicts. For `default-behind`, a clean
   worktree and merge with `next.rework_fingerprint_unchanged: true` skip the
   builder session: the loop renews its hold, runs `fid check`, pushes the
   branch and hands off again to the existing PR. It keeps the PR report,
   reviews, approval and judge call; the new head gets fresh check receipts
   and must pass GitHub CI. Conflicts, changed/unknown fingerprints and failed
   or unqualified checks start the builder. Other command failures stop loudly.
   Pass the task's ID, title,
   acceptance criteria and spec path from `show`, the brief's contents,
   earlier findings from `review list`, the answer and rework allowance.
   For CI rework and its resumptions, the context includes `ci_failure`
   with the failed check, hand-off, head, run, attempt and link. Fix the
   failure and hand off again. Each recorded CI return counts towards the
   review rework cap, along with `CHANGES` rounds.
   Consecutive clean updates are counted by fid from ledger receipts, including
   interrupted/resumed holds. Trusted `[merge] max_behind_updates` defaults to
   3; at the cap, `next` returns `none` with `waiting.kind: default-behind-cap`,
   and `status` explains why and offers `fid rework allow <task> --rounds N`,
   takeover or manual merge after checking the PR. The allowance grants N more
   updates. An ordinary hand-off, conflicting update or edited fingerprint
   resets the consecutive count. The loop does not maintain its own counter.
4. Otherwise run a fresh builder/fixer agent. Send an initial heartbeat, then renew at
   `heartbeat_interval_seconds` in a thread while the agent runs. A stale
   heartbeat terminates the agent process group and stops loudly. Every agent,
   including reviewers and judges, starts in a private temporary checkout of
   the commit named by local `origin/HEAD`. The prompt records that commit.
   The checkout has its own Git metadata, shares the project's Git objects,
   and is removed when the session ends. It contains the committed default
   branch's instructions, skills, project settings and role prompts, including
   linked skill directories. A missing exact remote default ref, non-commit
   tip, failed checkout or missing role prompt stops before the agent launches.
   A `TMPDIR` inside a repository falls back to `/tmp` so instruction
   discovery stays outside other checkouts.
   The session stays rooted there and uses `LOOP_WORKTREE` for edits, diffs,
   commands and checks against the actual task or detached review checkout.
   The loop's fid calls and Git operations continue in those worktrees.
   Give Codex writable roots for the task worktree, its git directory, the common git directory
   (shared objects/refs), and this session's output directory. An agent must
   commit its changes and write a report with a `What to read first:` line
   naming the files a reviewer should read first; the loop never commits for it.
5. After every agent session, successful or failed, record its clean stdout
   through `fid usage record --tool codex|claude --tool-output <file>` with
   the session ID and actor, before recording
   a review round or parking a failed build. Before starting the agent, ask
   its executable for `--version` and pass a successful response as
   `--tool-version`; version-probe failure leaves that flag out. fid prefers
   a version embedded in Claude stream output. Usage refusals and failures
   are printed without stopping the loop.
6. If the agent parked waiting for a person, leave the task parked and move
   on. Otherwise require a clean tree. After rework, including a resumed fix
   with open findings, read the fixer's `LOOP_ANSWERS` JSON list and record
   each answer or minor/nit deferral through fid as the builder. Validate the
   whole file first; malformed or missing files and refused responses stop
   loudly. Commands have no retry key, so skip findings whose `review list`
   responses already include this builder, even after a partial recording
   and restart. fid posts the comments; print pending delivery warnings and
   continue. Deferrals create tasks in `LOOP_BACKLOG_EPIC`, awaiting Mark's
   `fid accept`. This keeps the reviewed epic's plan approval current.
   If a new deferral is pending, the loop refuses a blank or whitespace-only
   backlog setting or one that names the reviewed task's own epic before any
   responses from the file are recorded. Immediately before every attempt to
   write a deferral, including retries after backoff, the loop reads the
   reviewed task's current epic again and refuses if it now matches the
   backlog. These reads share the deferral command's retry deadline. Responses
   already recorded remain in place and are skipped on retry. Choose a
   different backlog epic when building a task in the configured backlog.
   Retries that have already
   recorded every deferral can still record outstanding answers. If a person
   moves the task into the backlog and approves the plan between the last
   read and the write, the deferral can lapse that approval. The plan then
   needs approving again before new work can start.
   A deferral may include a `summary` string of at most 500 Unicode code
   points after trimming, with no embedded controls or line breaks. Pass a
   usable summary to `fid finding defer --summary`; a missing, non-text or
   invalid summary is omitted, with a log line naming the finding.
   The builder uses targeted tests while working and runs the required checks
   once through `fid check` with its own hold after its last commit. Read
   `show` before the loop's check: if every check with `required: true` has
   `satisfied: true`, print the reuse line and skip the second run; otherwise
   run `fid check`. The same flow covers rework and resume. Hand-off still
   refuses without the required receipts on the current tree.
   File the report's `## Left over` items as discovered tasks in the configured
   backlog epic before publishing. Use one top-level bullet per task, with a
   title on its first line and an indented paragraph starting `Summary:`
   immediately below it. The summary explains what is wrong, why it matters
   and what would change, in words a person can understand without knowing the
   code. The paragraph ends at a blank line or the end of the item; join its
   lines with spaces, trim and pass the text after `Summary:` to
   `fid issue create --summary` if it obeys the same rules as deferral summaries.
   Missing or invalid summaries are omitted, with a log line naming the created
   task. Put further indented details after a blank line. `None.` means no work.
   Numbered top-level items are also accepted. An absent section
   is treated as empty for older reports. Handle repeated sections in place.
   After a bullet, any indented line is detail, including a fence; only an
   unindented nonblank line ends the item. Outside that detail, a backtick or
   tilde fence at zero to three ASCII spaces starts an example kept whole
   as prose. As in v0.1.0, later backticks on that opening line do not
   prevent it from opening a fence, even when they form a matched span.
   Keep other lines, including prose and empty bullets, unchanged and in order
   after the filed items in each section. Drop a bare `None` or `None.` line
   only outside fenced blocks in a section that files tasks. A section that
   files no tasks stays exactly as written. Before creating a task, check its
   title and folded criterion against fid's text limits: 512 and 4096 UTF-8
   bytes respectively, with no embedded ASCII control characters. Keep an
   item that fails either check unchanged with the other retained text, and
   continue filing the remaining items. Only LF separates physical lines;
   a CR immediately before LF is part of the line ending. Formatting whitespace
   follows Python's `str.isspace()` except for the characters `str.splitlines()`
   treats as line breaks. Use it for separators, indentation and trimming,
   preserving v0.1.0's item text and retry keys for Unicode spaces. Other
   characters stay in the item through preflight. Retained lines keep their
   original bytes, including CRLF. Reports containing a non-LF line-break
   character (bare CR, VT, FF, `\x1c`–`\x1e`, NEL, U+2028 or U+2029) are exempt
   from v0.1.0 compatibility: LF-only splitting can change their tasks,
   criteria and retry keys. Every other report v0.1.0 filed gives exactly
   the same requests when it has no usable summary paragraph. A usable summary
   adds `--summary` to the create request; restart the loop with the new script
   and prompts after all started tasks have finished, as described in the
   [summary brief](../docs/briefs/FID-eb0af1.md). Log one line when text is kept;
   report wording never stops the loop. Each task is created as the agent
   builder, at Standard, with the complete item as criterion 1 (continuation
   lines folded to spaces for fid's single-line `--text`) and a `discovered_from` link to the
   source. The tasks wait for a person's acceptance; the loop never accepts them.
   The backlog must allow tasks without a sequence. Malformed configuration or
   a refused write stops the loop through its usual interruption handling.
   Retry keys depend on the source task and item text, so interrupted writes,
   changed sessions/heads, reordered items and repeated hand-offs reuse the same
   tasks and finish missing criteria/links. Keep the backlog and builder actor
   settings stable while retrying an item; changed requests under an existing
   key refuse. The original `report.md` is retained; `pr-body.md` lists each
   discovered task ID alongside its item. Both PR creation and updates use it.
   Orchestrators no longer file builder leftovers by hand.
   The loop ships `selftest_leftovers_v010.json` beside its self-tests: frozen
   v0.1.0 requests from jig commit `6ae2ef9`, with full named cases and
   completion flags and per-report digests for the generated corpus. Completed
   reports require exact requests; only interrupted filings use a completed-task
   prefix. Non-LF line-break exceptions have separate frozen cases.
   Copy the fixture when updating an owned loop; compatibility checks need no
   jig history or `main` branch.
   Push to origin, open
   a draft PR with the report as its body (or reuse the branch's open PR),
   and hand off. A new PR's title uses the oldest `feat` commit subject in
   `origin/<default>..HEAD`, or the oldest commit subject when there is no
   `feat`, plus ` (RESET <brief stem, else fid ID>)`. Reused PRs keep their
   title and get the latest report as their body. Builds must
   use a task branch. Keep that branch across the agent session and check it
   again immediately before pushing; main, the default branch, a detached
   head or an agent switching branches stops the loop.
   A successful agent that leaves uncommitted changes stops
   the loop and parks an interruption.
7. For `review`, check out exactly the handed-off head detached in the
   review worktree, and run a fresh reviewer for the declared stream and
   every required profile. Its required checks have already passed on the
   hand-off head's tree; fid refuses hand-off otherwise. The reviewer reads
   the change, runs focused tests and probes with overlay mutations, and
   does not rerun full suites. Require a clean tree and the same head
   afterwards.
   Before recording, read `fid review list` again and drop dispositions of
   findings already closed, printing each dropped finding ID. Keep other
   dispositions for fid to validate, including unknown IDs. Record the
   filtered JSON with `fid review record`; fid posts the canonical PR
   comment. The reviewer's text fields are GitHub Markdown, with backticks
   around commands, paths, test names, flags, identifiers and literal output;
   verification is a short list of commands and results.
   At startup and when idle, read `status` for tasks awaiting a
   person's approval or merge, then read their latest hand-off PR from `show`.
   With `LOOP_EPIC` set, use `show.issue.parent_id` to include only that epic's
   tasks; tasks in other epics and tasks without an epic stay draft.
   Mark those draft PRs ready so CI runs. This includes tasks requiring no
   review and retries a failed ready action on restart, after required
   reviews have been recorded. Already-ready PRs stay ready. Review streams are selected
   by fid. Separate review context excludes primary rounds and findings,
   except open majors with their evidence, fix and responses. Mark reads
   `fid status`, approves when needed and merges Assured work; the
   orchestrator may merge Routine and Standard work on his delegation when
   `auto_merge` is off. The loop's automatic path applies when it is on.
8. For `judge`, check out the hand-off head in the review worktree and run
   a fresh judge with the whole diff, brief, PR and fid receipts. Before
   launching it, read the hand-off PR through `gh pr view --repo` into
   `context.pr`, including its body, comments, reviews and head/base branch
   names and commit IDs. A failed PR read stops the loop before launch.
   The judge uses this snapshot because its sandbox cannot reach GitHub.
   Record its `merge` profile round with MERGE or HOLD and reasons. fid seals the call
   until Mark approves, merges (when observed), or records `fid hold`; then
   it reveals the comparison and delivers the comment. The shadow judge
   never creates rework, changes a lane, waits for CI or merges. Readiness
   still follows approval/merge status independently of its call.
9. Back up after each item, including a waiting park or interruption. At
   `none`, print the `waiting` object as the reason, reconcile with batch
   `done` again and exit 0. `waiting: null` means there is no declared wait
   for this worktree. Dependencies, caps and acceptance remain fid's rules.

For an automatic merge, the task must appear as a `merge` NEEDS YOU item,
belong to `LOOP_EPIC` when set, and have Routine or Standard lane and
`show.merge_readiness.ready: true`. fid owns the required reviews, current
MERGE judge call, holds, delegation, project stop and locally known base
conditions. The loop prints the missing conditions and leaves the PR for
Mark when permission is absent. This ordinary route never merges Assured work.

The loop reads the PR head and its paginated check runs and commit statuses
from GitHub. The head must equal the ready hand-off head and the PR must target
the declared default branch. Every exact name in
`merge_readiness.required_github_checks` must be present and green; an empty
list blocks merging. For repeated check names, use the latest completed run
(completion time, then run ID). A required check must conclude `success`;
missing, skipped or other non-success results block merging. A non-required
check whose latest result is `skipped` is ignored, including a draft matrix
check named `tests` beside later successful `tests (0)` to `tests (3)` shards.
Every other non-success result (failure, cancelled, timed out, action required,
neutral or stale) still blocks merging. Any unfinished run blocks merging,
and latest commit statuses must also finish green. A CI job that matters must
be part of `quality` or named in `required_github_checks`. These checks apply
with or without branch protection.

For CI returns, the loop uses the current policy's required names from the
`status.ci_candidates` list. It reads the open PR and the check runs for the
exact hand-off head. A completed latest check with conclusion `failure`
must be linked to a failed GitHub Actions job in its workflow's current run
attempt. The loop repeats the observation and requires the same result before
calling `fid rework ci-failure`. A cancelled, skipped, missing or unfinished
check provides no failure receipt. The check run and Actions job identities
must agree. If an Actions run or job lookup fails, the loop reports the
affected check and can still return another required failure that it verifies
twice. An unavailable PR or check list prevents the observation.
fid validates the receipt offline and returns the kept reservation atomically.
The loop respects its epic scope; concurrent review, merge or hand-off
changes can refuse the return. If the automatic merge gate finds a required
check failed after the candidate scan, the loop refreshes the candidates and
confirms the failure on the same hand-off before deciding whether to stop.

Immediately before the attempt, the loop fetches the default branch and
compares its tip to the hand-off base. A moved default tip leaves the merge
for `default-behind` rework. Otherwise it records the attempt through
`fid merge record <task> --handoff <id> --head <head> --actor <loop actor> --attempt <unique key>`.
fid rechecks permission while recording. The loop sends a synchronous GitHub
merge request with `gh api --method PUT`, the exact head as `sha`, and
`merge_method=merge`. GitHub refuses a head that moves during the request.
The loop immediately records the outcome using `fid merge finish <intent>`.
A confirmed success includes the returned merge commit. A definite rejection
records `refused` and a missing or ambiguous reply records `unknown`.
An interrupted attempt with no ending is also unknown. Later definitive
evidence can refine an unknown attempt. The loop credits itself only when the
recorded merge commit and hand-off/head match its successful attempt.
A refused record, failed fetch, unavailable evidence or failed merge prints
its reason and leaves the PR for Mark. Subsequent `done` reconciliation
observes the merge and CI. Red default-branch CI after an automatic or unclear
merge stops automatic merges until a person clears the stop.

### Pre-approved epic tasks (rehearsal only)

A matching `status.epic_run` selects the pre-approved route, scoped to that
epic. The accepted launcher fetches the recorded default branch and runs
the loop from a private checkout of that commit, with all its imported
modules and contract. Builder, reviewer and judge instructions continue to
come from the default branch through the private instruction checkout
used for ordinary work. Each loop invocation copies the configured accepted
fid executable to a private temporary directory outside worktrees before its
first fid call. It verifies the copy's SHA-256 against the current or
rollback digest in the user's `accepted-build.json` on every invocation,
including after a restart. Git checkout and shared build output such as
`/tmp/fid` can replace the original file while the loop runs. A missing
installation record prevents using an executable from a worktree or
`/tmp/fid`. For a stable external executable with no installation record,
the launcher reads the canonical journal in Git's common directory before
invoking fid. Any pre-approval in the journal, including a withdrawn run,
requires an accepted executable. If the journal cannot be read, startup
also refuses. Projects with ordinary history can still use the external
executable. It rereads the journal before every fallback invocation,
including agent calls and retries. A newly approved run stops the fallback
until the loop restarts with an accepted executable. The launcher checks
status before `next` or `done` and again before reconciling attempts.
Every role receives the private executable, through the guard where the
ordinary fallback or disk-space settings require it. The copy survives
interruption cleanup and is removed on exit. The loop performs no build installation or acceptance.

The loop reconciles pending attempts before verifying the branch history.
It creates the initial `epic/<ID>` branch at its recorded starting commit
using GitHub's create-ref operation, fetches both branches, and calls
`fid merge epic-verify`. It starts a new task from the fetched epic tip and
opens its draft PR with that epic base. It checks the current run, latest
hand-off and builder reservation before each push or PR publication action
and passes the selected run ID to `fid handoff`. Ordinary hand-offs pass an
empty run ID, and the ordinary default update path checks its hand-off and
route again before pushing and handing off. Review recording names the
claimed hand-off explicitly. A current judge call is visible
immediately and printed by the loop. Assured tasks get both approving
reviews, even if the ordinary separate-review policy is off. For now a
HOLD stops the loop with the judge's reason, including when the task also
has failing CI. The following stop-handling task adds the one automatic
return. Ordinary CI returns skip run tasks and run hand-offs, even after
withdrawal. For a run CI return, the trusted loop checks that both targets
still match its run and rereads status for the current run and judge after
confirming the GitHub failure. The writer checks the same hand-off, its run
and current judge under its lock on each attempted return. It also checks
run currency for review recording and hand-off, and replay checks recorded
run membership and judge currency for review reservations and returns.

Once the task is judged MERGE, the loop checks the open PR's exact head,
base and target before publishing it. It rechecks the current run, recorded
hand-off target and judge after that PR read. It waits for CI and requests a new
`fid merge epic-record` attempt. fid establishes permission, including
the tested merge tree, active branch protections, green default CI, reviews,
checks, current pre-approval and absence of stops. The loop compares the
new attempt's exact request, sends one merge request and calls
`fid merge epic-observe` even when GitHub's reply was lost. It never sends
again from an existing attempt. Only a verified observation releases the
task, which is now in the epic and still open. Another branch verification
precedes selection of the next task. When CI is incomplete the loop polls
every 15 seconds. A failed shard while `quality` is unsettled waits for
its configured gate, so a confirmed `quality` failure returns the task to
its builder. All six required Actions jobs must still pass to merge. An
unsettled workflow in fid's final gate uses the usual bounded retry. Other
gate refusals stop with their reason.

After the last task, the loop brings the fetched green main commit into the
epic through its own PR. It inspects a possible conflict between tasks.
Set `LOOP_EPIC_UPDATE_REASON` to a reason when the next task needs main
earlier. A clean update needs Git's exact merge tree and the two pinned
parents, passing CI and a new attempt receipt. It needs no reviewer.
A conflict or a clean update whose required CI fails creates an Assured
repair owned by the run. The loop prepares the pinned merge on the repair
branch and starts the usual builder, checks, reviews and judge. The
repair's report describes its resolution. It counts only as a run update,
so the signed plan and its task progress are unchanged.

No task is completed on the epic branch, and the loop does not land the
epic. An unrelated Assured task follows the ordinary person-approval route.

Agent failure (including a usage limit) and Ctrl-C stop the agent's process
group, even after its leader has exited, park the build hold as interrupted,
back up and exit nonzero. The next
run resumes that work in its original worktree. Review holds lapse freely;
`park` is for build holds. A restart with a live review hold reuses that hold
and reruns the review in a fresh session. A claim with a hold must include
`hold.id` and `hold.model`. The loop checks the stored model on review and
judge claims. A mismatch stops before heartbeat, launch or recording.
If the separate actor differs, the loop also peeks as that actor when the
review worktree is waiting for review, so it can recover a held separate
review. Change reviewer actors or models when no review hold is live.
If a configuration change conflicts with a live hold, restore the hold's
actor and model or wait for it to lapse before using the new settings.
Parking and backup failures are printed separately.
After a completed step, one recorded backup timeout is printed and the
loop continues. The shared backup record counts consecutive failures
across restarts. A timeout following another recorded failure stops
the loop. A successful backup
clears the failed backup status.
The loop stops on other command failures as well; inspect the quoted reply
and retained outputs before restarting. It does not blindly retry commands.

| Environment setting | Default / meaning |
|---|---|
| `LOOP_FID` | `fid`; a single executable path |
| `LOOP_DISK_SPACE` | Unset. JSON array of folders and their warning and stop levels in GiB (see below) |
| `LOOP_GH_REPO` | `mbell-nzl/fid`; the explicit owner/repository passed to gh |
| `LOOP_EPIC` | Unset; scope both worktrees' `next` calls, draft PR readiness and epic validation checks to this epic when set |
| `LOOP_BACKLOG_EPIC` | `FID-383e4e` (fid's Later epic); destination for builder leftovers and deferred findings, independent of `LOOP_EPIC`; set this to the project's backlog epic in another project |
| `LOOP_BUILDER_ACTOR` | `agent:sol-builder` |
| `LOOP_JUDGE_ACTOR` | `agent:sol-judge`. Must differ from the builder and both reviewers. |
| `LOOP_JUDGE_MODEL` | `openai/gpt-6.1-sol` |
| `LOOP_JUDGE_COMMAND` | Same default Codex command, with the judge prompt |
| `LOOP_JUDGE_USAGE` | `codex`; `claude` or `none` also accepted |
| `LOOP_REVIEWER_ACTOR` | `agent:sol-reviewer`. Must differ from the builder and judge. |
| `LOOP_BUILDER_MODEL` | `openai/gpt-6.1-sol`; attribution as family/model |
| `LOOP_REVIEWER_MODEL` | `openai/gpt-6.1-sol`; same-model fallback, fresh session |
| `LOOP_BUILDER_COMMAND` | `codex exec --json -m {model} --add-dir {git_dir} --add-dir {common_dir} --add-dir {output_dir} -` |
| `LOOP_REVIEWER_COMMAND` | Same command; receives the reviewer prompt |
| `LOOP_BUILDER_USAGE` | `codex`; `claude` or `none` also accepted |
| `LOOP_REVIEWER_USAGE` | `codex`; independent of the builder format |
| `LOOP_SEPARATE_REVIEWER_ACTOR` | Inherits `LOOP_REVIEWER_ACTOR`. May equal the reviewer and must differ from the builder and judge. |
| `LOOP_SEPARATE_REVIEWER_MODEL` | Inherits `LOOP_REVIEWER_MODEL`. Provides model attribution for the separate stream. |
| `LOOP_SEPARATE_REVIEWER_COMMAND` | Inherits `LOOP_REVIEWER_COMMAND`. Receives the same reviewer prompt. |
| `LOOP_SEPARATE_REVIEWER_USAGE` | Inherits `LOOP_REVIEWER_USAGE`. Accepts `codex`, `claude` or `none`. |
| `LOOP_REVIEW_WORKTREE` | Absolute path `<build worktree>-review`; retained between runs |

Each separate setting falls back independently when unset. With all four
unset, both streams use the reviewer settings. These exports use the default
Codex command to run primary reviews on Astra and separate reviews on Sol.

```sh
export LOOP_REVIEWER_MODEL='openai/gpt-6.3-astra'
export LOOP_SEPARATE_REVIEWER_MODEL='openai/gpt-6.2-sol'
export LOOP_SEPARATE_REVIEWER_ACTOR='agent:sol-separate-reviewer'
```

The selected actor and model apply to the claim, agent session, heartbeats,
review round and usage attribution. A claim that differs from the peek in
task, hand-off or stream stops the loop before launching an agent.
Before recording any review round, including a judge call, the loop sets
`reviewer.actor` and `reviewer.model` in its JSON to the selected values.
If either was missing or different, one log line names the replacements.
The loop also drops dispositions of already closed findings and requires
the output stream to match the requested work. Duplicate JSON keys at any
depth stop the loop before correction or recording. Agents and wrappers
write their output at `LOOP_REVIEW` (`review.json`). The loop retains that
file as written and replaces its reserved sibling `review-input.json` with
compact UTF-8 JSON for fid's 1 MiB input limit. Both files remain available
if fid refuses the round.

Before any fid call, the loop validates the builder, reviewer, separate
reviewer and judge settings. Every `LOOP_*_COMMAND` must start with a
nonblank executable name. For `codex` usage, the command must include a
standalone `--json` argument after the executable, including for wrappers.
A missing flag stops startup with both setting names and the required flag.

Agent command settings are split with `shlex`, then each argument is
formatted. They are executed directly, without a shell. `{model}` is the
model portion after the family; `{git_dir}`, `{common_dir}` and `{output_dir}`
are absolute paths. `{worktree}` names the actual task or review checkout;
`{instructions}` names the temporary checkout from the default branch.
Direct `codex` and `codex.js` commands receive the invocation-local project
trust setting for the instructions checkout and `--add-dir {worktree}` automatically.
Direct `claude` and `claude.exe` commands receive session settings that grant
access to the task checkout through `permissions.additionalDirectories` and exclude its
instruction files from memory discovery. The loop merges an explicit
`--settings` file or JSON object with these settings, using the default
checkout's copy for a settings file in any of the project's worktrees,
including a kept build belonging to another loop. Claude's `--add-dir` also
discovers skills, commands and agents. The loop lists registered worktrees
for each session and rejects discovery directories in any of them, including
aliases to those paths, while allowing Git metadata directories for session output.
Task access uses settings. Keep both clients' session roots at the
instructions checkout.
Explicit Codex `model_instructions_file` overrides (via `-c` or `--config`)
and Claude `--plugin-dir`, file-based `--agents`, `--system-prompt-file`,
`--append-system-prompt-file` and file-based `--mcp-config` must point outside
all project worktrees. This includes every file in a multi-file `--mcp-config`.
Use `{instructions}/...` for a file or directory from the approved checkout.
Codex instruction-file paths can be plain, single-quoted literal or
JSON-quoted paths; other quoted forms are refused. Independent operator paths
and inline Claude agent and MCP definitions remain available.
For inline JSON settings, agent definitions or MCP configurations, double
literal braces (`{{` and `}}`) because the loop formats each argument. The
example below configures a deny rule.

```sh
export LOOP_BUILDER_COMMAND='claude -p --output-format json --settings '\''{{"permissions":{{"deny":["Bash(gh *)"]}}}}'\'''
export LOOP_BUILDER_USAGE=claude
```

To use another provider, set its command and full model
attribution and usage format together. For Claude use
`claude -p --output-format json` or
`claude -p --output-format stream-json --verbose`, with `LOOP_*_USAGE=claude`.
Wrappers are trusted operator code and must keep the launch directory when
starting the actual agent. A Codex wrapper passes `-c "$LOOP_CODEX_TRUST"`
and `--add-dir "$LOOP_WORKTREE"` in addition to its other arguments. A Claude
wrapper merges `LOOP_CLAUDE_SETTINGS` into its trusted flag settings, as in the
judge example below. For relative file paths, the wrapper uses the instructions
or task checkout as appropriate. Stdin contains the prompt, context JSON and
approved brief. Any usage-limit
wrapper must return nonzero. Agent stdout goes to `agent.stdout` and stderr to `agent.stderr`, so
diagnostics cannot contaminate usage JSON.

Codex's sandbox writes only to its workspace and the `--add-dir` roots. If
the repository's `.codex/config.toml` points Go's caches outside the worktree,
add those configured directories to all command settings. For example, if
all those caches are under `/path/to/shared-caches`:

```sh
export LOOP_BUILDER_COMMAND='codex exec --json -m {model} --add-dir {git_dir} --add-dir {common_dir} --add-dir {output_dir} --add-dir /path/to/shared-caches -'
export LOOP_REVIEWER_COMMAND="$LOOP_BUILDER_COMMAND"
export LOOP_JUDGE_COMMAND="$LOOP_BUILDER_COMMAND"
```

Each item retains `prompt.md`, `context.json`, `agent.stdout`, `agent.stderr`, and the agent's
`report.md`, `answers.json` or `review.json` under
`<build git directory>/fid-loop/runs/<session UUID>/`, outside tracked files.
The loop prints this directory before launching the agent. Agent environment
variables name the exact session and output files:

| Exported to agents | Meaning |
|---|---|
| `LOOP_FID` | The loop's fid executable, defaulting to `fid`. Builders receive a storage-guarded launcher when disk-space settings are enabled. |
| `LOOP_ACTOR`, `LOOP_MODEL` | Actual actor and full model attribution |
| `LOOP_HOLD`, `LOOP_SESSION` | Opaque fid hold and fresh session UUID |
| `LOOP_WORKTREE` | Absolute path of the actual build or detached review worktree |
| `LOOP_INSTRUCTIONS` | Absolute path of the temporary default-branch checkout, also the agent's launch directory |
| `LOOP_CODEX_TRUST` | Invocation-local Codex `-c` trust setting for that checkout |
| `LOOP_CLAUDE_SETTINGS` | For Claude, absolute path of temporary session settings for task access and instruction exclusion |
| `LOOP_CONTEXT` | JSON containing `work`, `task`, `reviews`; judges also receive `receipts` and `pr` |
| `LOOP_REPORT` | Builder/fixer's completion report path |
| `LOOP_ANSWERS` | Fixer's JSON list: `{"finding_id":"...","answer":"..."}` or `{"finding_id":"...","defer":"<task title>","summary":"<summary>"}` per addressed finding; `summary` is optional on a deferral; `[]` when none |
| `LOOP_REVIEW` | Reviewer's or judge's original JSON path (`review.json`); the loop prepares `review-input.json` beside it for fid |

Reports and prompts are retained for diagnosis, not used as a second task
database. A restart reads fid's current state and recorded reviews again.
Minor findings left open after APPROVE receive no fixer session yet and
therefore no automatic answer.

For tests or probes, isolate `XDG_CONFIG_HOME` and `XDG_CACHE_HOME`, provide
stub agents and gh on PATH, and use only temporary git and backup remotes.
Never run the installed fid, a built fid, or this loop against fid's own
checkout during builder tests: every worktree shares its live ledger in the
git common directory. A builder may use that live ledger only for a waiting
park and `fid check` with its own hold, as the builder prompt describes.
`selftest.sh` and the integration journeys create their
own repositories; no real agent, gh or network service is invoked.

### Free space before taking work

Set `LOOP_DISK_SPACE` in the loop's environment to monitor the available
space on the filesystems that matter on this machine. For example, on WSL,
the Linux filesystem and the mounted Windows drive can have very different
free space. Configure both with one export.

```sh
export LOOP_DISK_SPACE='[{"path":"/","warn_gib":20,"stop_gib":10},{"path":"/mnt/c","warn_gib":30,"stop_gib":15}]'
```

Each entry names a folder (`path`) and two nonnegative integer thresholds
in GiB (1 GiB = 2³⁰ bytes), with `stop_gib` at most `warn_gib`. Paths may
contain spaces. Relative paths resolve against the directory where the loop
was started. Unset the setting or use `[]` to disable the observations.
Invalid settings stop the loop before it takes work.

The loop samples available space for the invoking user at startup, before
each claim, before launching any agent (including a reviewer or judge),
and before each `fid check` or `fid epic validation verify` attempt that
the loop dispatches, including retries. It also guards every builder check
attempt through the exported `LOOP_FID` executable, using the same settings
and resolving paths from the loop's starting directory. It uses the
filesystem's available blocks and fragment size through POSIX `statvfs`, including for mounted
Windows drives on WSL.

Below the warning level, it prints one line per affected folder on stderr
with its available space and continues. Below the stop level, it exits
nonzero with the folder, available space, stop level and a request to free
space and restart. Active build work is parked as interrupted and backed up
through the usual interruption path. Review holds can be reused on restart.
Worktrees and committed work are retained. Each threshold applies strictly
below its configured level. An unreadable folder is reported separately,
with the observation error, and the loop continues to check the other
folders.

The guarded builder command forwards fid's exit status and output when
space allows a check. The launcher requests admission from the running
loop through private named pipes created before the agent starts. The
loop samples space and prints warnings and unreadable folder messages
separately from fid's JSON. A depleted filesystem makes the launcher
return a nonzero exit with the low-space reason on stderr. The loop
retains the reason in memory, so it can refuse further checks in that
session and park the build as interrupted when the builder exits even if
the run filesystem cannot accept writes. Free space and restart the
loop to resume work.

### Running the judge with Claude

To use Claude Opus as the judge, save the `judge-claude.sh` and
`judge-settings.json` examples below. Make the wrapper executable and install
`jq`. Replace `/path/to/...` with absolute paths, including `/path/to/fid`
in the settings (the main checkout). On Linux and WSL2 the sandbox requires
`bubblewrap` and `socat`. The wrapper and settings were proven with linked
worktrees on 2026-12-23 under FID-044b2a.

The wrapper copies the review from a temporary folder because Claude's sandbox
keeps the loop's output folder under `.git/worktrees` read-only.

```sh
export LOOP_JUDGE_ACTOR='agent:opus-judge'
export LOOP_JUDGE_MODEL='claude/claude-opus-5-6'
export LOOP_JUDGE_USAGE='claude'
export JUDGE_SETTINGS='/path/to/judge-settings.json'
export LOOP_JUDGE_COMMAND='/path/to/judge-claude.sh {model} {output_dir}'
```

`judge-claude.sh` (executable; needs `jq`) gives the judge a temporary output
folder and copies its finished review to the loop's:

```bash
#!/usr/bin/env bash
# fid's loop runs this as the Claude judge: judge-claude.sh <model> <output_dir>
# Claude's sandbox keeps .git/worktrees read-only, and the loop's output folder is in there when the builder uses a
# linked worktree. So the judge writes its review to a temporary folder, and this script copies it to LOOP_REVIEW.
set -euo pipefail
[ "${1:-}" = --version ] && exec claude --version
model=$1 output=$2
settings=${JUDGE_SETTINGS:?set JUDGE_SETTINGS to the absolute path of judge-settings.json}
deliver=${LOOP_REVIEW:?}
[ "$(dirname "$deliver")" = "$output" ] || { echo "LOOP_REVIEW is not in the output folder" >&2; exit 1; }
tmp=$(mktemp -d "${TMPDIR:-/tmp}/fid-judge.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
export LOOP_REVIEW=$tmp/review.json
jq -s '.[0] as $operator | .[1] as $session | $operator
  | .claudeMdExcludes = ((.claudeMdExcludes // []) + $session.claudeMdExcludes)
  | .permissions.additionalDirectories = ((.permissions.additionalDirectories // []) + $session.permissions.additionalDirectories)' \
  "$settings" "$LOOP_CLAUDE_SETTINGS" > "$tmp/settings.json"
claude -p --model "$model" --effort high --output-format stream-json --verbose --restricted --strict-mcp-config \
  --disable-slash-commands --no-session-persistence --permission-mode dontAsk --tools Bash,Read,Grep,Glob \
  --settings "$tmp/settings.json" --add-dir "$tmp"
# Copy only a regular JSON file: a link could point at something the judge isn't allowed to read.
[ -f "$LOOP_REVIEW" ] && [ ! -L "$LOOP_REVIEW" ] || { echo "the judge wrote no review file" >&2; exit 1; }
jq -e 'type == "object"' "$LOOP_REVIEW" >/dev/null || { echo "the judge's review is not a JSON object" >&2; exit 1; }
cp "$LOOP_REVIEW" "$deliver"
```

`judge-settings.json`, with `/path/to/fid` standing for the main checkout:

```json
{
  "autoMemoryEnabled": false,
  "env": {
    "GH_TOKEN": "denied-in-judge",
    "GOFLAGS": "-mod=readonly",
    "GOPROXY": "off",
    "GOCACHE": "/path/to/fid/.gocache",
    "GOMODCACHE": "/path/to/fid/.gomodcache",
    "GOPATH": "/path/to/fid/.gopath",
    "PYTHONDONTWRITEBYTECODE": "1"
  },
  "permissions": {
    "allow": [
      "Read",
      "Grep",
      "Glob",
      "Bash"
    ],
    "deny": [
      "WebFetch",
      "WebSearch",
      "Bash(gh *)",
      "Bash(git push *)"
    ]
  },
  "sandbox": {
    "enabled": true,
    "failIfUnavailable": true,
    "allowUnsandboxedCommands": false,
    "excludedCommands": [],
    "filesystem": {
      "allowWrite": [
        "/path/to/fid/.gocache"
      ],
      "denyRead": [
        "~/.ssh",
        "~/.config/gh",
        "~/.codex",
        "~/.claude"
      ],
      "denyWrite": [
        "/path/to/fid/.git/fid",
        "/path/to/fid/.git/refs",
        "/path/to/fid/.git/objects",
        "/path/to/fid/.git/hooks",
        "/path/to/fid/.git/logs",
        "/path/to/fid/.git/config",
        "/path/to/fid/.git/packed-refs",
        "/path/to/fid/.git/HEAD",
        "/path/to/fid/.git/index"
      ]
    },
    "network": {
      "allowedDomains": [],
      "strictAllowlist": true
    }
  }
}
```

What the trial showed:

- Command deny rules are only a first layer: `git -C . push` got past
  `Bash(git push *)`. The sandbox's network block is what stopped a push and
  `gh` from reaching GitHub.
- On Linux and WSL2 the sandbox needs `bubblewrap` and `socat`.
  `failIfUnavailable` stops the judge if either is missing, so it never runs
  unsandboxed.
- In a linked worktree, Claude's sandbox makes the shared `.git` directory
  writable, including fid's ledger. `denyWrite` closes that.
- `--restricted` ignores user and project settings and refuses the Write tool
  inside `.git`, where the loop keeps `LOOP_REVIEW`. The judge writes that file
  from the shell instead, so Write is left out of `--tools`.
- With the wrapper, a small model in a throwaway repo with linked worktrees
  could write its temporary folder, but not the loop's output folder, the
  ledger, refs, objects, hooks, config or the home folder. It couldn't read the
  GitHub token or reach the network.

The judge context adds `receipts` (the full `fid show` result) and `pr` (the
loop's `gh pr view` snapshot) to `work`, `task` and `reviews`. `pr` contains
`url`, `title`, `body`, `comments`, `reviews`, `headRefName`, `headRefOid`,
`baseRefName` and `baseRefOid`. Only redacted fid review reads enter agent
context. The judge uses `LOOP_REVIEW` for its JSON and records usage with role
`judge`.
