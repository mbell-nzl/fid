# Loop contract: fid-cli.v2

fid owns this interface; the kit owns the loop. This is the first declaration
of `fid-cli.v2`, already carried by every JSON reply. Use `--json` on every
call. Only the fields, values and process exits declared here are contract.
Other output remains available to people and tools, but a loop must not
rely on it. JSON examples and the fuller command interface live in
[the CLI spec](06_DESIGN_PLAN_CLI.md).

RESET 2.5b bumps the contract from `fid-cli.v1` to `fid-cli.v2`: the new
`judge` work kind must never be dispatched by an older loop as build work.
It also declares the sealed shadow round and the person-only `hold` call.

A loop checks `contract_version` at startup and refuses an unsupported
version. It stops loudly on an unknown `next.kind` or `waiting.kind`, malformed
JSON, missing required fields or empty output. Empty output never means no
work. Changing or removing a declared field, kind or exit code requires a
`contract_version` bump. Adding an optional field does not. Informational
queue reasons may grow without a bump; loops branch on kinds, not reasons.

## Transport and exits

Success is one JSON object on stdout: `contract_version` (string), `ok: true`,
`operation` (string) and `result` (object). Failure is one JSON object on
stderr, with the same version and operation, `ok: false`, and `error.code`
(string) and `error.retryable` (boolean). A failure has no result. Success
has no error. A loop reads the process exit as well as the envelope; success
is exit 0. A nonzero exit never means that there is no work.

| Exit | Meaning |
|---|---|
| 0 | Command succeeded, including `next` kind `none` and batch `done` with per-task refusals |
| 2 | Invalid input, including unknown flags and a non-epic scope |
| 3 | Project or issue not found, including an unknown epic scope |
| 4 | Conflict or unmet precondition; consult `error.retryable` |
| 5 | Actor lacks authority |
| 6 | Journal or projection integrity failure |
| 7 | Internal failure |
| 8 | A check ran unsuccessfully (`check-unsuccessful`) |

| Command | Operation | Exits |
|---|---|---|
| `next [--claim] [--epic <epic>]` | `next.get` / `next.claim` | 0, 2, 3, 4, 5 (actor preview or claim), 6, 7 |
| `start` | `task.start` | 0, 2, 3, 4, 5, 6, 7 |
| `heartbeat` | `hold.heartbeat` | 0, 2, 3, 4, 5, 6, 7 |
| `park --interrupted` / `park --waiting` | `hold.park` | 0, 2, 3, 4, 5, 6, 7 |
| `answer` (person or policy-listed orchestrator) | `task.answer` | 0, 2, 3, 4, 5, 6, 7 |
| `check [name]...` | `check.execute` | 0, 2, 3, 4, 5, 6, 7, 8 |
| `handoff` | `task.handoff` | 0, 2, 3, 4, 5, 6, 7 |
| `usage record` | `usage.record` | 0, 2, 3, 4, 5, 6, 7 |
| `usage report` | `usage.report` | 0, 2, 3, 4, 5, 6, 7 |
| `hold <task> --actor human:<name> --reason <why>` | `task.hold` | 0, 2, 3, 4, 5, 6, 7 |
| `rework ci-failure <task>` | `rework.ci-failure` | 0, 2, 3, 4, 5, 6, 7 |
| `review record <task>` | `review.record` | 0, 2, 3, 4, 5, 6, 7 |
| `finding answer <finding>` | `finding.answer` | 0, 2, 3, 4, 5, 6, 7 |
| `finding defer <finding>` | `finding.defer` | 0, 2, 3, 4, 5, 6, 7 |
| `issue create` | `issue.create` | 0, 2, 3, 4, 5, 6, 7 |
| `issue ac add <task>` | `issue.ac.add` | 0, 2, 3, 4, 5, 6, 7 |
| `link add <from> <relation> <to>` | `link.add` | 0, 2, 3, 4, 5, 6, 7 |
| `done [task]` | `task.done` | 0, 2, 3, 4, 5, 6, 7 |
| `show <task>` | `issue.show` | 0, 2, 3, 4, 6, 7 |
| `status` | `project.status` | 0, 2, 3, 4, 6, 7 |
| `review list <task>` | `review.list` | 0, 2, 3, 4, 6, 7 |
| `backup` | `project.backup` | 0, 2, 3, 4, 6, 7 |
| `epic report <epic>` | `epic.report` | 0, 2, 3, 4, 6, 7 |
| `merge epic-landing <epic> <run>` | `merge.epic-landing` | 0, 2, 3, 4, 5, 6, 7 |
| `merge epic-update <epic> <run>` | `merge.epic-update` | 0, 2, 3, 4, 5, 6, 7 |
| `merge epic-verify <epic> <run>` | `merge.epic-verify` | 0, 2, 3, 4, 5, 6, 7 |
| `merge epic-record <task>` | `merge.epic-record` | 0, 2, 3, 4, 5, 6, 7 |
| `merge epic-observe <task> <attempt>` | `merge.epic-observe` | 0, 2, 3, 4, 5, 6, 7 |

Parser failures for `next` name `next.get`; once parsed, a claiming request
names `next.claim`. Failure codes identify the refusal; their category and
retryability are defined by the CLI's closed error-code registry. In
particular, a stale heartbeat is `hold-not-current` (exit 4, not retryable):
the loop stops that session. Retryable means the same request may succeed
when its external condition changes. Ordinarily a retryable refusal records
nothing, so the loop retries the identical argv, retaining any idempotency
key. It waits 1, 2, 4, 8, 16 and then 30 seconds between attempts, capped by a three-minute
elapsed-time budget including refused calls. It prints each retry and stops
loudly if the budget expires. Non-retryable failures stop immediately, as do
malformed replies, mismatched operations and unsupported contract versions.

A retryable `repository-unavailable` with `error.details.reason` equal to
`changed-during-capture` gets exactly one immediate retry, outside that
three-minute budget. For `check.execute`, use a fresh idempotency key: a
request that already started can have a durable non-counting result and a
same-key replay would return its refusal. A builder running checks directly
follows the same rule. A second such refusal stops and parks active build work
with fid's reason. For `project.backup`, `backup-timeout` is a special
retryable repository-unavailable reason. fid has recorded the failure,
so the loop prints it and proceeds to the next step when this is the
first consecutive failure (or another backup has already succeeded).
It checks `project.status`'s backup record to count consecutive failures
across loop restarts. A timeout that follows another recorded failure stops
the loop, as does an unavailable record. Other repository-unavailable
reasons retain the ordinary retry policy.

The current retryable public codes are `lock-unavailable` (including backup
clone contention), `repository-unavailable`, `done-not-merged`,
`done-ci-waiting`, `done-ci-not-green`, `done-observation-stale` and
`github-unavailable`. Batch `done` carries per-task refusals inside a
successful result (exit 0); these do not enter the top-level refusal retry
path. The loop prints each outcome and reconciles again on a later batch
call. The wire contract remains `fid-cli.v2`.

People and an orchestrator may use fid while the loop runs. Ordinary writes
and stale-projection reads wait up to 30 seconds for the journal lock; fresh
reads never wait. Prompts and GitHub/network calls run outside the write
lock, with decision previews rechecked after confirmation.

## Work selection

`next.get` reads without taking work. Optional `--actor` previews that
actor's eligible work, so reviewer and judge role peeks apply independence
before claiming. `--model` remains exclusive to `--claim`. `next.claim` takes or returns the
worktree's hold atomically. Both have exactly these kinds:

- `new`: build the task, beginning with `start`.
- `resume`: continue interrupted work, or the worktree's live hold.
- `rework`: fix the task after changes were requested, fix a recorded CI
  failure or update an approved PR that conflicts with or is behind the local
  default branch, check and hand off again; it is already started.
- `review`: review the declared stream and all required profiles.
- `judge`: judge merge readiness after required reviews approve, once per
  hand-off, as an actor who neither built nor reviewed the task. The `review`
  object has `stream: judge` and `required_profiles: ["merge"]`. It uses a
  review reservation and heartbeat, ends on recording, and never blocks merge.
- `none`: no work can be served here. `task` and `hold` are null. This is
  the sole successful no-work signal.

`task.id` is the selected task ID. `hold.id` is the session's opaque build
or review hold ID, supplied to subsequent commands. IDs must be passed back
unchanged. In a `next.claim` reply with a hold, `hold.model` is the stored
`<family>/<model>` string from that hold's original claim. fid attributes
session usage to this model. A reused build, review or judge hold keeps its
stored model even if the new request supplies a different `--model`. An
empty string denotes manual work or unknown historical attribution. `hold`
is null without `--claim` and for `none`.

When a task is served, `task.lane` gives its effective lane. Each `queue[]`
entry has the same `lane` field for that task, including skipped tasks.
These additive fields carry `routine`, `standard`, `assured` or null when
unset. They reflect any hand-off raise or current waiver, as shown by
`fid show`. Selection continues to be reported by `kind`.

Agent-created tasks need a person's acceptance, including tasks created
before RESET 2.1b. Human-created tasks are accepted immediately. Unaccepted
tasks are skipped. If the worktree's own task is unaccepted, its existing
build hold or review reservation still occupies the worktree: both forms of
`next` succeed (exit 0) with `kind: none`, `task: null` and `hold: null`, even
when other accepted work is available. Acceptance alone leaves `waiting`
null; another declared wait can still apply. The reservation remains for
when a person accepts the task. A loop follows `none` here as it does for
other unservable work.

An unstarted agent-created task whose criteria changed after individual
acceptance has the same `not-accepted` gate. A current epic plan approval
covering its criteria or a new individual acceptance clears that gate.
`start` rechecks acceptance under the journal lock, including for a hold
claimed before the criteria changed. Started work keeps its acceptance.

`waiting` is null or an object whose `kind` is one of `waiting-for-you`,
`review`, `rework-cap`, `default-behind-cap`. It explains why a worktree remains occupied even
when `kind` is `none`. An answer is null or
`{question_id, question, text, decision_id, actor}`; pass the question,
answer text and actual answering actor, when present, to the resumed agent.
Earlier `fid-cli.v2` binaries omit `actor`; the answering actor is then unknown.
The answer remains on subsequent selections until a newer question replaces it.

A hand-off that retains a prior CHANGES round's fingerprint while a major
remains open offers one fresh `review` when the builder supplied new evidence
for every open major on the preceding hand-off. An ordinary missing primary
review takes precedence. Otherwise it offers `rework` only to the kept builder
worktree, with the usual rework cap and linked hold.
This recovery adds no CHANGES round or cap charge. The optional default-update
`rework` object is absent. An existing live review reservation is preserved.

Approved work whose latest hand-off no longer merges into the locally known
`origin/<default>` returns only to its kept builder worktree as `rework`.
When current trusted policy enables `auto_merge` for the task's lane, a
hand-off that is merge-ready except for `base-not-current` also returns there,
with cause `default-behind`. With `auto_merge` off, clean merges stay reserved
for review as before. Missing reviews, a missing or HOLD judge call, a merge
hold, an automatic-merge stop, missing required GitHub check names, a changed
lane or Assured work cannot produce a `default-behind` return.
Its optional `rework` object contains `cause` (`default-conflict` or
`default-behind`), `default_ref`,
`default_commit`, `handoff_id`, `head` and `conflicting_paths` (an array).
For `default-behind`, `conflicting_paths` is empty.
Non-UTF-8 paths also have optional `conflicting_path_bytes` (base64 per path).
The loop merges the default branch, checks and hands off again. No review
round is created by this return and it consumes zero review rework rounds.
For a recorded epic run target, fid compares against that epic's locally
known tracking ref instead. Its kept builder sees `rework_unavailable` for a
conflict, a behind base or unavailable target evidence while awaiting merge.
It receives no ordinary `rework` return for the epic base; epic reconciliation
and merge permission will be supplied by the later run tasks. The PR title's
commit range also uses the recorded target when present.
The review rework cap counts CHANGES rounds and CI-failure returns. A separate
trusted `merge.max_behind_updates` cap (positive integer, default 3) bounds consecutive completed clean default-behind updates.
fid counts the linked ledger receipts, including resumed holds, and resets
at an ordinary hand-off, conflict or changed fingerprint. At the cap, another
update is withheld: the builder gets `none` with
`waiting: {kind: "default-behind-cap", task_id}` and the queue reason is
`default-behind-cap-reached`. Status adds a `default-behind-cap` NEEDS YOU
item explaining the count, cap and allowance/takeover/manual-merge actions.
`fid rework allow <task> --rounds N` adds N to this cap as well as the existing
review rework allowance, with saturating arithmetic. Other worktrees continue.

For a served in-progress task with a default-behind receipt, `next` can add
`rework_fingerprint_unchanged: boolean`. It compares the current committed
HEAD against its current default merge-base using fid's fingerprint algorithm,
and requires that base to equal the returned default commit. Missing local
evidence yields false; absence also cannot authorize the loop's shortcut.
On `resume`, the same pending receipt supplies the `rework` object, including
its original default ref, commit and hand-off ID, through linked replacement
holds. The loop can retry a clean update interrupted before or after its merge
or checks without starting another builder. An ordinary new hand-off ends this
pending provenance.
After a clean merge, the loop uses this observation to run `fid check` and
hand off again under its kept builder hold, with a heartbeat throughout the
merge, checks and push. It retains the existing PR and report. A conflict,
changed/unknown fingerprint or unsuccessful/unqualified check starts a builder
session; command/protocol/environment failures stop loudly. The updated head
needs new check receipts and GitHub CI before merging. A review still due or
missing local comparison never produces either return. `rework_unavailable`, when present, explains a
missing local comparison; `--explain` shows that problem in text. Reads never
fetch. Review and person-approval currency still follows the new hand-off's
fingerprint. A clean `default-behind` update also retains the judge's call;
an edited fingerprint needs review and a new judge call. This inheritance
follows the linked update receipts, including repeated clean updates and
same-task hold replacements when an update is interrupted or lapses before
hand-off. It stops at an ordinary hand-off without an update receipt. Other
new hand-offs still receive their own judge call. The added fields are
optional; the version stays `fid-cli.v2`.

At startup, after sessions and before stopping at idle, the loop reads
`status.ci_candidates` when present. Each item names `task_id`, `epic_id`
(null for no epic), `handoff_id`, `head`, `pr` and `required_checks`.
It covers unmerged in-review tasks in every lane and uses today's trusted
policy. The loop observes only candidates in its scope. It checks the exact
open PR head, latest completed required check, and failed Actions job in the
current run attempt, then repeats the observation. Cancelled, skipped,
missing and running checks cannot trigger a return. A required check failure
seen at the automatic merge gate also triggers this observation, using a
fresh candidate for the same hand-off.

`rework ci-failure <task> --handoff <id> --head <sha> --check <name>
--run <id> --attempt <n> --url <link> --actor <actor>` accepts a human or
agent work actor's observation offline. It rechecks the latest hand-off,
current required check names, unmerged task and kept builder reservation,
and refuses a live review claim. A recorded merge or unresolved automatic
merge request prevents the return. One immutable receipt atomically moves
the task to `in_progress` and returns the original kept worktree to rework.
The reply is `{task_id, id, returned}`; `returned: false` reports an already
recorded failure with its original receipt ID. A stale hand-off is refused
even on retry. A run hand-off must belong to the current run and its
recorded branch, with a current plan and no current judge HOLD. fid checks
these conditions under the same writer lock on every attempted return.
No additional review round is created.

Both forms of `next` provide optional `ci_failure` with
`{handoff_id, head, check, run_id, attempt, url}` for rework and resumptions
until a new hand-off. A fresh failed attempt consumes one rework round.
The same task/head/check/run/attempt cannot consume another round even after
an unchanged hand-off. If the cap is exceeded, the existing `rework-cap`
wait applies and a person's allowance can release it. At idle, a successful
CI return makes the loop select work again. Before exiting at idle, the loop
also peeks in its scoped builder worktree and selects again if CI rework is
available, including when another observer recorded the return first.

When a served task has any rework allowance, both forms of `next` include
the optional object `rework_allowance: {decision_id, rounds, reason, actor,
at}`. It is absent when no task is served or the task has no allowance.
`decision_id` is the opaque person-decision ID, `rounds` a positive signed
64-bit integer, `reason` the person's guidance, `actor` the `human:<name>`
string and `at` a UTC RFC3339 string. The loop passes this guidance and its
attribution to the selected agent, including on `rework` and later `resume`.
The latest decision in journal order supplies all five fields; `rounds` is
that decision's increment, not the total allowance or effective cap. Every
allowance increases the frozen hand-off cap without resetting the changes
count; a loop continues to let `next` decide whether rework can proceed in
the reserved builder worktree. RESET 2.1b adds no next kind, waiting kind or
process exit to this contract.

For `review`, the additional `review` object contains
`handoff: {id, pr, head, base}`, `stream` (`primary` or `separate`) and
`required_profiles` (an array containing `code`, `test-adequacy`, or both,
as the frozen hand-off requires). The task is still `task.id`. Review work
uses the same `hold.id` and heartbeat interface. Review reservations lapse
freely and end when their round is recorded; `park` applies to build holds.
Record all required
profiles from one session. The builder cannot review its own work.

`--epic <epic>` covers **every kind**, including review, resume and rework.
Only that epic's tasks may be served, in the usual order and with the
usual dependency, sequence, reservation and cap rules. Other tasks remain
in the explanation with typed reason `outside-scope`; the scope does not
pull an out-of-epic blocker into scope. Nothing in scope means `none`.
An unknown ID is `issue-not-found` (3); an existing non-epic is
`unsupported-kind` (2). An empty explicit scope is `invalid-argument` (2).
A scope change cannot start another task in an occupied worktree: it
returns `none` until the existing work is resolved or the matching scope
is restored. Unscoped selection is unchanged.

## Session commands and completion

- `show`: `issue.id`, `issue.title`, `issue.spec_md_path` (a repo-relative
  path or null), `issue.parent_id` (the epic ID for a task, or null without
  an epic), and `issue.acceptance_criteria[]` with `id`, `ordinal`,
  `text`. The loop passes these to the agent. An optional `approved_brief`
  records the approval ID and, when a brief was linked at first start, its
  committed path, source commit and SHA-256 digest (or missing state). The
  loop supplies the exact bytes decoded as UTF-8 from that commit, checking
  the digest for builder, resume, rework, reviewer and judge sessions even
  after a later approval. An approved missing or unreadable brief, or a digest
  mismatch, stops the loop with a diagnostic. An object without a path records
  that the task had no brief at start. Tasks without this binding (including
  historical starts and tasks outside epics) use the linked worktree brief,
  with an explicit message that no approved version was recorded.
  Briefs use `docs/briefs/<RESET row ID, else fid ID>.md`.
  `handoff` is null before hand-off; otherwise its `id`, `head` and `pr`
  identify the latest recorded hand-off, its commit and its PR URL.
  `checks[]` carries `name` (string), `required` and `satisfied` (each boolean
  or null when unavailable). A required check with no result still appears,
  with `satisfied: false`. Satisfaction uses the same evaluator as hand-off
  and done: the latest result on the current HEAD tree and current check
  definition counts and passed. A pass before a later tree change does not
  satisfy it. Before running checks, the loop reads `show` and reuses the
  receipts only when every entry with `required: true` has `satisfied: true`;
  otherwise it runs `check`. An empty required set needs no run. Hand-off
  still enforces the receipts. These fields are additive in `fid-cli.v2`.
  For an unmerged task in review, `merge_readiness` carries `ready` (boolean),
  `head` (the immutable hand-off head), `missing` (an array of named missing
  ledger conditions), and `required_github_checks` (an array of exact GitHub
  check names from current `origin/<default>` policy). It is absent for other
  issues. `ready: true` means the ledger permits the loop to merge that head:
  the task and hand-off have the same lane and are not Assured, the task lane
  has `auto_merge` enabled, GitHub check names are configured, the required
  reviews approve the current
  change with no open major findings (the latest current round of each required
  stream must say `APPROVE`, even after a person closes a `CHANGES` finding),
  the judge's current call is
  MERGE, no merge hold exists on it, and its base equals locally known
  `origin/<default>`. Reviews use the hand-off's frozen policy; delegation and
  GitHub check names use current trusted policy. Judge payloads remain sealed
  until the person's call; readiness uses the recorded call regardless of
  sealing. A lane change after hand-off reports `lane-changed`; readiness
  requires a new hand-off at the current lane and its required review approvals.
  The missing condition names, in output order, are `automatic-merges-stopped`,
  `assured-lane`, `lane-changed`,
  `policy-unavailable`, `auto-merge-disabled`, `github-checks-not-configured`,
  `reviews-not-approved`, `judge-not-merge`, `merge-held`, `base-not-current`.
  Unknown policy blocks readiness with `policy-unavailable`; unavailable local
  comparison blocks reviews, and an unknown default blocks the base condition.
  A ready result is only the ledger permission: reads never fetch or contact
  GitHub. The loop must verify that the PR head still equals `head`, every
  named GitHub check finished green on that head (missing means not passed),
  and the branch is up to date immediately before merging. For repeated check
  names, use the latest completed result by completion time, then run ID.
  A required check must conclude `success`; missing or skipped checks cannot
  satisfy it. Ignore a non-required check whose latest result is `skipped`;
  every other non-success result and any unfinished run still block merging,
  and latest commit statuses must finish green. A CI job that matters must be
  part of `quality` or named in `required_github_checks`. Branch protection
  is recommended, never a precondition. A red default-branch CI after an
  automatic or unclear merge stops that project's automatic merges until a person clears
  it, for protected and unprotected repositories alike.
- `merge record <task> --handoff <id> --head <sha> --actor agent:<loop> --attempt <key>`
  records an attempt immediately before its GitHub merge request. The key is
  unique to the attempt, with 1–128 letters, digits, underscores or hyphens.
  `merge.record` returns `id`, `task_id`, `handoff_id`, `head`, `actor`, `at`,
  `source_ref`, `default_commit`, `policy`, `binding` and `attempt_key`.
  A new attempt rechecks permission under the ledger lock against current
  readiness and the latest exact hand-off/head. Retrying the same key,
  task, head, hand-off and actor returns the original intent, even after an
  observation. No network or merge happens in fid.
- The loop uses GitHub's synchronous merge endpoint with the exact head SHA
  and merge method `merge`, and records its answer using
  `merge finish <intent-id> --outcome <merged|refused|unknown> --actor agent:<loop>`.
  `merged` requires `--merge-commit <sha>` from the successful response.
  `merge.finish` returns `id`, `intent_id`, `outcome`, `merge_commit` (empty
  for the other outcomes), `actor` and `at`. Repeating an ending is safe.
  An unknown ending can gain a definitive outcome later. Both records are
  immutable. A missing ending is treated as unknown.
- An observed merge of the exact hand-off and head is automatic only if an
  attempt ended merged with that merge commit. With an unresolved matching
  attempt the attribution is unclear. Otherwise it is manual. `status`,
  `show` and `usage report` expose `attribution` (`automatic`, `manual` or
  `unclear`). `automatic` is true only for automatic attribution, whose
  observation also names `intent_id`. Later outcome evidence refines views
  without rewriting the observation. Historical observations keep their
  recorded attribution. New observations never create person calls.
- Failed CI recorded on an automatic or unclear merge's merge commit stops automatic
  merges in the project, even across worktrees. While stopped, readiness has
  `automatic-merges-stopped` and `merge record` refuses. `status.needs_you[]`
  includes that kind, with the failed result as its reason and the full next
  action `fid merge clear --actor human:mark --reason "<why automatic merges may resume>"`.
  The loop must leave it for a person. `merge.clear` requires a human actor and
  nonblank reason and returns `id`, `stop_id`, `actor`, `reason`, `at`. It records
  the clear through the latest active stop; a later new failed result stops
  merges again, but a retry of an already recorded CI result does not. Success
  does not clear a stop. Intent, attribution, stop and clear survive replay
  and backup/restore. Agents' clears are `authority-denied`.
- `status`: `needs_you[]` with `kind` and nullable `subject`, whose `id`
  identifies the task when `kind` is `merge` or `approval`. These two kinds
  mean fid has satisfied the current hand-off's required reviews and open
  major findings, including when no review is required. The loop may mark
  that hand-off's draft PR ready for CI; it never approves or merges it.
  Reconcile this durable state at startup and when idle so a failed ready
  action can be retried on restart. With `LOOP_EPIC` set, mark ready only
  tasks whose `show.issue.parent_id` matches it; other epics' tasks and tasks
  without an epic stay draft. With no scope, reconcile all eligible tasks.
  Other `needs_you` kinds are informational
  to the loop and may grow without a version bump. These existing status
  and show fields are additive in `fid-cli.v2`. Its optional `warnings[]`
  includes `kind`, `summary` and `next_action`. Print `review-post-pending`
  warnings after recording finding responses and during reconciliation;
  pending GitHub delivery does not stop the loop. Other warning kinds may grow.
  The required `backup` object contains `consecutive_failures` (integer),
  `record_error` (nullable string) and `latest` (nullable record). A latest
  record contains `outcome` and nullable `failure`, whose `kind` names a
  recorded failure. After a retryable backup timeout, the loop uses these
  fields to decide whether it may continue. An unreadable or absent latest
  record stops it.
  Task entries under `in_progress` and `ready`, including `epics[].tasks[]`,
  and `needs_you[]` items with task subjects add the same nullable `lane`
  field as `next`. The `merged` digest keeps its existing lane field.
- `review list`: `task_id` and `rounds[]` with `id`, `handoff_id`, `stream`,
  `profiles`, `verdict`, `current`, and `findings[]` with `id`, `profile`,
  `severity`, `summary`, `location`, `evidence`, `fix`, `open`. A finding may
  include `responses[]` with `id`, `actor`, `text` and `handoff_id`. An open major
  may include `answers_after_changes[]`, the IDs of its answers recorded after
  the task's latest CHANGES round in journal order. An absent list means no
  such answers. Pass the declared history to fixers and reviewers, including
  earlier finding IDs for dispositions.
  This existing read command makes a restarted loop independent of local
  agent reports. These and the show fields are additive in `fid-cli.v2`.
- `finding answer <finding> --actor <builder> --text <text>` and
  `finding defer <finding> --actor <builder> --title <title> --epic <backlog> [--summary <text>]`: `response`
  contains `id`, `finding_id`, `task_id`, `handoff_id`, `actor`, `text`, `at`
  and, for a deferral, `deferred_task` with `id`, `title`, `epic_id`, `lane`
  and optional `summary` (the trimmed issue summary when supplied).
  Answers leave findings open; a minor/nit deferral closes the finding and
  files discovered work in `LOOP_BACKLOG_EPIC` (fid's default is `FID-383e4e`),
  awaiting a person's acceptance. If a new deferral is pending, refuse a blank
  backlog setting or one matching the reviewed task's `show.issue.parent_id`
  before recording any responses from the file. Read `show.issue.parent_id`
  again immediately before every deferral command attempt, including retries
  after backoff, and refuse a matching backlog with the same diagnostic.
  These reads share the deferral command's retry deadline. Keep any responses
  already recorded. The read and write are separate commands: a move into
  the backlog and plan approval in that interval can lapse the approval,
  which must then be renewed before new work starts. After a fixer session,
  record its answers before `check`. These commands have no retry key: skip
  a finding when `review list` already has this builder's actor in `responses`,
  including after a partial recording followed by interruption. A failed
  builder process parks the interruption with its report. An unchanged hand-off
  requires a successful process and an answer to every open major with evidence
  recorded after the latest CHANGES round, whose text has not appeared on an
  earlier hand-off or in an answer recorded before that round.
  Record a new answer even when that actor previously responded. Reuse the
  identical answer already recorded on the preceding hand-off when retrying
  only if `answers_after_changes` contains its response ID.
  With no complete fresh answers, the loop parks the interruption with the
  builder's report before recording answers, checking or handing off. It also
  stops if the initially changed head returns to the preceding hand-off during
  checks or publication. A dirty builder tree also parks with the builder's
  report. A refused response stops the loop. A successful record with pending delivery does not.
  These additive commands retain `fid-cli.v2`.
- `backup`: `backup.outcome` (`pushed` or `unchanged` on success). A failed
  backup is a failure envelope and must be reported.
- `start`: `task_id`, `hold_id`, `status` (`in_progress`).
- `heartbeat`: `task_id`, `hold_id`, `last_heartbeat_at`, `expires_at`
  (UTC RFC3339 strings) and `heartbeat_interval_seconds` (300). Renew
  build and review sessions at that interval.
- `park` (build holds): `task_id`, `hold_id`, `mode` (`interrupted` or `waiting`),
  `kept_for_worktree` (boolean). The interrupted form includes `reason`;
  the waiting form includes `question_id`, `question`. Parking ends the
  session. Started work remains kept for this worktree.
- `answer`: `task_id`, `question_id`, `decision_id`, `answer` (text).
- `check`: `task_id`, `checks[]`, each with `id`, `name`, `outcome`, `exit_code`, `counts`,
  `reasons`, `artifact_ids` and `last_output_line`. `last_output_line` is the
  last non-blank line of the retained output, or `""` for no non-blank output.
  Trailing blank lines and the inserted omission marker are skipped; if the
  retained tail is blank, the last non-blank retained head line is used.
  A CRLF ending loses its CR. Other whitespace and control characters on the
  line are preserved as JSON text.
  A counting pass
  has outcome `passed`, exit code 0 and counts true. A failing command
  emits the failure envelope rather than a partial success. For
  `check-unsuccessful` and `check-not-qualified`, `error.details.checks[]`
  adds `id`, `name`, `outcome` and `last_output_line` for every completed
  check, including counting passes in the same request. The existing
  `check_ids`/`outcomes` or `check_ids`/`reasons` details and exits remain.
  If the final repository capture cannot settle, the child outcome and
  output are still recorded, but the result has no end-tree observation
  (`head` and `tree` empty, `dirty: false`, `dirty_digest: null`),
  `counts: false` and reason `tree-unavailable`. The command closes the
  request and refuses with `repository-unavailable` /
  `changed-during-capture` (exit 4, retryable). Later names are not started.
  A capture refusal between checks also closes the request. Earlier counting
  passes remain tied to their own observations. A same-key repeat of a closed
  request returns its recorded refusal.
  Exit 0 with an empty checks array means the lane requires no checks.
  These output fields are additive; the contract stays `fid-cli.v2`.

  The receipt's `output_excerpt` keeps output up to 16 KiB whole. For
  larger output it keeps the first 2 KiB and the end in the remaining
  14 KiB budget, including a separating marker line
  `... <N> bytes omitted, output sha256:<hex> ...`, whose digest is exactly
  the receipt's `output_digest`. The reader identifies this marker by its
  digest-bearing text, independent of its byte offset; marker-shaped child
  lines with other digests remain output. The marker counts toward the
  16 KiB limit; `N` is the number of original output bytes omitted. The end
  continues updating beyond the separate 10 MiB digest cap. Text is normalized to
  valid UTF-8 within the byte budget. An unusually long final line may
  therefore appear as its retained suffix. Same-key retries derive the
  line from the original receipt without rerunning the check. Receipts
  without a digest-bearing marker (all receipts written before this change)
  are read as plain excerpts.
- `handoff`: `task_id`, `status` (`in_review`), `handoff_id`, `pr`, `head`,
  `base`, `required_checks`, `result_ids`. It freezes the evidence and
  returns the task to review; it does not merge.
- `usage record --hold <id> --actor <actor> --tool codex|claude --tool-output <file>
  [--tool-version <text>] --idempotency-key <key>`: `usage` contains the
  immutable session receipt: `id`, `task_id`, `hold_id`, `actor`, `model`,
  `role` (`build`, `fix`, `review`), `stream` (empty, `primary`, `separate`),
  `format`, `counts` (`uncached_input`, `cache_read`, `cache_write`, `output`,
  `reasoning`, `total`), `models` (counts by reported model), `reported`
  (original usage objects), `input_digest` (sha256), `parser_revision`,
  `tool_version`, `version_source` (empty, `output`, `caller`), `recorded_at`.
  The actor must own the session; ended sessions remain recordable. The same
  digest for that session is `duplicate-entity` (4); the same keyed request
  returns its first receipt. Invalid format, malformed or missing usage is
  `invalid-argument` (2), an unknown session `hold-not-current` (4), and a
  different actor `authority-denied` (5). Usage recording failures are printed
  by the loop and it continues; all other calls retain loud failure behavior.
  `--tool` selects the parser and `--tool-output` is raw agent stdout;
  this command has no typed request `--input` or `--example`.
- `usage report [--epic <id>] [--since <date>] [--until <date>]`: a read-only,
  offline comparison of done tasks with usage, selected by inclusive UTC
  completion dates. `tasks[]` contains IDs, lanes, completion times, sessions,
  fresh tokens (uncached input plus output), cache reads, totals and splits by
  role, reported model and tool. `summary.all` and `summary.by_lane` give task
  counts and exact medians per task. The result shape and empty-report behavior
  are specified in `06_DESIGN_PLAN_CLI.md`, "Token usage report". It emits no
  Event and counts no person's ledger calls.
- `review record`: pass `--handoff <id>` from the claimed review work.
  The writer checks that exact hand-off and its route before recording a
  new round. The binding is part of the retry key's request. `round` has
  `id`, `task_id`, `handoff_id`, `stream`,
  `profiles`, `verdict` (`APPROVE` or `CHANGES`, or `MERGE`/`HOLD` for `judge`) and `findings[]` with
  `id`, `profile`, `severity`, `summary`, `location`, `evidence`, `fix`. Pass
  findings to the fixing agent and resolved finding IDs to the next review. CHANGES returns the task
  to the builder. Rework is served at the cap, stopped past it, with
  `waiting.kind: rework-cap`; another worktree can carry on.
- `done <task>`: `status: done`, `completion.task_id`. Pending merge/CI or
  missing evidence is a failure envelope, never a successful waiting task.
- `done` without a task: `outcomes[]` with `task_id` and `status`:
  `completed`, `waiting`, `refused`, `github-unavailable`. Each failed
  outcome includes `refusal.code`; completed outcomes include
  `completion.task_id`. The batch itself exits 0 if it ran, even when
  an individual task waits or is refused; an empty array means no tasks
  needed reconciliation. The loop must inspect every outcome.

## Epic validation verification (RESET 3.1a)

At `none` and each done batch, inspect `status.needs_you` for
`epic-validation-verify` items. Their subject is the epic. Apply `LOOP_EPIC`
when scoped; call `fid epic validation verify <epic> --actor <builder>
--idempotency-key <key>` once per epic per loop invocation, and report every
outcome. A failed result is never retried in that invocation. The loop never
approves a plan or records a person's pass.

Verification requires an `agent:*` or `human:*` work actor. `service:*`
actors are refused with `authority-denied` (exit 5).

The operation is `epic.validation.verify`. A completed batch exits 0 and its
success result contains `epic_id` and `checks[]`, including each result's
`id`, `validation_id`, `outcome` (`passed` or `failed`) and full `commit`.
A failed check is a recorded batch outcome; the caller must inspect it.
Admission or execution errors use failure envelopes and retain loud failure
behavior. The empty check list is valid. Validation definitions may include
`after_landing`, a reason the validation must wait until landing. If absent,
the validation is due before landing. A later validation needs landed work
on the locally known default branch. These are additive fields and
informational scheduling reasons; the version remains `fid-cli.v2`.

## Shadow merge judge (RESET 2.5b)

A judge records `stream: judge`, `profiles: ["merge"]`, a `MERGE` or `HOLD`
verdict and a required nonblank `reason`, alongside the ordinary reviewer,
purpose, verification and empty findings array. Optional `lane_raise` has
`lane` and `reason`; it must recommend a higher lane. No findings or
dispositions are allowed. The call never satisfies or blocks a review gate,
returns rework, counts against its cap or changes the lane in shadow.

Until the person's first call on that hand-off, all read surfaces and the
`review.record` response expose only round identity, `stream: judge`,
`profiles: ["merge"]`, `sealed: true` and empty fields for the round payload.
Reasons, verdict, reviewer, verification, provenance and lane recommendation
remain sealed. `show` adds optional `judge_rounds`; `status` says only that a
judge call is recorded and sealed. The loop passes these redacted reads to
agents. `review post` makes no GitHub call for a sealed round, nor is it
listed as a failed pending delivery. Raw journal, export and SQL remain raw.

`approve` records MERGE. New merge observations never supply a person call.
Historical observed-merge calls remain in the record.
`hold <task> --actor human:<name> --reason <why> [--idempotency-key <key>]`
records HOLD for a task in review. It needs no terminal confirmation, moves
no task state and creates no rework. It returns `decision_id`, `task_id`,
`handoff_id`, `actor`, `reason`, `at` and `verdict: HOLD`. Agent and service
actors are refused, the reason must be nonblank, and a keyed retry returns
the original decision. A task held by a person appears as `needs_you` kind
`held`, with their reason.

The first call is determined by journal order, even within one second.
A later approval or hold is allowed but preserves that comparison. After
the person's call the round shows `person_call` and `agrees` with its full
judge payload, and delivery posts its canonical comment with a receipt.
Replay, rebuild and export/import derive the same first call and reveal.
A person call on a hand-off linked through `default-behind` update receipts
also reveals the inherited round. The receipts must retain the judged
fingerprint throughout the chain, including any interrupted or lapsed hold
replacements. The called hand-off must also have its own observed fingerprint
matching the judge: a return receipt only describes the pre-update change.
New hand-offs with an existing judge or CHANGES round record this optional
`judge_binding` observation (algorithm, fingerprint and exact base/head) in
their immutable receipt, so reveal and review return admission work after
rebuild or import without Git objects. An unavailable observation provides no
proof for inherited reveal. An edited
update's first person call leaves the stale judge sealed. The earliest
qualifying call in journal order supplies the comparison; later updates and
calls never replace it. An ordinary new
hand-off without those receipts cannot reveal an earlier sealed round.
The merged digest selects the judge current for its recorded merged
hand-off, including an inherited round, and preserves its sealing and
automatic-merge attribution. Canonical delivery uses the same reveal rule.
A new hand-off can receive another judge call, even for an unchanged diff,
except when a clean `default-behind` update retains its current call;
completed tasks receive none. No CI wait or judge call is required by `done`.
Judge usage has `role: judge` and `stream: judge`.

## Pre-approved epic task loop (rehearsal only)

An ordinary judge call keeps the sealing and comparison rules above. A
judge round on a hand-off with a recorded run target is visible immediately,
including its verdict and reason in `review record`, `review list`, `show`,
`status` and its PR comment. It has no person-call comparison. Its visibility
follows that hand-off through rework, withdrawal and replay.
The loop prints the call. A judge for a whole epic has its own sealed record.
A task's first HOLD in the run returns its reservation in the same Event.
`next` and `next --claim` offer rework (or resume after a new hold) with
`judge_rework` containing `id`, `handoff_id` and `reason`. The loop carries
that receipt to the builder and permits publication only under the current
run and matching returned hand-off. A second HOLD on the same task in the
same run pauses the run. A plan re-approval does not reset that count.

A restricted check-definition change is returned once before review, with
`check_path_rework` naming the hand-off, target, reason and observed path
restrictions. This return also survives a restart. A second offending
hand-off or a change to a protected path pauses the run.

`status.epic_run` identifies the one open run (even with no selectable task)
and is omitted when there is none. Its starting `base`, branch, repository and
ID come from the original pre-approval. Its `state` is `current`, `paused`
or `disabled`, with optional `changes` explaining the latter two. A run-wide
stop has an optional `stop` object with `summary` and `next_action`. A changed
plan, unanswered question, reached rework cap, merge hold, protected change,
second HOLD, unaccounted merge or existing project-wide merge stop prevents
further run work. A verified history violation and red default CI are durable
records. Only a person may clear red default CI with `merge clear`. Pending CI returns
`done-ci-waiting`; the loop waits, then fetches and verifies both branches
again without using up a command retry budget. A new
approval of the plan cannot clear either recorded stop. Withdrawal removes
the open run and status names its decision while the epic remains open.
Run work
also carries `target` on selected `next` results, `start` and `show`.

The loop reads the started tasks in `status.in_progress.tasks` and
`status.in_progress.epics[].tasks`. For each, `id`, `epic_id`, `status`,
optional `judge_rounds` (including `current`, `handoff_id`, `verdict`,
`reason` and optional `sealed`) and optional `epic_merge` identify a task
ready for consideration or an attempt awaiting reconciliation.
`epic_merge.attempt` includes its `id` and
`permit.request.target.run_id`. `epic_merge.observation` is null while
the GitHub result is unknown. These fields are additive. The loop also uses
the current `ci_candidates` for configured checks. Before recording a
confirmed CI failure, the loop reads `show` for the same hand-off ID and
head. Ordinary CI returns require both the task's `target` and its
`handoff.target` to be absent, including after withdrawal. The trusted
epic loop requires both to match its run, then rereads `status` to confirm
that run is current and check for a current judge HOLD. After a CI return,
`next` and `next --claim` include the current hand-off's `ci_failure` for
run rework and resume as well as ordinary work.

With a matching scope, the accepted launcher fetches the default branch
and runs the epic loop in a private checkout of that commit. All loop
modules and role prompts come from default-branch code. Start the executable
launcher directly or use `python3 -E -s`. The private child and the agents'
fid helper also ignore Python environment overrides and user site packages
from interpreter startup. The configured executable (`LOOP_FID`, default
`fid`) is copied at launch into a private temporary directory outside
worktrees. Before its first fid invocation, each launcher verifies the copy's digest against the current
or rollback digest in the user's `accepted-build.json`. A restart repeats
the verification. A missing record prevents using an executable from a
worktree or `/tmp/fid`. A configured executable outside those locations can
run only after the launcher reads the project's canonical journal from Git's
common directory and establishes that it has no pre-approval history.
Any recorded pre-approval, even one withdrawn, or unreadable journal history
requires an accepted executable before the first fid command. Read the
journal again before each fallback command, including retries and commands
through every agent's exported executable. For ordinary history, read
`status` before `next` or `done` and refuse an open `epic_run` or pending
`epic_merge` anywhere in the project. Recheck the subsequent status before
reconciliation.
The copy is passed by absolute path to the loop and agents, through the
guard for ordinary fallback or configured disk-space checks, and
retained through interruption cleanup. A checkout or `make build` can
replace the original path without changing the running loop's executable.
No loop step installs or accepts a build.

Before selecting work, reconcile pending attempts via
`merge epic-observe <task> <attempt> --actor <actor>`. This reads GitHub and
returns the independently verified observation. A closed unmerged PR, a
mismatched merge or an open PR refuses. Never resend a recorded attempt.
The loop creates a missing initial branch at the signed starting commit
with GitHub's create-ref operation, then fetches both branches. It does not
recreate a missing branch with recorded attempts. Call
`merge epic-verify <epic> <run> --actor <actor>` after the fetches to account
for the branch histories and confirm the current run. The result identifies
the verified epic and run, with `update_needed` true when the fetched main
tip is not included in the epic. Successful verification writes no event.
A confirmed red default CI result or history violation writes a durable
run-stop receipt.

Build new run tasks from their fetched epic branch and open drafts with that
explicit PR base. Before pushing a task branch, creating or editing its PR,
and handing it off, check the current run, task target, hand-off and builder
reservation again. The loop passes `handoff --run-id <id>` so the writer
also checks the selected run under its lock, including on retries. Ordinary
work supplies an explicit empty `--run-id` and default updates recheck the
ordinary hand-off before pushing and handing off. Reviews
and judges use their recorded hand-off. Assured run
tasks require both approving review sessions even when the ordinary
separate-review switch is off or a waiver changes the check lane.
A current task judge HOLD takes precedence over a return for failed CI.
The first HOLD returns the task for judge rework with its reason. A second
HOLD on that task in the same run stops the run.

For a current task judge MERGE, publish the exact matching draft and wait
for the configured checks and all six required Actions jobs. Check the
hand-off's recorded target as well as the task's target, and after reading
the PR recheck its current run, hand-off and visible judge before making
it ready. A review reservation, review record or return for earlier CHANGES
also requires a matching current run hand-off with no current judge HOLD.
The ordinary draft and merge routes exclude run hand-offs. A failure in
an additional job while the configured `quality` gate is unsettled keeps
polling, so a confirmed failure of the configured gate can return the task
to its builder. Then call `merge epic-record <task> --actor <actor> --handoff <id> --head <sha> --base <sha>
--pr <url> --run-id <id> --branch <branch>`. The command obtains the permit
and rechecks all its conditions before writing the attempt. An unsettled PR
CI workflow or unfinished check returns retryable `done-ci-waiting` before
writing any attempt. A successful new receipt identifies the exact proposal
and authorizes one synchronous exact-head merge request using the merge
method `merge`. The caller compares the receipt to its proposal before
sending. Regardless of the immediate GitHub reply, the caller observes the
recorded attempt via `merge epic-observe`. Only a verified observation
counts the task in the epic. The next selection follows another branch
verification. A restart observes a pending attempt before considering a
new send.

Between tasks, an update that is needed is inspected with
`merge epic-update <epic> <run> --actor <actor>`. After the last task it
is due, or earlier if Git reports conflicts or the operator gives a reason
using `LOOP_EPIC_UPDATE_REASON`. The command returns `current`, `not-due`,
`busy`, `waiting`, `clean` or `repair`. The loop waits when main's CI is
unsettled and stops on red main CI. A clean plan identifies the two tips, Git's
merge tree and required CI checks. The loop publishes a separate proposal
branch containing a two-parent merge commit with that tree, then opens
a ready PR targeting the epic. It reuses an exact existing open proposal
after interruption and closes older proposals of that run whose two tips
are ancestors of the new proposal's tips. It waits for all the required
checks and calls
`merge epic-record <epic> --handoff ""` with the exact PR, head, base and
target (and the early reason when supplied). fid independently computes
Git's clean tree and requires those exact two parents and green CI on both
main and the PR. It records the update attempt before the single send.
`merge epic-observe <epic> <attempt>` counts only the exact verified update.
Pending clean updates are in `status.epic_updates`, even after withdrawal.


At an idle boundary after every planned task is in the epic and main is
included, `merge epic-landing <epic> <run> --actor <actor>` returns the
current landing binding and missing evidence. Before that boundary it
returns `not-due`. The loop finds or opens a same-repository **draft** PR
from the recorded epic branch to the recorded default branch. It validates
both endpoints before calling the same command with
`--pr <url> --head <sha> --base <sha>`. The ordinary publication and merge
paths exclude PRs whose head branch begins with `epic/`.

Collection runs missing Assured checks on the clean detached epic head,
then observes the draft's CI, including the tested-tree artifact and both
branch tips. It records each result separately and returns `collect`,
`waiting-ci` or `complete`. If a fetch makes landing no longer due while
CI waits, collection returns `not-due` without a binding. The loop backs up
any recorded evidence and retries from work selection. All current receipts
use the same run, approval, head, base and tree. `missing_checks`, `missing_validations` and `ci_current`
describe the current binding. Once the required landing checks count, the
loop runs `epic validation verify` for missing before-landing check
validations and requires the returned `landing` binding. It waits for pending draft CI even when a required Actions job,
local check or check validation has failed. Collection skips a current failed
check, and the loop skips verification of the batch if a current check validation
has failed. Both rules apply through the poll that settles CI. If draft CI
settles green, the failed local evidence still stops the loop before review.
After investigation, an explicit collection with `--retry-failed-checks` or a
separate keyed `epic validation verify` can record a new attempt on the same
binding. Human and review validations use the person-pass route against
the same binding. Later validations wait until landing. The loop never marks
the draft ready or sends a landing merge.

When collection is due, `whole_review` in `merge.epic-landing` gives the
exact head's approved plan, commit list, required profiles, current review
receipts and `next` stage (`primary`, `rollback`, `separate`, `judge`,
`changes` or `complete`). Once checks, check validations and draft CI are
current, the whole-epic sessions come from the trusted default checkout with a detached review worktree at the binding's
head. They receive `epic report` facts and may run focused probes. The loop
records one receipt per stage with `merge epic-landing <epic> <run> --actor
<actor> --review-input <file>`. The JSON contains the exact `binding` and
`review` input, with a primary `assessment` naming every epic-only commit,
every approved later validation, the check effect and rollback plan. The
rollback stage records the primary reviewer's text in its own receipt. The
loop refreshes both tips before recording each session, and fid rechecks
currency and evidence under lock. Restart picks the next missing stage.
A review requesting changes leaves the recorded findings for repair. When
`next` is `complete`, `epic report` presents the page with fid's facts and
attributed reviewer opinion. Missing person validation passes remain visible,
and the judge stays sealed. The landing decision follows separately.

When exact draft CI fails, fid confirms a failed required Actions job twice
against the draft's current head, base, workflow and attempt. A primary or
separate whole-epic `CHANGES` review is another source of repair work.
Collection creates one run-owned Assured fix at the current finished landing
binding and returns `state: repair` with `repair_id`. The loop backs up the
receipt and returns to task selection. The draft stays open. A later collection
cannot create another repair while the first still owns the run's task slot.
Automatic landing returns count once per repair against the default policy's
Assured rework cap across that run, including merged repairs. An excess return
refuses collection and stops the loop for a person. The repair still has its
own ordinary task rework cap, and a person's send-back is exempt from the
landing cap. The fix has its own branch from the epic tip, which already
contains pinned main, and its own task PR into the epic. `show.epic_repair.landing_fix`
identifies the source draft and the confirmed job, the review receipt, or
both when the same head has both problems. `show.epic_fix_review` supplies the original changes review
record to the builder and reviewers, even after the landing binding ceases
to be current. The fix uses the same Assured checks, hand-off, reviews,
judge and merge/observation gates as update repairs. Once verified in the
epic, it releases the reservation and collection starts again at the new
head, including before-landing validations and all whole-epic reviews.
The page retains the returned review or failed job and the fix's resolution.
The judge on the whole epic remains sealed. Ordinary builds still refuse
these operations.

A conflict creates one Assured run-owned repair. A clean PR whose required
CI fails can also require edits, using `merge epic-update --repair --early <reason> --base <sha> --main <sha>`. The pinned tips must still match.
The loop confirms the same required Actions job failure twice before creating
a repair, including the run, attempt and job link in its reason. The loop
closes the failed clean PR and builds the repair as
ordinary Assured run work, with the pinned main merge prepared on its own
task branch. `show.epic_repair` gives the original update and conflicts.
The builder describes the resolution in its report. Both reviewing
sessions, the judge and checks must pass for the exact hand-off. Check
selection and both review streams use the committed paths against the epic
base plus edits against Git's automatic merge tree and every conflict path.
The hand-off freezes that path set and the exact repair edits. Merge
admission recomputes both sets. Journal replay checks the recorded scope, paths,
checks and review profiles together. If the failure does not recur, a repair
with no edits can hand off Git's exact clean merge tree, with no conflicts
and with all Assured gates still required. If a repair keeps the epic's entire
tree, the review fingerprint uses `epic-repair-commits-v1` instead of a patch ID. It hashes the algorithm
name, pinned epic base, pinned main commit and reviewed head in that order,
each followed by LF, using SHA-256. A different head needs new reviews.
The repair's source is still checked against both the head and current main
before a merge attempt. Repair
edits to protected paths or the approved plan documents refuse. The
verified repair counts as an update receipt and releases its reservation.
It stays outside the signed plan and task progress. After a run is withdrawn,
a person may cancel its unfinished repair through the ordinary cancellation
command, once any merge attempt is reconciled. The run's facts page
lists the update, conflict and resolution.

All four operations refuse in a normal build. The ordinary merge and
completion routes retain their existing gates, including a person's approval
of Assured work.

## Executable declaration

The loop files builder report leftovers before publishing the PR body and
handing off. It creates agent-attributed Standard tasks in `LOOP_BACKLOG_EPIC`
(fid's default is `FID-383e4e`), adds each complete item as criterion 1
(continuation lines folded to spaces for the single-line `--text` flag), and
links the new task `discovered_from` the source task. They await a person's
acceptance. Each step uses a stable retry key derived from source task and
item text, independent of session, HEAD and item order. Retries resume partial
filing and return the same task IDs. The PR body includes those IDs; the
original builder report stays unchanged. Fid's existing commands and their
retry responses supply this behavior; these declarations are additive and
retain `fid-cli.v2`.

The integration goldens select only these result paths. `?` denotes an
optional key; a null parent stays null; `[]` selects each array element.
The version, ok, operation, error.code, error.retryable and process exit
are also pinned. IDs, commits and times are checked by shape and replaced
with placeholders in goldens; journeys assert task identity and exclusivity.

```json loop-contract
{
  "contract_version": "fid-cli.v2",
  "next_kinds": [
    "new",
    "resume",
    "rework",
    "review",
    "judge",
    "none"
  ],
  "waiting_kinds": [
    "waiting-for-you",
    "review",
    "rework-cap",
    "default-behind-cap"
  ],
  "fields": {
    "merge.epic-verify": ["epic_id", "run_id", "update_needed"],
    "epic.report": ["epic_id", "title", "sections[].heading", "sections[].facts[].text"],
    "merge.epic-landing": ["state", "repair_id?", "binding?.epic_id", "binding?.run_id", "binding?.approval_id", "binding?.head", "binding?.base", "binding?.tree", "required_checks[]", "missing_checks[]", "missing_validations[].id", "missing_validations[].verifier", "missing_validations[].state", "ci_current", "records[].id", "records[].current", "whole_review?.next", "whole_review?.commits[]", "whole_review?.approved_plan", "whole_review?.required_profiles[]", "whole_review?.records[].id", "whole_review?.records[].kind", "whole_review?.records[].current", "whole_review?.records[].assessment?.rollback"],
    "merge.epic-update": ["state", "update?.epic_id", "update?.base", "update?.main.ref", "update?.main.commit", "update?.tree", "update?.conflicts[]", "update?.repair_id?", "update?.reason", "required_checks?"],
    "merge.epic-record": ["id", "attribution", "method", "permit.task_id", "permit.actor", "permit.repository", "permit.request.handoff_id", "permit.request.pr", "permit.request.head", "permit.request.base", "permit.request.target.run_id", "permit.request.target.branch", "permit.update?.epic_id", "permit.update?.base", "permit.update?.main.ref", "permit.update?.main.commit", "permit.update?.tree", "permit.update?.conflicts[]", "permit.update?.repair_id?", "permit.update?.reason"],
    "merge.epic-observe": ["id", "attempt_id", "in_epic", "commit.sha"],
    "merge.record": ["id", "task_id", "handoff_id", "head", "actor", "at", "source_ref", "default_commit", "policy", "binding", "attempt_key"],
    "merge.finish": ["id", "intent_id", "outcome", "merge_commit", "actor", "at"],
    "merge.clear": ["id", "stop_id", "actor", "reason", "at"],
    "issue.create": ["issue.id"],
    "issue.ac.add": ["acceptance_criterion.id", "acceptance_criterion.issue_id", "acceptance_criterion.ordinal", "acceptance_criterion.text"],
    "link.add": ["link.from_type", "link.from_id", "link.relation", "link.to_type", "link.to_id"],
    "issue.show": [
      "issue.id",
      "target?.run_id",
      "target?.branch",
      "epic_repair?.repair_id",
      "epic_repair?.base",
      "epic_repair?.main.commit",
      "issue.parent_id",
      "issue.title",
      "issue.spec_md_path",
      "approved_brief?.approval_id",
      "approved_brief?.commit?",
      "approved_brief?.path?",
      "approved_brief?.digest?",
      "approved_brief?.missing?",
      "issue.acceptance_criteria[].id",
      "issue.acceptance_criteria[].ordinal",
      "issue.acceptance_criteria[].text",
      "checks[].name",
      "checks[].required",
      "checks[].satisfied",
      "handoff.id",
      "handoff.head",
      "handoff.pr",
      "merge_readiness?.ready",
      "merge_readiness?.head",
      "merge_readiness?.missing[]",
      "merge_readiness?.required_github_checks[]",
      "judge_rounds?[].sealed?",
      "judge_rounds?[].verdict",
      "judge_rounds?[].reason?",
      "judge_rounds?[].person_call?.verdict",
      "judge_rounds?[].agrees?"
    ],
    "project.status": [
      "epic_run?.id",
      "epic_run?.epic_id",
      "epic_run?.branch",
      "epic_run?.base.ref",
      "epic_run?.base.commit",
      "epic_run?.repository",
      "epic_run?.state",
      "epic_run?.stop?.summary",
      "epic_run?.stop?.next_action",
      "epic_run?.repair?.repair_id",
      "epic_updates?[].attempt.id",
      "epic_updates?[].attempt.permit.update.epic_id",
      "epic_updates?[].attempt.permit.request.target.run_id",
      "epic_updates?[].observation",
      "backup.consecutive_failures",
      "backup.record_error",
      "backup.latest.outcome",
      "backup.latest.failure.kind",
      "ci_candidates?[].task_id",
      "ci_candidates?[].epic_id",
      "ci_candidates?[].handoff_id",
      "ci_candidates?[].head",
      "ci_candidates?[].pr",
      "ci_candidates?[].required_checks",
      "needs_you[].kind",
      "needs_you[].subject.id",
      "warnings?[].kind",
      "warnings?[].summary",
      "warnings?[].next_action"
    ],
    "review.list": [
      "task_id",
      "rounds[].id",
      "rounds[].handoff_id",
      "rounds[].stream",
      "rounds[].profiles",
      "rounds[].verdict",
      "rounds[].current",
      "rounds[].findings[].id",
      "rounds[].findings[].profile",
      "rounds[].findings[].severity",
      "rounds[].findings[].summary",
      "rounds[].findings[].location",
      "rounds[].findings[].evidence",
      "rounds[].findings[].fix",
      "rounds[].findings[].open",
      "rounds[].findings[].responses?[].id",
      "rounds[].findings[].answers_after_changes?[]",
      "rounds[].findings[].responses?[].actor",
      "rounds[].findings[].responses?[].handoff_id",
      "rounds[].findings[].responses?[].text",
      "rounds[].sealed?",
      "rounds[].reason?",
      "rounds[].lane_raise?.lane",
      "rounds[].lane_raise?.reason",
      "rounds[].person_call?.verdict",
      "rounds[].person_call?.actor",
      "rounds[].person_call?.reason",
      "rounds[].agrees?"
    ],
    "project.backup": [
      "backup.outcome"
    ],
    "next.get": [
      "judge_rework?.id",
      "judge_rework?.handoff_id",
      "judge_rework?.reason",
      "check_path_rework?.handoff_id",
      "check_path_rework?.reason",
      "target?.run_id",
      "target?.branch",
      "kind",
      "task.id",
      "hold.id",
      "waiting.kind",
      "answer.question_id",
      "answer.question",
      "answer.text",
      "answer.decision_id",
      "answer.actor?",
      "ci_failure?.handoff_id",
      "ci_failure?.head",
      "ci_failure?.check",
      "ci_failure?.run_id",
      "ci_failure?.attempt",
      "ci_failure?.url",
      "rework_fingerprint_unchanged?",
      "rework?.cause",
      "rework?.default_ref",
      "rework?.default_commit",
      "rework?.handoff_id",
      "rework?.head",
      "rework?.conflicting_paths",
      "rework_allowance?.decision_id",
      "rework_allowance?.rounds",
      "rework_allowance?.reason",
      "rework_allowance?.actor",
      "rework_allowance?.at",
      "review?.handoff.id",
      "review?.handoff.pr",
      "review?.handoff.head",
      "review?.handoff.base",
      "review?.stream",
      "review?.required_profiles"
    ],
    "next.claim": [
      "judge_rework?.id",
      "judge_rework?.handoff_id",
      "judge_rework?.reason",
      "check_path_rework?.handoff_id",
      "check_path_rework?.reason",
      "target?.run_id",
      "target?.branch",
      "kind",
      "task.id",
      "hold.id",
      "hold.model",
      "waiting.kind",
      "answer.question_id",
      "answer.question",
      "answer.text",
      "answer.decision_id",
      "answer.actor?",
      "ci_failure?.handoff_id",
      "ci_failure?.head",
      "ci_failure?.check",
      "ci_failure?.run_id",
      "ci_failure?.attempt",
      "ci_failure?.url",
      "rework_fingerprint_unchanged?",
      "rework?.cause",
      "rework?.default_ref",
      "rework?.default_commit",
      "rework?.handoff_id",
      "rework?.head",
      "rework?.conflicting_paths",
      "rework_allowance?.decision_id",
      "rework_allowance?.rounds",
      "rework_allowance?.reason",
      "rework_allowance?.actor",
      "rework_allowance?.at",
      "review?.handoff.id",
      "review?.handoff.pr",
      "review?.handoff.head",
      "review?.handoff.base",
      "review?.stream",
      "review?.required_profiles"
    ],
    "rework.ci-failure": [
      "task_id",
      "id",
      "returned"
    ],
    "task.start": [
      "target?.branch",
      "target?.run_id",
      "task_id",
      "hold_id",
      "status"
    ],
    "hold.heartbeat": [
      "task_id",
      "hold_id",
      "last_heartbeat_at",
      "expires_at",
      "heartbeat_interval_seconds"
    ],
    "hold.park": [
      "task_id",
      "hold_id",
      "mode",
      "kept_for_worktree",
      "reason?",
      "question_id?",
      "question?"
    ],
    "task.answer": [
      "task_id",
      "question_id",
      "decision_id",
      "answer"
    ],
    "epic.validation.verify": [
      "epic_id",
      "landing?.head",
      "landing?.base",
      "landing?.approval_id",
      "landing?.run_id",
      "checks[].id",
      "checks[].validation_id",
      "checks[].outcome",
      "checks[].commit"
    ],
    "check.execute": [
      "task_id",
      "checks[].id",
      "checks[].name",
      "checks[].outcome",
      "checks[].exit_code",
      "checks[].counts"
    ],
    "task.handoff": [
      "task_id",
      "status",
      "handoff_id",
      "pr",
      "head",
      "base",
      "required_checks",
      "result_ids"
    ],
    "usage.report": [
      "filters.epic",
      "filters.since",
      "filters.until",
      "tasks[].id",
      "tasks[].lane",
      "tasks[].completed_at",
      "tasks[].sessions",
      "tasks[].fresh",
      "tasks[].cache_read",
      "tasks[].total",
      "tasks[].by_role",
      "tasks[].by_model",
      "tasks[].by_tool",
      "summary.all.tasks",
      "summary.all.median_fresh",
      "summary.all.median_total",
      "summary.by_lane"
    ],
    "usage.record": [
      "usage.id",
      "usage.task_id",
      "usage.hold_id",
      "usage.actor",
      "usage.model",
      "usage.role",
      "usage.stream",
      "usage.format",
      "usage.counts.uncached_input",
      "usage.counts.cache_read",
      "usage.counts.cache_write",
      "usage.counts.output",
      "usage.counts.reasoning",
      "usage.counts.total",
      "usage.models",
      "usage.reported",
      "usage.input_digest",
      "usage.parser_revision",
      "usage.tool_version",
      "usage.version_source",
      "usage.recorded_at"
    ],
    "review.record": [
      "round.id",
      "round.task_id",
      "round.handoff_id",
      "round.stream",
      "round.profiles",
      "round.verdict",
      "round.findings[].id",
      "round.findings[].profile",
      "round.findings[].severity",
      "round.findings[].summary",
      "round.findings[].location",
      "round.findings[].evidence",
      "round.findings[].fix",
      "round.sealed?",
      "round.reason?",
      "round.lane_raise?.lane",
      "round.lane_raise?.reason",
      "round.person_call?.verdict",
      "round.person_call?.actor",
      "round.person_call?.reason",
      "round.agrees?"
    ],
    "finding.answer": [
      "response.id",
      "response.finding_id",
      "response.task_id",
      "response.handoff_id",
      "response.actor",
      "response.text",
      "response.at"
    ],
    "finding.defer": [
      "response.id",
      "response.finding_id",
      "response.task_id",
      "response.handoff_id",
      "response.actor",
      "response.text",
      "response.at",
      "response.deferred_task.id",
      "response.deferred_task.title",
      "response.deferred_task.epic_id",
      "response.deferred_task.lane",
      "response.deferred_task.summary?"
    ],
    "task.done": [
      "status?",
      "completion?.task_id",
      "outcomes?[].task_id",
      "outcomes?[].status",
      "outcomes?[].refusal?.code",
      "outcomes?[].completion?.task_id"
    ],
    "task.hold": [
      "decision_id",
      "task_id",
      "handoff_id",
      "actor",
      "reason",
      "at",
      "verdict"
    ]
  }
}
```

RESET 2.4 supplies this declaration and scenario evidence. V9's verifier,
`check:loop-selftest`, lands with the actual loop in RESET 2.5. It tests
startup version refusal and loud failure on an unknown kind using stub agents.
