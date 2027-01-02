# CLI CONTRACT PLAN - fid

> **Current reset CLI; kernel removal delivered on 2026-11-15.**
> [ADR-0013](../adr/0013-reset-fid-to-a-ledger-with-receipts.md),
> [ADR-0014](../adr/0014-build-the-golden-path-on-a-lean-core.md) and `RESET.md`
> govern the lean core. Kernel commands, domain code, Event families and
> tables were removed in RESET 1.5b–1.5d. Retired commands are unknown
> commands; no administrative aliases exist. Section 6 names the retired
> concepts and their replacements; current review/finding commands use lean
> records, and **Response Envelope** below names only the JSON wrapper.

This document defines the current command vocabulary and common transport
contract. `GLOSSARY.md` defines its terms; `LOOP_CONTRACT.md` declares the
subset loops may rely on.

## 1. Global Contract

```text
fid [--project <path>] [--json] <command> ...
fid --version
```

Root help groups commands, in order, under **See where things stand**,
**Plan work**, **Work a task (agents and the loop)**, **Decide as a person**
and **Look after the ledger**. Every new top-level command joins one of these
groups. Cobra's `help` and `completion` remain under **Additional Commands**;
subcommand help keeps its existing layout.

Hand-written command summaries and flag descriptions use imperative sentence
case without a final full stop, for example `List issues` and
`Set the issue title`. Long help uses full sentences with punctuation,
including explanations of descriptor input fields. Descriptor-backed
`--input` flags say `Read JSON input from a file (or - for stdin)`;
`--example` templates and generated completion scripts keep their form.

- `--version` prints one line from the binary's embedded Go build information:
  `fid revision <12 hex characters>, commit <RFC3339 time>, modified=<true|false>`.
  The time is the stamped VCS commit time, and `modified=true` reports
  uncommitted changes in the checkout Go stamped. Go can stamp the enclosing
  checkout's commit and modification state for a nested linked-worktree build.
  A build without complete VCS information, including
  one built with `go build -buildvcs=false`, prints
  `fid VCS information unavailable`. The flag exits successfully without
  discovering a workspace, running git or writing files. `--json` does not
  change this one-line text, and `--project` is ignored for this flag.
- fid needs a git repository, and git 2.31 or later. Discovery normally runs
  `git rev-parse --show-toplevel --path-format=absolute --git-common-dir`
  once from the selected directory. It accepts the combined report when it
  contains exactly two nonempty, newline-terminated absolute paths without
  NUL bytes. On failure or ambiguous output, it queries the top level
  and common directory separately. The project root is that top level,
  with symlinks resolved, so fid works from any subdirectory. The ledger
  is `$(git rev-parse --git-common-dir)/fid`,
  which every worktree of the repository shares; fid never looks for a
  ledger anywhere else (`04_TRD_CONFIG.md` section 1).
- `--project <path>` works like `git -C <path>`: discovery starts at `<path>`
  instead of the working directory, and the root is that path's top level.
  `export import --repository` follows the same rule.
  A hook's relative `GIT_DIR` and Git's inferred worktree are resolved in the
  original working directory before discovery changes directories, so
  `GIT_DIR=.git fid --project <subdir> ...` works from the worktree root.
  This adds one `--show-toplevel` query in the original directory.
  The calling process's environment is unchanged.
- Outside a git repository, every command that opens or creates a project,
  `init` included, refuses with `repository-unavailable` (precondition, exit
  4; details `reason: not-a-repository` and `detail`). In a repository with no
  ledger, the failure is `project-not-found` (exit 3).
- fid keeps ledger writes inside `$(git rev-parse --git-common-dir)/fid`,
  where git cannot track them. Init also writes the committed `.fid.toml`
  and, when configured interactively, user config (below). `backup` also
  writes fid's own clone in the user cache and pushes to the backup target,
  and `restore` fetches into a temporary repository that it deletes
  afterwards (`04_TRD_CONFIG.md` section 2.4). Every command
  that opens or creates a project, `init`
  and `export import` included, refuses with `repository-unavailable`
  (precondition, exit 4; details `reason: unsafe-path` and a `detail` naming
  the locations involved) before it writes anything, where:
  - git and the worktree's `.git` entry name different ledgers, compared with
    symlinks resolved. The usual cause is `GIT_DIR` or `GIT_COMMON_DIR`
    naming another repository. Naming the worktree's own git directory, as
    git does for hooks, is fine, and so is a `.git` that is a symlink.
  - the git common directory is inside the worktree but not within a `.git`
    directory, as `git init --separate-git-dir=<worktree>/metadata` makes it.
    There `git add --all` would track the ledger, and ignore rules wouldn't
    help, because `git add -f` still adds an ignored file. A linked
    worktree's or a submodule's common directory is outside its worktree or
    within a `.git` directory, so they work.
  - the worktree is the ledger directory itself or below it, such as a
    linked worktree created at `<git-common-dir>/fid`. Ledger files would
    otherwise be ordinary files in that worktree.

  A newline in a path doesn't stop discovery. In the separate-query fallback,
  each run reports one path, ended by a newline, and fid strips exactly that
  newline, because a path may itself end in one. An older git echoes
  `--path-format=absolute` back in its report, so fid refuses with
  `unsafe-path`; the detail names the
  installed Git version and the required Git 2.31 or later.
- A project whose ledger directory is registered in the user's
  `accepted-build.json` requires an executable matching the currently or
  previously accepted program file by SHA-256 digest (FID-0bb80c). All
  project commands check before reading, locking or creating the ledger. A
  mismatch gives `repository-unavailable` / 4 with `reason: unaccepted-build`, names both
  the running and accepted builds by commit stamp and executable digest, and
  includes the protected location in `detail`. An unreadable or malformed
  acceptance or an unreadable running executable gives the same code with
  `reason: accepted-build-unavailable`. Linked ledger members sharing a
  protected location or file identity also cause a refusal, including links
  to a journal stored outside the registered ledger and sidecars beside a
  linked SQLite projection. Recorded linked locations remain protected even
  when the registered ledger is unreadable. Ordinary independent files remain
  available, and an alias whose independence cannot be established is refused
  with `reason: accepted-build-unavailable`. Export commands check their
  archive paths, and `artifact verify`, `review record` and `usage record`
  check their explicit input file paths against protected ledger directories,
  even when working with an unlisted project. Help and version remain
  independent of the ledger.
- Output names ledger files by absolute path, in Human text and in JSON, never
  relative to the project root, because a linked worktree's ledger is outside
  that worktree. That covers `init`'s `journal_path`
  and Human receipt (`✓ Initialized <project-id> · ledger <ledger>/`), `journal
  inspect`'s `journal_file`, the `journal_file` and `lock_path` failure
  details, and Human lines that name a journal file or the projection. A
  Human `reason:` line keeps its 200-scalar bound, so a long path there may
  end in `…`; JSON carries it whole.
- `--json` selects the canonical machine representation for operator commands.
- JSON-only backend-port commands never expose another format selector.
- There is no `--format`, `--toon`, `--yaml`, or universal Markdown output.
- Mutations that may be retried accept `--idempotency-key` or the corresponding
  JSON field.
- Concurrent mutations accept `--expected-revision` where applicable.
- Project-relative paths are normalized and cannot escape approved roots.

Ledger mutations made through the work commands (issues, labels, links, the lean
task commands and `artifact verify`) take `--actor` for attribution; the
ledger-level commands `init`, `export create`, `export import`, `backup`,
`restore` and `rebuild` take none. Work commands use
built-in actor-type authority: `agent:<id>` and `human:<id>` may work;
`service:<id>` is refused. A person's decisions require `human:<id>`.
Complex Artifact verification uses exactly one `--input <path|->` JSON
document and requires `--idempotency-key`. All retained command leaves use
the Response Envelope except the `journal inspect` and `sql` diagnostics.
`export import` accepts `--json` and `--repository`, and refuses `--project`.

## 2. JSON Envelope

Success:

```json
{
  "contract_version": "fid-cli.v2",
  "ok": true,
  "operation": "issue.get",
  "result": {"issue": {"id": "FID-123", "kind": "task", "title": "Example", "summary": null, "status": "todo", "status_category": "unstarted", "workflow_id": "task-default", "parent_id": null, "priority": null, "sequence": null, "spec_md_path": null, "revision": 1, "labels": [], "lane": null, "created_at": "2026-08-22T00:00:00Z", "updated_at": "2026-08-22T00:00:00Z", "acceptance_criteria": [], "edited_at": null}},
  "event": null
}
```

When a command detects changed bytes in an applied journal file, it warns
`applied journal file <absolute-path> changed; rebuilding projection`.
Text mode writes `⚠ ` plus that message to stderr in the warning role,
wrapped at stderr's width with the absolute path kept whole. JSON mode adds a
top-level `warnings` array of messages to the success or failure envelope;
it emits no separate text warning. The member is absent when no applied-file
change was detected. It is separate from command-specific `result.warnings`.
A valid edit rebuilds before projected reads return; malformed edited history
still warns and then refuses with the existing replay error. Touching a file
without changing its applied bytes, or appending an unchanged checkpoint
prefix, produces no changed-history warning (ADR-0015, FID-db5e83).

The `journal inspect` diagnostic reads the journal directly without refreshing
SQLite. Its stderr warning instead says
`applied journal file <absolute-path> changed; projection needs rebuilding`,
including when the requested event is missing.

Failure is written to stderr with non-zero process status:

```json
{
  "contract_version": "fid-cli.v2",
  "ok": false,
  "operation": "issue.get",
  "error": {
    "code": "issue-not-found",
    "category": "not-found",
    "retryable": false,
    "message": "Issue FID-123 was not found",
    "subject": {"type": "issue", "id": "FID-123"},
    "details": {}
  }
}
```

No Human message substring is parsed for control flow. Unknown major contract
versions and required enum values reject.

Envelope rules:

- `contract_version` and `operation` are present on success and failure.
- `result` is an object, never a bare array or scalar; list operations use a
  named collection key.
- `event` is `null` for a non-mutating operation and
  `{"id": ..., "occurred_at": ...}` for a mutation that appended one Event.
- `error.details` is always present and may be `{}`; `error.subject` is `null`
  when the failure has no single subject.
- Success and failure envelopes are mutually exclusive: a success envelope has
  no `error` key, a failure envelope has no `result` or `event` key.

This transport wrapper is named the **Response Envelope** in specifications,
code and tests.

`error.category` is a closed set: `invalid-input`, `not-found`, `conflict`,
`authority`, `precondition`, `integrity`, `internal`, `gate-unsuccessful`
(the check runner’s exit-8 category).

## 3. Target Command Tree

### Project and ledger

```text
fid init
fid backup
fid restore
fid status [--all]
fid show <id>
fid rebuild
fid maintenance check
fid journal inspect <event-id>
```

`fid sql <query>` and `fid journal inspect <event-id>` retain their raw JSON
successes (an array for SQL, including `[]`, and an object for inspection).
Their human refusals use section 7's shared display style on stderr. A wrong
positional count names `<query>` or `<event-id>` in the reason, including
when the argument is missing. Missing/extra arguments, unavailable root flags,
rejected SQL statements and missing event IDs use the existing
`invalid-argument` reason vocabulary; these diagnostic adapters retain their
original errors and exit 7. Other diagnostic errors use `internal-error`, or
`journal-replay-stopped` for corrupt or conflicting journal history, also
retaining their original exit status. Grammar flag failures keep their
existing typed code and exit status.

SQL refusals retain the complete `rejected:` statement detail. Journal
inspection retains the advice to check the event ID and journal directory,
as an indented `→` action. Diagnostic replay refusals retain parse errors,
event and entity identities, expected/actual values and the manual-repair
advice. Controls are escaped before layout; structured paths and rejected
statements stay whole, even when they exceed the destination's width. Existing
unbounded diagnostic evidence, including a long missing event ID, remains
complete; this presentation change adds no diagnostic message cut.

RESET 1.5d2: `maintenance check` returns `{status, errors, warnings, info}`,
with `info: {issue_count, recent_activity_7d}`. The removed kernel count and
warnings are absent. Started tasks need no kernel ownership record to pass
maintenance. `warnings` remains an array and `--warn-as-error` retains its
generic promotion behavior. Structural, journal/retry-binding and Artifact
integrity checks still report divergence without repairing data.

Human success is `✓ Checked maintenance · pass`. A successful warning result
prints `⚠ Maintenance check: warn`, followed by every warning finding.
Failures retain section 7's shared refusal summary and typed reason, followed
by every error and warning finding. Findings include their check name, entity
or location and full message: `✗ error: <check> · <entity_id>: <message>` or
`⚠ <check> · <entity_id>: <message>`. Their prose wraps at the destination's
width; structured locations stay whole. Findings keep their collected order,
with errors before warnings, and controls are escaped before layout. Successful
results stay on stdout; failures, including `--warn-as-error`, stay on stderr
with exit 6. Success, warning and error roles apply on a terminal; `NO_COLOR`
removes colour without changing the layout. These short diagnostics never page.

`fid maintenance accept-build [--protect <repository> ...]` records this
executable's acceptance in the user's settings. Always build an installation
from a fresh standalone copy of `main` and run this command as the last step,
after rehearsing replay on a copy. Each repeatable `--protect`
adds the repository's shared ledger and project backup folder ID, requiring
the worktree and ledger IDs to match when a ledger already exists. Existing
protected projects and one previous accepted executable are retained. A first
installation with no protected projects can use an empty list. The command
works outside a Git repository and supports `--json`
(`maintenance.accept-build`), with a result containing
`acceptance: {current,previous,current_digest,previous_digest,ledgers,backup_folders}`
with optional `linked_locations` (resolved protected locations outside the
ledger folders) and a null Event. Acceptance requires a valid VCS commit
stamp with `vcs.modified=false`. Go can give a build from a loop worktree
nested inside the main checkout the enclosing checkout's commit and clean
state, even with uncommitted changes in the worktree. The command checks
Go's stamp and cannot detect this error. Whoever installs fid is responsible
for building from the fresh copy of `main`.
The current and previous commit stamps are for messages. Access is based on the digest of the
running file. A different executable needs acceptance even if it carries
the same commit. Repeating acceptance of the same executable preserves the
rollback build. See
`04_TRD_CONFIG.md` section 2.2 for recovery and storage details.

`fid maintenance vacuum` remains unavailable. Its Human refusal explains
`maintenance vacuum is unavailable; compacting the projection is not implemented`.
The typed `capability-unavailable` reason, its capability/phase evidence, JSON
failure and exit 5 remain unchanged. It never compacts or changes the ledger.

`fid rebuild` prints a completed Human receipt after replay succeeds:
`✓ Rebuilt <absolute-database-path> · replayed <N> events from <M> journal files`.
Indented detail lines retain `schema version: <N>` and `elapsed: <duration>`;
`upgraded <N> events` appears when the count is nonzero or `--verbose` is set.
Empty journals report zero events and zero files. The receipt stays one line,
keeps the full path, uses the success and ID roles on a terminal, and never
pages. JSON retains `{events_replayed,files_replayed,upgraded_events,schema_version}`;
`--verbose` remains unavailable with JSON.

Under ADR-0015, `maintenance check` is the explicit full journal verify.
Before opening or catching up the installed projection, it validates every
Event using replay's line budget, JSON shape, canonicalization and hash,
admission, repeated Event ID, dated-ID order and aggregate sequence rules.
Admission also runs against disposable in-memory state, using the same
projector as replay. Validation writes neither journal nor installed
projection, and always reads history even if its file size and modification
time have not changed.

Each rejected line becomes an `errors` finding with `check: "journal"`,
`entity_id: "<absolute-journal-file>:<line>"` (physical line, starting at 1),
and the rule's message. Rejected Events are treated as absent; validation
continues, and subsequent findings say they follow an earlier failure so
sequence gaps caused by a dropped Event have context. Journal findings are
kept in file/line order and capped at 100. The hundredth includes the rule's
message and says validation stopped there; later lines are not validated.
This cap is separate from the 1,000 findings per severity collection limit.

An invalid journal returns `status: "fail"` through the existing
`projection-divergence` integrity response, with a warning finding saying
projection checks were skipped. It does not refresh, rebuild, create or
otherwise open the installed projection, and `info` retains its shape with
zero counts. Human stderr keeps the failure summary, then prints every journal
error and warning finding in the style above, including the
skipped-projection warning and any journal validation stop notice. Control
characters in locations and messages are escaped. JSON retains the result
shape above. Journal validation failures are findings rather than a
`journal-replay-stopped` refusal. When the journal validates, the command
catches up or rebuilds the projection as needed, then runs the existing
structural, retry-binding and Artifact checks and computes `info` as before.
`--warn-as-error` keeps its existing promotion behavior. RESET 1.5d2 removes
the kernel checks.

`fid init [--prefix <prefix>]` creates the ledger and a committed project
identity file at `<root>/.fid.toml`. It uses an existing valid identity
without rewriting the file; invalid or unreadable identity files are a clear
refusal, and an existing ledger remains `project-already-initialized`.
The project ID is `project-` plus 32 lowercase hex digits (128 random bits),
shared with the new ledger's config and genesis event. fid never stages or
commits the identity file. Text success output is:

```text
✓ Initialized project-<32 lowercase hex digits> · ledger <absolute-ledger-path>/
  → Commit <absolute-root>/.fid.toml to keep this identity in clones
```

The receipt is one line, with success and ID roles on a terminal. The commit
instruction wraps at stdout's width, preserving the full identity path even
when it contains spaces. Neither line pages; `NO_COLOR` removes colour only.

The `project.init` JSON result is
`{project:{id,issue_prefix,root},journal_path,project_identity_path}`.
`project_identity_path` names `.fid.toml` by absolute path; the existing
`project.id` field names its ID. The response keeps its `project.initialized`
event metadata.

After creating the ledger and printing the success lines above, init asks
`Backup repository (git URL or local path; empty to skip): ` only when
stdin and stdout are both terminals, `--json` is off, and no backup target
is set. It stores a non-empty answer in `[backup] target` in
`$XDG_CONFIG_HOME/fid/config.toml` (default `~/.config/fid/config.toml`) and
prints `✓ Saved backup target · config <absolute-config-path>`. The question
uses the label role and wraps at stdout's width; the saved receipt uses the
success role and keeps its full path. Empty answers skip setup; runs that do not
prompt consume no stdin. JSON output stays a single response envelope.
User config is checked before ledger creation when prompting is eligible.
Invalid, unreadable or non-regular `.fid.toml`, and malformed or unreadable
user config in a terminal, use the existing `invalid-argument` code and
Human `reason: invalid-argument` (category `invalid-input`, not retryable,
exit 2, subject null). The details are
`{argument:<absolute config path>,value:null,allowed:["valid project.init configuration"]}`.
The bounded message names the file and cause; neither file is overwritten
and no ledger is created on these refusals. No new code or reason is added.

If reading the answer or saving it fails after ledger creation, the ID and
commit instruction have already been printed. The error begins
`ledger initialized, but backup target setup failed:` and reports the cause,
with the existing `internal-error` code (exit 7). Other internal init
failures keep the fixed message `project initialization failed`.
See `04_TRD_CONFIG.md` section 2 for file formats. `fid restore` is
below, and `fid status` warns until a target is set (below).

`fid backup` copies the ledger off the machine (decisions record D4 / F1). It
takes no arguments. It exports the ledger in `export create`'s format,
validates the archive, writes it into the project's
folder in the backup repository, commits and pushes. The project ID in
`.fid.toml` names the folder, and must match the ledger's; a backup never
replaces a folder another ledger of the project wrote, such as another
clone's. The target is `[backup] target` in user config. fid works in its own clone of the backup
repository, never in a human's checkout, and uses the user's own git
credentials. Backups run outside fid's write path: a backup takes no journal
lock and appends no Event, and no other command pushes. The loop runs it after
each task and a daily cron job runs it too; concurrent backups wait for each
other. `04_TRD_CONFIG.md` section 2.4 has the folder, the clone and the
record. Mark amended ADR-0015 point 3 on 2026-12-30 (FID-583918). Backups
confirm the previously validated Event stream by digest, in order, with
LF between canonical Events, and validate only newly appended Events
against a private replay checkpoint. The checkpoint's own digest is in
the backup record. An absent, changed or unreadable prefix, checkpoint
or record forces complete validation, as does a last full validation
more than 24 hours old, a clock earlier than that validation, or a
different running fid executable. Archive member, Artifact and manifest
validation still runs every time. The backup record's `validation` field
says `full` or `incremental` when Event validation ran. Standalone export
and restore still check every Event. A fault in the incremental
validation of new Events can go unnoticed for up to a day.

Text success output is an unboxed receipt:

```text
✓ Pushed backup <project-id>/ · commit <40 hex digits>
✓ Kept backup <project-id>/ · unchanged at commit <40 hex digits>
```

`unchanged` means the target's tip already holds this exact export, so fid
made no commit and pushed nothing. The `project.backup` JSON result is
`{backup:<record line>,record_path}`: the attempt's line in the record, and
the record file's absolute path. `event` is null.

Every attempt that reaches the ledger is recorded, failed ones included,
except a build-acceptance refusal. Every failure exits non-zero with a typed
failure:

| Failure | Code / exit | Details | Recorded kind |
|---|---|---|---|
| Build refused for a protected ledger or backup folder | `repository-unavailable` / 4 | `reason: unaccepted-build` or `accepted-build-unavailable`; `detail`: protected location or settings error | No record |
| No target set | `invalid-argument` / 2 | `argument`: user config path; `allowed`: `["[backup] target: a git URL or local path"]` | `no-target` |
| Malformed or unreadable user config | `invalid-argument` / 2 | `argument`: user config path; `allowed`: `["valid project.backup configuration"]` | `user-config` |
| `.fid.toml` missing, invalid, or naming a project other than the ledger's | `invalid-argument` / 2 | `argument`: absolute `.fid.toml` path; `allowed`: `["[project] id matching the ledger's project ID"]` | `project-identity` |
| Another backup holds fid's clone for longer than the 2-minute wait | `lock-unavailable` / 4 | `lock_path` | `lock-unavailable` |
| Target unreachable or not a repository | `repository-unavailable` / 4 | `reason: not-a-repository`; `detail`: git's message | `target-unreachable` |
| A network command timed out after two minutes and its process group was cleaned up | `repository-unavailable` / 4 | `reason: backup-timeout`; `detail`: the timeout | `timeout` |
| Target rejected the push | `repository-unavailable` / 4 | `reason: push-rejected`; `detail`: git's account of the rejection | `push-rejected` |
| The project's folder holds another ledger's backup, names no ledger, or names a terminal Event absent from this journal | `repository-unavailable` / 4 | `reason: different-ledger`; `detail`: the mismatched genesis hashes, missing terminal Event hash, or missing manifest evidence | `different-ledger` |
| Export or its validation failed, or reading the journal for genesis or ancestry failed | `internal-error` / 7 | `{}` | `export-failed` |
| Anything else, such as git missing | `internal-error` / 7 | `{}` | `internal` |

The subject is null and `invalid-argument`'s `value` is null.
`repository-unavailable` is retryable; the next backup retries cleanly,
except that `different-ledger` persists until a person keeps one ledger for
the project (`04_TRD_CONFIG.md` section 2.4). Task 1.2b adds two
`repository-unavailable` reasons, `push-rejected` and `different-ledger`,
which Mark approved on 7 and 8 November 2026 (decisions record).
For `backup-timeout`, the loop prints the failure and proceeds after one
recorded timeout, leaving the failed status visible until a backup
succeeds. It stops when a timeout follows another recorded failure or
when it cannot confirm the recorded timeout. Other failures retain
their usual retry policy. Outside
a repository, at an unsafe ledger location, and in a repository without a
ledger, `backup` refuses as every project command does (section 1) and
records nothing, because there is no ledger to record in. If the record
can't be written, the failure says so; after a successful push that is
`internal-error` with the message `backup pushed, but recording it failed:`
and the cause.

`fid restore` rebuilds a lost ledger from its backup (decisions record
D4 / F1). It takes no arguments. It reads the project ID from `.fid.toml` in
the working tree and the target from `[backup] target` in user config,
fetches only the tip of the target's `main`, checks the project's folder,
and imports its archive as `export import` does, into the ledger every
worktree of the repository shares, so it works from any worktree. It
restores only into a repository with no ledger: it never replaces, merges
or updates one, so a rerun once a ledger exists refuses. Fetching takes no
lock; import briefly locks the target repository directory while installing
the ledger. Restore appends no Event, never uses fid's backup clone, and
writes no backup record: a restored ledger starts without one.
`04_TRD_CONFIG.md` section 2.4 has what it fetches and checks. Text success
output is an unboxed receipt:

```text
✓ Restored <project-id>/ · commit <40 hex digits> · ledger <absolute-ledger-path>/
```

The `project.restore` JSON result is
`{restore:{project_id,commit,archive_digest,event_count,terminal_event_hash,genesis_event_hash},ledger_path}`:
the commit restored from, the original archive's recorded `sha256:` digest
from `backup.json` (independent of the rebuilt ZIP's bytes), the restored
journal's Event count, terminal Event hash and genesis Event hash, and the
ledger's absolute path. The genesis hash comes from the archive before import,
so a successful installation needs no further journal read. `event` is null.

Every failure exits non-zero with a typed failure, and a refused restore
leaves no ledger where there was none:

| Failure | Code / exit | Details |
|---|---|---|
| Build refused for a protected destination ledger | `repository-unavailable` / 4 | `reason: unaccepted-build` or `accepted-build-unavailable`; `detail`: protected location or settings error |
| A ledger already exists, checked after build protection and before backup config or the network; or one appeared while the restore fetched | `project-already-initialized` / 4 | subject the project root; `path`: the root |
| Another import holds the target repository directory lock | `lock-unavailable` / 4 | null subject; `lock_path`: the absolute repository root; retryable |
| `.fid.toml` missing or invalid | `invalid-argument` / 2 | `argument`: absolute `.fid.toml` path; `allowed`: `["[project] id naming the backup folder"]` |
| No target set | `invalid-argument` / 2 | `argument`: user config path; `allowed`: `["[backup] target: a git URL or local path"]` |
| Malformed or unreadable user config | `invalid-argument` / 2 | `argument`: user config path; `allowed`: `["valid project.restore configuration"]` |
| Target unreachable, or not a repository | `repository-unavailable` / 4 | `reason: not-a-repository`; `detail`: git's message |
| Target has no `main`, or its `main` has no folder for this project | `repository-unavailable` / 4 | `reason: no-backup`; `detail`: which is missing |
| The project's folder is damaged | `archive-invalid` / 6 | subject export `<project-id>/export.zip`; `archive_path`: `<project-id>/export.zip`; `checks` |
| Anything else, such as git missing | `internal-error` / 7 | `{}` |

Other subjects are null, and `invalid-argument`'s `value` is null.
`repository-unavailable` is retryable. The folder is damaged when its
`backup.json` is missing, isn't a manifest, has a `schema` fid can't
restore, or names another project (check `backup-manifest-invalid`); when
the export's `manifest.json` is missing (`archive-missing`), malformed or
names another project (`backup-manifest-invalid`); when a member isn't a
regular file (`backup-manifest-invalid`); when a declared member is absent
(`entry-missing`), an undeclared member is present (`entry-extra`), its size
differs (`size-mismatch`), or its SHA-256 digest differs
(`member-digest-mismatch`); or when the archive fails `export validate`'s
checks, which keep their own codes. Member refusals name the member. Folder
checks have a null `entry`; import checks retain their own located entries.
`archive-invalid` is an integrity failure and isn't retryable; `archive_path`
names the reconstructed export logically as `<project-id>/export.zip`, since
the temporary ZIP is deleted. `backup.json`'s original `archive_digest` stays
on record and is reported, but never gates restore. Recompression may change
ZIP bytes without changing any member.

`fid export create <archive-path>` writes a deterministic portable archive
with a journal and available Artifacts. `fid export validate <archive-path>`
checks it without importing. `fid export import <archive-path> --repository
<root> --idempotency-key <key>` validates it, stages its journal and Artifacts,
then rebuilds a projection with the running fid and installs it atomically.
Import and restore accept supported older projection schemas (from the lean
schema 19 onwards), as well as the running schema; the archive's projection
is never installed. Unknown manifest schemas and projection schemas above
the running fid's are refused as `archive-invalid` with a nonretryable
`archive-from-newer-fid` check. Its detail names the archive and supported
versions and says to upgrade fid. ADR-0014's kernel-event refusal remains
`schema-unsupported`. No migration is needed for an older backup's projection.

Export successes print labelled receipts on stdout:

```text
✓ Created export <archive-path> · digest sha256:<64 hex digits>
✓ Validated export <archive-path> · status valid
✓ Imported <project-id> · repository <target-root>
```

A same-key import retry prints the same receipt. Backup, restore and export
receipts use the success role, with identifiers, archive paths, commits and
digests in the ID role. They wrap to stdout's terminal width (floor 53),
or 72 columns off terminal, with two-space continuations. Full recorded
references, including paths with spaces, stay whole even when they exceed
the width. Controls are escaped before layout and colour. Receipts never
page; nonterminal output and nonempty `NO_COLOR` omit ANSI only.

An `archive-invalid` human refusal retains its summary and bounded typed
reason on stderr, followed by one indented `check: <code>; entry=<path>` item
per failing archive check, in recorded order. An absent entry omits
`; entry=<path>`. These lines wrap to stderr's own width, keep entry paths
whole, escape controls, and use the error role. Export validation, import
and restore show every check's code and entry with the existing safe summary;
recorded detail text can name removed families and appears only in JSON.
JSON, exits and archive validation rules are unchanged.

Outside a repository and at an unsafe
ledger location, `restore` refuses as every project command does
(section 1).

`fid status` shows what needs you, the epics and tasks in progress and
ready, recent merges, and how current the ledger's backup is (decisions
record D4 / F1, D5 and D8, tasks 1.3, 1.4b and 3.1b). It takes no arguments
and accepts `--all` and `--since <date-or-duration>`. It reads the
projection, local git objects, the backup record and user config, and
writes nothing. Text output is a rounded box at stdout's terminal width,
with a floor of 53 columns and no upper cap. When stdout isn't a terminal
or its size can't be read, the named default is 72 columns. The floor
leaves 10 title columns in the tightest reference row: `show`'s 14-column
label area, a symbol and space (2), the longest generated issue ID (23:
a 16-character prefix, dash and six hex characters), two spaces, and the
two-column right inset. A right-hand state that leaves fewer than 10 title
columns takes its own line under the existing rule. The box is headed
`fid status` and today's local date:

```text
╭ fid status ────────────────────────────────────────────── 2026-11-11 ╮

  IN PROGRESS
  ◆ FID-e3a1c0  Operating experience              ██░░░░░░░░  1/4 done
      ● FID-71a0c2  [standard]  Export validation          in progress
  ◆ FID-8a1b2c  Loop contract                     ░░░░░░░░░░  0/4 done
      ● FID-1f2e3d  [ASSURED]   Contract        interrupted in fid-wt2
                                fields and exit codes

  READY
  ◆ FID-e3a1c0  Operating experience                           3 to do
      ○ FID-c2d4e5  [standard]  Retry a          blocked by FID-71a0c2
                                rejected backup push
      ○ FID-9f13aa  [ASSURED]   Harden login rate limiting        next
      ○ FID-0d4e8b  [routine]   Document backup     working in fid-wt3
                                age

  ◆ FID-8a1b2c  Loop contract                                  3 to do
      ○ FID-2f2e3d  [standard]  Golden tests for the  after FID-1f2e3d
                                contract
      ○ FID-3f2e3d  [standard]  Scenario test for     after FID-1f2e3d
                                rework
      ○ FID-4f2e3d  [routine]   Version the contract  after FID-1f2e3d
  ○ FID-77aa01  [no lane]   Tidy help text
╰──────────────────────────────────────────────────────────────────────╯
```

- **NEEDS YOU** lists what waits on a person. Each item's `✗` line names
  its subject by ID and title, using the reference rows' ID alignment and
  title wrapping at the box width. Its reason follows on an indented line,
  wrapping under itself without repeating the subject ID. This applies to
  every issue-backed kind, including epic plans and validations, acceptance,
  held work and rework caps. Backup has no issue subject: its first line is
  `✗ Backup`, with the backup summary beneath it.
  Each offered command is complete on its own `→` line; alternatives are
  separate lines, never joined with `or`. Acceptance offers both accept and
  cancellation; a rework cap offers allowance, takeover and cancellation.
  Placeholders such as `human:<name>`, `"<why>"` and `<key>` stay literal.
  Long commands use the shell continuations described below. A backup repair
  instruction precedes `fid backup` on its own `→` line.
  One blank line separates each whole item from the next, with none between
  a subject, its reason and its actions. For example:

  ```text
    NEEDS YOU
    ✗ FID-e3a1c0  Operating experience
      plan approval is missing
        → fid epic approve FID-e3a1c0 --actor human:<name> \
            --reason "<why>"

    ✗ FID-9f13aa  [ASSURED]   Harden login rate limiting
      created by agent:orchestrator, waits for you to accept it
        → fid accept FID-9f13aa --actor human:<name>
        → fid issue transition FID-9f13aa --to cancelled \
            --actor human:<name> --reason <text> --idempotency-key <key>
  ```

  JSON keeps its existing `summary`, `next_action` and `subject` fields,
  including the subject ID in summaries and the joined alternatives in
  `next_action`; the following summary forms describe those JSON values.
  Besides backup, waiting-for-you, worktree-missing and hold-lapsed, RESET 2.1
  adds `rework-cap`, `approval` and `merge`. Approval and merge items appear
  only after the latest hand-off's required primary and separate review gates
  and task-wide majors gate are satisfied, using the same evaluator as done. As in V5, a person closing the last
  major can satisfy these gates with a current `CHANGES` round; a later
  `APPROVE` is not required in that case.
  An Assured task with missing or stale approval says `<task>: approve, then
  merge PR #<n>`, adding `, no other-model review` when applicable; its next
  action is `fid approve <task> --actor human:<name> --reason <text>`.
  With current approval, or in other lanes, one `merge` item says
  `<task>: merge PR #<n>`, with the hand-off's PR URL as next action.
  If that hand-off still owns its kept review reservation and no longer
  merges into the local default branch, a
  `default-conflict` item replaces this action: `<task>: PR no longer merges
  into origin/<default>; its builder's worktree takes it back`. JSON names
  `fid next --claim in the builder's worktree`. Text gives the full command
  `fid next --claim --actor <actor> --model <family>/<model>`; the reason
  names the builder's worktree as the place to run it. A person's
  takeover releases that reservation, so the existing approval or merge
  item applies again.
  This is local evidence only: fid never fetches.
  A recorded merge suppresses both items; the existing offline CI states
  apply. Completed tasks have neither. Each IN PROGRESS task's JSON keeps
  the same `approval` and `no_other_model_review` fields as show (below),
  even while reviews are still running.
- **MERGED** follows NEEDS YOU and precedes IN PROGRESS, omitted when empty.
  It lists tasks whose latest recorded merge falls within the last 24 hours,
  whether or not `done` has finished. Subtasks never appear. Its header is
  `MERGED  last 24 hours`, or `MERGED  since <date>` with `--since`.
  Tasks held before their merge come first; within each group the newest
  merge comes first, with ID breaking equal-time ties. Each `✓` row has
  the ID and title. Unfinished tasks also show the merge status flush right,
  such as `merged manually, waiting for CI`, `merged automatically, CI not green`
  or `merged (attribution unclear)` when recorded CI is green and completion
  is still pending.
  An indented detail line, wrapping under itself, gives the merged hand-off's
  effective lane, `PR #<n>`, local merge time (`YYYY-MM-DD HH:MM`), merge
  attribution, judge comparison, holds, reworks and rounded tokens, separated
  by ` · `.
  Matching waivers set that lane; stale waivers do not. Done tasks compare
  waivers against their completion's recorded fingerprint, as `show` does.
  The merged hand-off's judge reads `judge <CALL>, agrees` or
  `judge <CALL>, disagrees` against the person's first call on that hand-off;
  `no judge` means no judge round, and `judge sealed` means a round exists
  without a person's call. Sealed calls never reach text or JSON.
  Holds count `fid hold` records on any of the task's hand-offs at or before
  its merge: `held once` or `held <n> times`, omitted for zero. Reworks count
  every task review round with verdict CHANGES, in any stream, and every CI-failure return: `1 rework`
  or `<n> reworks`, omitted for zero. Tokens sum all task usage sessions:
  raw integers below 1,000, whole thousands (`950K tokens`), or millions to
  one decimal (`82.5M tokens`). They are omitted when no session exists.
  Current held work keeps its existing NEEDS YOU item.
  One blank line separates each task's row and details from the next task.
- **`--since`** changes only MERGED. A date `YYYY-MM-DD` starts at local
  midnight on that day. A duration is a nonnegative whole number of hours
  or days, such as `36h` or `7d`; a day is 24 hours. The header for a duration
  shows the resolved local start date and time. The window includes its
  start and ends at the status clock's current time. Other values, including
  fractional, negative or overflowing durations, refuse with
  `invalid-argument`, naming both forms. It works with `--all` and `--json`.
- **Epics and tasks** appear; subtasks never do. An epic whose own state is
  completed or cancelled is hidden. An epic is in progress when its own
  state's category is `started`, or any of its tasks is started or
  completed; otherwise it is to do. Its progress is its completed tasks over
  its tasks that aren't cancelled.
- **IN PROGRESS** shows each in-progress epic, with its bar and count, and
  its started tasks beneath it with their workflow state, underscores read
  as spaces. An interrupted task (a lapsed hold on a started task) shows
  `interrupted in <dir>` instead. Started tasks with no listed epic follow,
  none or a hidden one.
- Task rows in **NEEDS YOU**, **IN PROGRESS** and **READY** show the lane
  beside the full ID as `[routine]`, `[standard]`, `[ASSURED]` or
  `[no lane]`. The recorded task lane includes any hand-off raise. A
  current waiver against the latest hand-off takes precedence, as in
  `fid show`. A stale or unverifiable waiver leaves the recorded lane
  visible. Titles wrap to fit the lane and the existing verdict layout.
- **WAITING CHECKS** shows every live check waiting for a slot, with its
  task (or epic), check, worktree and each current slot holder's task, check,
  worktree and since time. JSON adds optional `result.waiting_checks`, an
  array of `{task_id, check, worktree, since, holders}`; each holder has
  `{task_id, check, worktree, since}`. Times are UTC RFC3339 with nanoseconds.
  The field and text section are omitted when no check is waiting.
- **READY** shows unstarted tasks outside blocked epics: under its
  in-progress epic (`N to do`), then under its to-do epic (`N tasks`,
  `all tasks cancelled` when every task is cancelled, or `no tasks` when
  empty), then those with no listed epic. Tasks whose epic has open blockers are omitted from text
  and JSON, including with `--all`, and do not count toward the row cap or
  `+N more`. Their epic has no READY row; started tasks remain in
  IN PROGRESS. An in-progress epic with nothing to do has no line here.
  Each task's right-hand column is `fid next`'s verdict for this
  worktree, read without taking work: `next`, `blocked by <ID>` (and `+N`
  for more), `after <ID>`, `working in <dir>`, `working here`, or
  `epic closed`; otherwise it is blank. `<dir>` is the worktree's
  directory name. The task marked `next`
  is what `fid next` would hand out here, which can be below the first
  row, since unblocking work comes first. While this worktree already
  holds a task, that task shows `working here` and no task says `next`.
  A lapsed hold on an unstarted task frees it for anyone.
  One blank line separates each epic and its task lines from the next epic,
  including epics with no tasks. There are no blank lines between an epic's
  tasks. Standalone task spacing is unchanged.
- The text shows at most 10 task rows in READY, then
  `+N more: fid status --all`, where N counts the hidden task rows and any
  hidden epic with no tasks. Epic lines don't count toward the 10. `--all`
  shows every row.
- **Order:** epics, and the tasks in each list, by sequence, then priority
  (lower first), then creation time, then ID; a missing sequence or
  priority comes last, as in `issue list --order`.
- A section with nothing in it is left out. A project with no epics or
  tasks at all shows `○ No tasks yet` and the command that creates a task,
  `fid issue create --kind task --title <title> --actor human:<name>
  --idempotency-key <key>`.
  Section headings keep their existing spacing: a single blank line before
  each section, no blank line between its heading and its first item, and
  none before the box's bottom edge.
- Rows run to two columns inside the box (column 70 at the default width),
  the right-hand text flush right. Every title wraps in full at spaces,
  with continuation lines aligned under its first character. A word too
  wide for its line breaks at rune boundaries, keeping each escape (below)
  whole. An escape wider than its column stands alone and may run past the
  edge. When the right-hand text leaves at least 10 title columns, it shares
  the title's first line; continuations use the full remaining row width.
  Otherwise it takes a line of its own beneath the whole title, still flush
  right. If that text is wider than the row, it wraps at words, each line
  flush right; worktree directory names stay whole, including spaces.
- Summaries, next steps and paths are never cut. Prose wraps at
  spaces to two columns inside the box, its continuation lines indented
  to where it began, and never breaks inside a word. Paths supplied by `status` and `show`
  stay whole, including spaces within a path: user config and backup record
  paths, worktree paths, `Spec`, lane-floor paths and validation recipes.
  A word or path longer than the line stands whole past the edge. Paths
  keep their existing spelling and control escaping; free-form prose is
  not scanned to guess paths. Nor does wrapping break between a date
  and its time, such as `2026-11-05 14:00`. A next step that is a fid
  command (it starts with `fid `) wraps between its arguments, never
  between a flag and its value. Each broken line ends in ` \` and its
  continuation lines are indented two more than the command, so copying
  both lines runs the whole command, and copying only the first leaves
  the shell waiting rather than running half of it:

  ```text
    ○ No tasks yet
        → fid issue create --kind task --title <title> \
            --actor human:<name> --idempotency-key <key>
    ⚠ Can't read user config /home/mark/.config/fid/config.toml; last
      backed up 1 hour ago
        → add [backup] target to /home/mark/.config/fid/config.toml,
          then fid backup
  ```
- Text fid didn't write, such as titles, paths and the backup record's
  failure kinds, has its controls escaped before it is fitted to a column,
  as failure messages' are (section 8, Phase 24 amendment): LF, CR and TAB
  as `\n`, `\r` and `\t`, other control characters (Cc) and format
  characters (Cf, including bidi overrides) as `\uXXXX`, or `\UXXXXXXXX`
  above U+FFFF. JSON keeps the values as they are. Human path echoes in
  init, rebuild, export, restore and journal diagnostics use the same rule.
- Colour is used only when stdout is a terminal and `NO_COLOR` is unset or
  empty. The symbols are always Unicode.
- On a terminal, text taller than the screen pages (below).

The backup's line is the box's last, except when it needs you: then it
appears only as the NEEDS YOU item.

**Policy health (RESET 1.5a1; Mark, 14 November 2026).** Status reads the
trusted local `origin/<default>` policy, using built-in defaults when
there is no origin or file. It never writes a policy snapshot or any
other Event, including after the effective digest changes. Policy
warnings appear inside the box, just above the backup line (or last when
the backup is under NEEDS YOU), in the order below. They appear even in an
empty project and are not NEEDS YOU items. They wrap and indent through
the display package as backup warnings do.

| Kind | Summary | Next action |
|---|---|---|
| `policy-unavailable` | `Policy unavailable: <problem>` | `check the repository: git remote -v` if listing remotes fails; `git remote set-head origin <branch>` for an unknown default; `fix .fid.toml on the default branch, merge it and git fetch` for an invalid or unreadable policy file |
| `checks-not-configured` | `No checks set for Routine, Standard, Assured in .fid.toml` | `add checks to [lanes.routine], [lanes.standard] and [lanes.assured], then merge .fid.toml and git fetch` |
| `test-paths-not-configured` | `No test paths set in .fid.toml` | `add [review] test_adequacy, then merge .fid.toml and git fetch` |

Unavailable policy leaves the whole board visible, with only its one
policy warning: status cannot know which setup keys are missing. When
policy loads, the checks warning lists only lanes missing their `checks`
key, in Routine, Standard, Assured order. For one lane it reads `Standard`
and `[lanes.standard]`; for two, `Routine, Assured` and
`[lanes.routine] and [lanes.assured]`. A missing `[review] test_adequacy`
key gives the test-path warning. Explicit `checks = []` and
`test_adequacy = []` count as set up and give no warning.

| State | When | Line |
|---|---|---|
| `current` | The last backup is at most 24 hours old and nothing is wrong | `✓ Backed up 3 hours ago` |
| `not-backed-up-yet` | No backup is recorded, the ledger began at most 24 hours ago, and nothing is wrong | `○ Not backed up yet` |
| `warning` | Any reason below, while the age is at most 72 hours | `⚠` and the summary, with its next step |
| `needs-you` | The age is over 72 hours | The NEEDS YOU item |

The last backup is the record's latest `pushed` or `unchanged` line, at its
`finished_at`. The age is now less the last backup or, when none is
recorded, less the genesis Event's time. A restored ledger starts with no
record and an old genesis Event, so it needs you until its first
`fid backup`. A time in the future counts as now. The reasons, in this
order:

| Reason | When | Next step |
|---|---|---|
| `no-recent-backup` | The age is over 24 hours | `fid backup` |
| `last-backup-failed` | The record's last line is `failed`, of any kind, however recent the last backup. The text names the kind, and how many failed in a row when it's more than one | `fid backup` |
| `no-target` | User config has no `[backup] target` | `add [backup] target to <user config path>, then fid backup` |
| `user-config-unreadable` | User config is malformed or unreadable, or `$HOME` and `$XDG_CONFIG_HOME` don't locate it | `fix <user config path>, then fid backup`, or `fid backup` when there's no path |
| `record-unreadable` | The record exists but can't be read; the age is then unknown | `fix or remove <record path>, then fid backup` |

The next step shown is the first that applies of: fixing user config, setting
the target, fixing the record, and `fid backup`. A record
line that isn't a whole record, such as a torn last line, is skipped;
appends repair it later. None of these make `status` fail. Relative times
read as minutes, hours or days ago (`just now` under a minute; hours below
48); absolute times are local, as `YYYY-MM-DD HH:MM`. Human text names
failure kinds, never kernel nouns or IDs.

The `project.status` JSON result holds everything the text shows, never
capped, with or without `--all`. `event` is null.

```json
{"generated_at": "2026-11-08T09:00:00Z",
 "backup": {"state": "warning", "reasons": ["last-backup-failed"],
            "summary": "Last backup failed (push-rejected); last backed up 2 hours ago",
            "next_action": "fid backup", "last_backup_at": "2026-11-08T07:00:00Z",
            "ledger_started_at": "2026-11-04T05:00:00Z", "age_seconds": 7200,
            "latest": <record line>, "consecutive_failures": 1, "target_set": true,
            "user_config_path": "/home/mark/.config/fid/config.toml", "user_config_error": null,
            "record_path": "<ledger>/backups.jsonl", "record_error": null},
 "warnings": [],
 "needs_you": [{"kind": "backup", "summary": "...", "next_action": "fid backup", "subject": null}],
 "in_progress": {"epics": [<epic>], "tasks": [<task>]},
 "ready": {"next": "FID-9f13aa", "epics": [<epic>],
           "tasks": [{"id": "FID-9f13aa", "title": "Harden login rate limiting", "summary": null,
                      "status": "todo", "status_category": "unstarted", "epic_id": null,
                      "sequence": null, "priority": 1, "blocked_by": [], "lane": "assured",
                      "reason": null, "after": null, "working": null, "kept": null,
                      "epic_blocked_by": []}]},
 "hint": null}
```

- `generated_at` is UTC. `last_backup_at` and `ledger_started_at` are UTC
  RFC 3339 times; `last_backup_at` is null when no backup is recorded.
- Optional additive fields `merged_since` (UTC RFC 3339) and `merged`
  describe the digest window and its complete ordered list, `[]` when empty.
  Each entry has `id`, `title`, `summary` (the current task summary or null),
  `lane`, `pr_number`, `pr_url`, `merged_at`
  (UTC RFC 3339), `judge_call` and `judge_agrees` (null without a revealed
  comparison), `hold_count`, `rework_count`, `tokens` (integer or null without
  usage), `done` (boolean) and `done_state` (the row's status wording).
  A sealed judge adds `judge_sealed: true` and leaves both comparison fields
  null. These additions keep contract version `fid-cli.v2`.
- `age_seconds` is null when the record can't be read. `latest` is the
  record's last whole line, or null. `target_set` is null when user config
  can't be read, and `user_config_path` null when it can't be located.
  `user_config_error` and `record_error` carry the cause, or null.
- `summary` and `next_action` are the text's, unescaped; `next_action` is
  null when nothing needs doing.
- `warnings` is always present, `[]` when there are none. Each warning
  has `kind`, `summary` and `next_action` (strings), plus only its kind's
  fields. Text and JSON share the same summary and next action. The
  warning shapes are:

  ```json
  {"kind": "policy-unavailable", "problem": "origin's default branch is unknown", "ref": null, "commit": null,
   "summary": "Policy unavailable: origin's default branch is unknown", "next_action": "git remote set-head origin <branch>"}
  {"kind": "checks-not-configured", "lanes": ["routine", "standard", "assured"],
   "summary": "No checks set for Routine, Standard, Assured in .fid.toml",
   "next_action": "add checks to [lanes.routine], [lanes.standard] and [lanes.assured], then merge .fid.toml and git fetch"}
  {"kind": "test-paths-not-configured", "summary": "No test paths set in .fid.toml",
   "next_action": "add [review] test_adequacy, then merge .fid.toml and git fetch"}
  ```

  `ref` and `commit` are strings when known, null otherwise. `lanes` uses
  lowercase names in the text's order.
- A NEEDS YOU item is `{kind, summary, next_action, subject}`. `kind` includes
  `backup`, `waiting-for-you`, `worktree-missing`, `hold-lapsed`, `epic-approval`
  and `epic-ready-to-close`.
  `subject` is null for backup and `{type, id}` for an Issue. An open epic
  (`todo` or `in_progress`) with stale plan approval gets `epic-approval`
  even when no unstarted tasks remain. An epic with unstarted tasks and
  missing approval also gets `epic-approval`. An open epic with at least
  one direct task, no open task and no outstanding `epic-approval` item
  gets `epic-ready-to-close`, subject `{type: "epic", id}`, summary
  `<id> has no open tasks and is ready to close`, and next action
  `fid done <id> --actor human:<name> --reason "<why>"`. Completed and
  cancelled tasks are finished; a task in review is open. Empty, closed
  and cancelled epics do not receive the close item. Eligibility uses the
  same predicate as epic completion, over all direct tasks in status's one snapshot,
  before display truncation. Status writes no Event and needs no network.
  For a task subject the item also has `lane`, null if unset.
- An epic is
  `{id, title, summary, status, status_category, state, sequence, priority, progress: {done, total}, tasks}`,
  `state` being `in-progress` or `to-do` and `tasks` the section's tasks.
- A task is
  `{id, title, summary, status, status_category, epic_id, sequence, priority, blocked_by, lane}`,
  `blocked_by` listing its open blockers' IDs in order. IN PROGRESS tasks
  also have `working` and `kept`, null when absent. READY tasks add
  exactly `next`'s queue entry fields: `reason`, `after`, `working`, `kept` and
  `epic_blocked_by` (below). `working` is
  `{hold_id, worktree, here, actor, since, expires_at, last_heartbeat_at, lapsed}` or null;
  times are UTC RFC 3339 and `lapsed` is true for interrupted work.
  `lane` is `routine`, `standard`, `assured` or null and follows the same
  hand-off and waiver rules as the text.
- In both epic and task rows, `summary` is the current issue summary as a
  string, or null when absent.
- `ready.next` is the ID `fid next` would hand out here, or null when
  nothing can be handed out or this worktree already holds a task. READY
  keeps status's order, rather than `next`'s unblocking-first queue order.
- `hint` is `{summary, next_action}` for a project with no epics or tasks,
  and null otherwise.

Outside a repository, at an unsafe ledger location, and in a repository
without a ledger (`project-not-found`, exit 3), `status` refuses as every
project command does (section 1). Journal replay failures keep their codes;
any other failure, such as a journal whose first Event can't be read, is
`internal-error` (exit 7). Task 1.3a adds no codes or reasons.

**The pager** (task 1.3b). `status` and `show` page long text, as git's
commands do; no other command pages.

- Text pages only when stdout is a terminal and the text is taller than
  the screen. fid reads the terminal's size (`TIOCGWINSZ`) and counts rows
  at its width, so a line the terminal wraps counts as more than one.
  Text that fits, `--json` and piped output are printed directly.
- The pager is `$PAGER` when it is set, and `less` otherwise; an empty
  `PAGER` or `cat` means none. As git does, a pager with arguments or
  shell syntax, such as `PAGER="less -S"`, runs through `sh -c`, and a
  plain name is found on `PATH` and run directly.
- fid sets `LESS=FRX` (quit if the text fits one screen, keep colours,
  don't clear the screen) only when `LESS` is unset: the user's own `LESS`
  wins.
- Colour is decided by stdout being a terminal, before the text reaches
  the pager.
- When the pager can't start, such as when `less` is missing, fid prints
  the text directly. Quitting the pager early isn't an error. fid waits
  for the pager to exit, through an interrupt typed in it, and its exit
  code is its own.
- There is no `--no-pager`: `PAGER=cat` or a pipe turns paging off.

`fid show <id>` shows one issue (decisions record, 8 November 2026 details
for task 1.3). It takes the issue's ID, matched exactly, with no prefix or
case matching, and no flags. It is a read: it refreshes the projection like
every read, records no Event and makes no network calls. Text output is
`status`'s box at the terminal's width (floor 53, no upper cap; default 72
without a known terminal size), its top border naming the issue's ID and kind:

```text
╭ FID-71a0c2 ──────────────────────────────────────────────────── task ╮

  ● Export validation                                      in progress
    Check archive members before import so damaged exports cannot
    enter the ledger.

  Dates       created 2026-12-21 · edited 2026-12-24
  Epic        ◆ FID-e3a1c0  Operating experience              2/7 done
  Priority    P1
  Blocks      ○ FID-c2d4e5  Retry a rejected backup push         to do
              ○ FID-0d4e8b  Document backup age                  to do
  Labels      backup, export
  Spec        docs/specs/02_TRD.md

  ACCEPTANCE CRITERIA
  1  fid export validate refuses an archive whose member digests don't
     match its manifest, naming the first bad member

  2  A truncated archive is refused, not read to its end

  SUBTASKS                                                    1/3 done
  ✓ FID-aa01b2  Check the manifest schema                         done
  ● FID-aa02b3  Validate member digests                    in progress
  ○ FID-aa03b4  Refuse a truncated archive                       to do
╰──────────────────────────────────────────────────────────────────────╯
```

- **Heading.** The issue's mark, its title, and its state flush right.
  Workflow states read with underscores as spaces, and `todo` as `to do`.
  The title follows the same wrapping rule as the reference lines,
  its state staying on the first line when that leaves at least 10 title
  columns, or taking a line of its own beneath the whole title. An epic reads
  as `status` reads it: `in progress` once its own state's category is
  `started` or any of its tasks has
  started or completed, `to do` before then, and its own workflow state,
  such as `done`, once it is completed or cancelled.
- **Summary.** When set, it appears beneath the heading, aligned with the
  title and wrapped at words to the box width. With no summary, the heading
  takes its usual space.
- **Marks.** `✓` completed, `●` started, `○` unstarted, `◆` an epic, and
  `✗` cancelled, muted rather than red, since cancelled isn't an error.
- **Rows**, each only when it has something to show, in this order:
  - `Dates`: always present, showing `created YYYY-MM-DD` and, when it
    falls on a different local calendar date, ` · edited YYYY-MM-DD`.
    With no recorded creation time, it shows `created unknown`. Edits are
    changes to the title, summary, lane or brief link through `issue update`
    and additions of acceptance criteria. Updating the status, priority or
    labels, changing links or moving an issue, recording work and decisions,
    raising the lane at hand-off, editing the contents of a brief file and
    changing epic validations do not count.
  - `Task`: a subtask's task, with its state;
  - `Epic`: the issue's epic (a subtask's is its task's epic), with
    `N/M done`;
  - `Progress`: an epic's bar and `N/M tasks done`, when it has tasks;
  - `Scheduling`: on an epic with scheduling, `one at a time, in sequence`
    for `sequential`, or `by priority` for `prioritised`;
  - `Priority`: `P<n>`;
  - `Blocked by` and `Blocks`, each issue on its own line under the value
    column, with its state;
  - `Labels`, comma-separated, and `Spec`, `spec_md_path` as stored;
  - `Lane`: on a task, `Routine`, `Standard`, `Assured`, or `not set`;
  - `Approval`: after Lane, on unfinished tasks when the latest hand-off's
    lane is Assured, including a lane raised by its floor. `○ missing` means no approval
    exists. A current approval reads `✓ <decision> <actor> · <at>`; a stale
    one reads `⚠ stale · <decision> <actor> · <at> · approved an earlier change`.
    Current is green, stale yellow, missing muted when colour is enabled.
    A second line says `no other-model review` when no current primary or
    separate round came from another model family than every builder's.
    Unknown agent builder models and unknown reviewer models cannot establish
    other-model coverage. Every current round may establish it; stale rounds
    cannot. The approve prompt and done use this same reader.
  - `Working`: on a held task, `here, since 09:02, until 10:02`, or
    `in <full path> by <actor>, since 08:40, until 09:40` elsewhere. An
    interrupted task reads `⚠ interrupted in <full path> by <actor>: work
    stopped at 07:15 without a park`, using the hold's last heartbeat. Times are local `HH:MM`, adding the
    date when it isn't today. A lapsed hold on an unstarted task frees it,
    so it has no Working row.

  Labels are 10 columns wide after the two-space indent, so values begin
  at column 14. Checks follows `Approval` (or `Lane` when approval does not
  apply). Done tasks use their completion receipt below; later tasks add
  next as the last, a NEEDS YOU block under the heading, and an epic's approval
  and validations.
- **Reference lines**, in rows and lists, follow `status`'s row rules: a
  mark, the ID, two spaces, the whole title wrapped under itself, and the
  right-hand text flush to two columns inside the box on the first line,
  or on a line of its own beneath the title when sharing would leave fewer
  than 10 title columns.
- **Blockers** are read from either link, the blocker's `blocks` or this
  issue's `blocked_by`, any issue kind; `Blocks` is the reverse. The text
  lists only issues that aren't completed or cancelled, so `Blocked by`
  means waiting now. Both lists, and the children, are in `status`'s
  order.
- **ACCEPTANCE CRITERIA**, for tasks and subtasks: each criterion's
  ordinal, then its text, wrapped under itself, in ordinal order. One blank
  line separates consecutive criteria, with no extra blank line before the
  first or after the last. JSON retains the recorded criteria.
- **Children.** An epic's `TASKS` lists each task once, completed and
  cancelled included, uncapped. Each task row shows the lane beside the
  full ID with the same labels and colours as `status`: `[routine]`,
  `[standard]`, `[ASSURED]` or `[no lane]`. The lane includes any
  hand-off raise, and a current waiver takes precedence for started work.
  A stale or unverifiable waiver leaves the recorded lane visible.
  As in MERGED, a completed task uses its merged hand-off's lane and
  reads waiver currency from the completion's fingerprint, without Git
  objects. Older completed tasks without a merge or an applicable waiver
  show their recorded lane. Cancelled tasks always show their recorded
  lane. Titles wrap to fit the lane and the existing right-hand layout.
  A task's `SUBTASKS`, headed `N/M done`, lists every subtask. Each child
  shows its state on the right or, while it is unstarted and has open
  blockers, `blocked by <ID>` and `+N` as `status` does. A subtask has
  no children.
- **Validation recipes (RESET 3.1b, amended by FID-17214e).** One blank line
  precedes an epic's VALIDATIONS block and separates consecutive validations.
  Each validation's state follows its ID in brackets, for example
  `V1  [missing]  The full test suite passes`. The IDs and states occupy
  aligned columns, and the claim and its wrapped lines start in the same
  column. The `[missing]`, `[stale]` and `[failed]` states use the warning
  colour as `[ASSURED]` does in task rows, while `[current]` uses normal
  text. Each validation names its verifier and any evidence commit and
  review rounds. Human validations also name their recipe path. Recipe
  contents appear in JSON only, read exclusively from the locally known
  default-branch commit that `fid epic validation pass` uses. Show stays offline.
  A missing recipe, non-regular file, missing local object,
  unavailable default branch or unreadable text produces one diagnostic
  line beneath the row naming its path and reason, and show still succeeds.
  Controls in that line are escaped by the usual rules. Recipe text must
  be valid UTF-8 without NUL bytes.
  Human validation JSON adds optional `recipe_text` and `recipe_error`:
  the text as stored and null error on success, or null text and the reason
  on failure. `check:` and `review:` validations gain neither field.
- Sequence, revision, workflow ID and times appear only in the JSON's
  `issue`. Concern fields are retired (section 6). Neither text nor JSON
  shows triage status, the owner role or actor (apart from actors in Working,
  Approval and Completed), or links other than `blocks` and `blocked_by`.
- Text fid didn't write is escaped, fitted and wrapped as in `status`,
  and long text pages as `status`'s does.

The `issue.show` JSON result holds everything, with a null `event`:

```json
{"issue": <issue.get's issue>,
 "state": null,
 "epic": {"id": "FID-e3a1c0", "kind": "epic", "title": "Operating experience",
          "summary": null,
          "status": "in_progress", "status_category": "started", "progress": {"done": 2, "total": 7}},
 "task": null,
 "working": null,
 "kept": null,
 "checks": [],
 "checks_base": null,
 "completion": null,
 "approval": null,
 "no_other_model_review": null,
 "warnings": [],
 "scheduling": null,
 "blocked_by": [{"id": "FID-1a2b3c", "kind": "task", "title": "Escape controls in status",
                 "summary": null,
                 "status": "done", "status_category": "completed"}],
 "blocks": [<reference>, <reference>],
 "progress": {"done": 1, "total": 3},
 "children": [{"id": "FID-aa01b2", "kind": "subtask", "title": "Check the manifest schema",
               "summary": "Reject unsupported manifest versions.",
               "status": "done", "status_category": "completed", "sequence": null,
               "priority": null, "blocked_by": []}]}
```

For unfinished tasks, approval's JSON is null before the first hand-off and for non-Assured
hand-offs. Otherwise it is `{"state":"missing"}`, or an object whose `state`
is `current` or `stale`, with `decision_id`, `actor`, `at` (RFC3339), and
`fingerprint` (the recorded fingerprint value). Freshness comes from
`approvalrecord.Current` against the latest hand-off's fingerprint; an earlier
approval of an identical change remains current. The state is also
`not-required` when a current waiver lowers the gates. Show's Lane row names
the waived lane and uses the shared current/stale decision presentation.
When waivers exist, show and status's in-progress task JSON include `waivers`,
an array of full decisions with `current` booleans. Status appends
`stale waiver` to a task's verdict when no waiver matches the latest hand-off.
An effective non-Assured lane does not request approval or separate review.
`no_other_model_review` is a boolean for Assured hand-offs, null when not
applicable or unknown. Both commands operate offline, without fetching.
For an Assured hand-off whose frozen project policy has `separate_review =
false`, show also includes `"no_separate_review":true` in JSON and says
"no separate review" beside the approval disclosure in text. The JSON field
is omitted otherwise. The approval preview on stderr says the same in both
text and `--json` modes and omits the separate stream's missing-review row;
`--json` continues to return the decision receipt on stdout. This exception
does not remove the primary review, approval or `## Rollback` requirements.
Unavailable current policy or comparison retains approval evidence from the
recorded endpoints. If those endpoints cannot be fingerprinted locally, an
`approval-unavailable` warning names the task and problem; unknown approval
and disclosure fields are null. An absence of approvals or reviews remains
known without those objects. Neither command writes an approval or any Event.

For a **done task**, a `Completed` block follows the header rows and precedes
acceptance criteria and children (RESET 2.3b). It expands the immutable
completion record and only the evidence IDs that record names:

- Completion time, ID and `fid done` actor.
- PR number, merge commit and merge time.
- Each counted CI result's conclusion, run ID as `run <id>` and commit.
  When recorded, the full CI URL follows on its own continuation row,
  never wrapped or cut, even on a narrow terminal. No URL row is shown
  when no URL was recorded. Multiple counted runs remain separate.
- Completed hand-off ID and head, and the completion's fingerprint.
- Each counted round's ID, stream, verdict, reviewer actor and model.
- Assured approval's decision ID, person and time; the recorded
  `no other-model review` disclosure when true; `Rollback present` or
  `Rollback absent` as recorded.

Text reads `CI ✓ success · run 101 on <commit>` for a successful CI result.
Text shortens commit SHAs and the fingerprint to eight characters. Times
use the existing local clock format, adding the date when not today. Values
wrap beneath the label and external text is escaped as in other show rows.
The ordinary Hand-off and Approval rows are replaced by this block.

A done task's Checks rows list the required checks and exact result IDs
recorded by its completed hand-off. They show the pass time and `counts at
<head>` with the completed head, rather than comparing to today's HEAD,
policy or lane floor. Subsequent checks cannot replace these results.
Unfinished tasks retain their current check and approval comparisons.

JSON always includes `completion`: null except for done tasks. Its object
contains the completion record's typed fields (`id`, `task_id`, `handoff_id`,
`merge_id`, `observed_ci_result_ids`, `ci_result_ids`, `round_ids`,
`approval_id`, `fingerprint` with algorithm/value/base/head, `rollback_present`,
`no_other_model_review`, `actor`, `at`), plus these expansions:

- `handoff`: the named hand-off record, or null.
- `merge_observation`: the named merge observation, or null, with `number`,
  `merge_commit` and `merged_at` among its fields.
- `ci_results`: counted CI result records, including `id`, `run_id`,
  `head_sha`, `conclusion` and `url`.
- `rounds`: the counted review round records, including `id`, `stream`,
  `verdict` and `reviewer: {actor, model, ...}`.
- `approval`: the named approval record, or null, including `decision_id`,
  `actor` and `at`.
- `missing`: an array of explanations, such as `CI result missing · CIR-...`.

Full SHAs, fingerprints and recorded RFC3339 timestamps remain in JSON.
The existing top-level `handoff`, `floor`, `approval` and
`no_other_model_review` fields describe that completed evidence too. A named
approval has state `current` historically; no current fingerprint is computed.
Missing named records stay null or absent from their arrays, and appear as
`⚠ <kind> missing · <id>` in text. A done task without a completion row has a
completion object with empty expansions and `completion record missing`;
its unavailable completion record fields are omitted. Older receipts without
a fingerprint say `fingerprint missing`; rounds without a model say `model
not recorded`. Available facts still render. These reads need no historical
git objects and make no GitHub call. Epics, subtasks and cancelled tasks keep
their existing displays, with `completion: null`. Show is outside the loop
commands, so no declared loop-contract field changes.

- `issue` is exactly `issue get`'s, including `summary` and `edited_at`.
  `edited_at` is the timestamp of the latest recorded edit as defined by
  the Dates row, with the full
  precision of its journal event, or null when no qualifying dated edit
  is recorded. Older history can supply a date from a criterion addition,
  explicit field changes or dated activity that identifies an edit. Current
  Events supply their edit classification from their Effects, regardless of
  what their activity details say. History without enough detail supplies no
  edit timestamp. `created_at`
  and `updated_at` keep their existing meanings. `state` is null except on an epic,
  where it is `in-progress` or `to-do` as in `status`, or `completed` or
  `cancelled` by its own state's category.
- `epic` is the issue's epic and `task` a subtask's task, or null. Each
  non-null reference has `{id, kind, title, summary, status, status_category}`.
  `epic` also includes `progress`.
- `working` is the task's live or interrupted hold, in `next`'s
  `{hold_id, worktree, here, actor, since, expires_at, last_heartbeat_at, lapsed}` shape,
  or null when nobody holds it (including a lapsed unstarted task).
- `scheduling` is `"sequential"` or `"prioritised"` on an epic with
  scheduling, null otherwise.
- `blocked_by` and `blocks` list every link in both directions, whatever
  the other end's state, each `{id, kind, title, summary, status,
  status_category}`.
- `progress` counts the children, completed over not cancelled; it is
  null for a subtask and for a task with no subtasks.
- `children` is `[]` when there are none. Each entry has
  `{id, kind, title, summary, status, status_category, sequence, priority, blocked_by}`.
  A child's `blocked_by` lists its open blockers' IDs, in order.
  Each entry on an epic also carries
  `lane` with the same effective lane as its text row (`"routine"`,
  `"standard"`, `"assured"` or null when unset). Subtask entries have
  their existing fields.
- All issue objects and references carry the current `summary` string, or
  null when absent.

An unknown ID, including an ID of another kind of record, such as an
acceptance criterion's, is `issue-not-found` (exit 3), as for `issue get`.
Its text names where to find IDs, a line only `show` adds:

```text
error: issue was not found
reason: issue-not-found; id=FID-nope
next: fid issue list
```

A missing ID is `invalid-argument` (exit 2). Outside a repository, at an
unsafe ledger location, and in a repository without a ledger, `show`
refuses as every project command does (section 1). Journal replay
failures keep their codes; any other failure is `internal-error` (exit 7).
Task 1.3b adds the operation `issue.show`, and no codes or reasons.

### Issue tracker

```text
fid issue create|get|list|update|move|transition
fid issue ac add|list
fid label add|list
fid issue label add|remove
fid link add|remove|list
fid next [--claim --actor <actor>] [--epic <epic>] [--explain]
```

**Issue summaries.** `fid issue create --summary <text>` and
`fid issue update <id> --summary <text>` set the optional summary on any issue
kind. It is one paragraph of valid UTF-8, trimmed at both ends. It must contain
between 1 and 500 Unicode code points after trimming, with no line breaks or
control characters. Invalid text refuses before recording an Event. Use
`fid issue update <id> --clear-summary` to remove it. The flag conflicts with
`--summary` and follows the clearing rules below.

JSON issue objects include `summary`, a string when set or `null` when
absent. Create, update and transition receipts show the summary at the time
of the operation, including on a keyed retry. Issue objects in `show`,
`issue get`, `issue list`, `status` and `next` show the current summary.
Update receipts report summary changes in `changes`. In text, `show`
displays the current issue's summary beneath its title. Issue rows in
`status`, `next` and `issue list` continue to show the title and state.

**Clearing optional issue fields.** `fid issue update <id> --clear-spec-md`
removes the spec Markdown path, and `--clear-priority` removes the priority.
Use the flags independently or together. `--clear-spec-md` conflicts with
`--spec-md`, and `--clear-priority` conflicts with `--priority`. A blank
`--spec-md` still refuses, and `--priority` still accepts `0` through `5`.
A cleared value is recorded as `null` in the ordinary issue update and
survives a rebuild. Clearing an already unset field makes no change. An
update with no changes refuses, while a retry of the original request with
the same idempotency key returns its recorded result.

**Issue list filters.** `fid issue list --lane <routine|standard|assured>`
matches a task's recorded lane. Pass `--label <name>` once per label to
require every named label. Each occurrence takes one exact label name.
`--search <text>` matches a case-insensitive literal substring of the title
only and refuses blank text. These filters combine with one another and
with `--kind`, `--status`, `--status-category`, `--epic` and `--priority`.
Text and JSON return the same matches in the requested order.

**Human reads (`issue get`, `issue list`, `issue ac list`).** Issue reads
use aligned, unboxed rows: a state symbol, the complete ID in the ID role,
the whole title wrapped under itself, and the human state flush right,
using the same wrapping and 10-column rule as `status`. IDs and title
starts align across a list. States read `to do`, `in progress`, `in review`,
`done` and `cancelled`; cancelled rows are muted, retaining the ID role.
`issue get` prints one issue row with any continuations.
Acceptance criteria keep their numbered prose without IDs; ordinal columns
align, with full text wrapping beneath its own text in the following lines.
One blank line separates consecutive criteria, with no extra blank line
before the first or after the last. The two criteria in the `show` example
read this way in `fid issue ac list`.

```text
1. fid export validate refuses an archive whose member digests don't
   match its manifest, naming the first bad member

2. A truncated archive is refused, not read to its end
```

Controls are escaped before layout. Empty lists print `○ No matching issues`
or `○ No acceptance criteria` in the muted role. These reads use stdout's
width and page when taller than its terminal, following section 7.

**`fid activity list [--on <type>/<id>] [--since <date-or-time>]
[--event <event>]`.** Human output keeps the time and event of each entry,
in their existing order. Times use `display.Clock`: local `HH:MM` today,
`YYYY-MM-DD HH:MM` otherwise. The muted time column aligns the events;
event names read with spaces in place of hyphens, with full text wrapping
under the event. Escape controls before layout. An empty result prints
muted `○ No matching activity`. Output uses stdout's width and pages when
taller than its terminal. JSON retains the recorded timestamps and event
names, including the same fields and ordering, and filters and refusals
retain their contracts.

**Human issue write receipts.** Successful issue writes use stdout and the
shared `✓ <Verb> <ID> · <useful result>` receipt, with success and ID roles:

```text
✓ Created FID-c2d4e5 · (task) "Retry a rejected backup push" · Standard
✓ Updated FID-c2d4e5 · 2 fields changed
  priority 2 → 1
  title "Before" → "After"
✓ Transitioned FID-subtask · to do → in progress
✓ Cancelled FID-c2d4e5
✓ Added AC AC-a1b2c3 · on FID-c2d4e5 (ordinal 1): "Keep the full evidence"
✓ Added label FID-c2d4e5 · "api"
✓ Removed label FID-c2d4e5 · "api"
```

Creation keeps the kind, quoted title and optional title-case lane. Updates
retain one indented detail per changed field with every recorded before/after
value, using `→`, `(none)` for null and the existing quoted-string/list
notation. A single change says `1 field changed`; an empty returned change
list says `no changes`. Submitting an update that changes no field still refuses.
A lane-only update names the resulting lane in its receipt and also shows
the exact before/after values in a detail line. Subtask transitions use human
state names, including cancellation (`to do → cancelled`); a person's task
or epic cancellation keeps the `✓ Cancelled <ID>` receipt. Label names use
the semantic label role, independent of their stored colour.

Titles, reasons, criteria and changed-value details wrap in full at stdout's
width (72 off terminal), with two-space continuations. Structured spec paths
stay whole. Controls are escaped before layout and colour. Receipts never
page or add routine next commands; `NO_COLOR` removes colour without changing
layout or symbols. JSON, output streams, exit codes, gate results and evidence
are unchanged.

**Human labels and links.** `label add`, `link add` and `link remove`
write unboxed receipts on stdout:

```text
✓ Created label · "api"
✓ Linked FID-c2d4e5 · blocks FID-a1b2c3
  inverse: FID-a1b2c3 blocked_by FID-c2d4e5
✓ Removed link FID-c2d4e5 · blocks FID-a1b2c3
  inverse removed: FID-a1b2c3 blocked_by FID-c2d4e5
```

The summary uses the success role and each link endpoint uses the ID role,
including the inverse detail. Label names use the semantic label role in
both receipts and lists; stored colour remains data. `label list` keeps
the sorted names, and `link list` aligns direction, raw relation name and
the other endpoint's complete ID in their existing order. The direction
column is muted. Link reads retain both outgoing and incoming rows as
returned by the existing relation filter; titles remain in JSON only.
Empty lists print muted `○ No labels` or `○ No links`.

Controls are escaped before layout and colour. Long names wrap in full
with two-space continuations, and link rows and details wrap without
cutting an endpoint ID. Width comes from stdout, with section 7's floor
and nonterminal fallback. Lists page when taller than stdout's terminal;
receipts never page. `NO_COLOR` removes colour while preserving layout
and symbols. JSON, exit codes, streams, refusals, evidence and idempotent
retries retain their contracts.

Issues use fixed built-in states for their kind. New issues ignore retired
workflow assignments. Standalone inventory mutations record typed actor
attribution. No execution-chain authority is required for an Issue transition.
`issue transition` refuses every completed-category target for a task or epic and
points at `fid done`; subtasks retain their plain transitions. Cancelling
tasks and epics is a person's decision, with the contract below.

Creating a task with `issue create --sequence <n>` outside an epic, or
under a prioritised epic, refuses before writing with `invalid-argument`
(invalid-input, exit 2, non-retryable). Details name `argument: "sequence"`
and the supplied value as a string. Text and JSON explain the scheduling
rule and suggest dropping `--sequence`; outside an epic they also suggest
adding `--epic <sequential-epic>`. A refusal changes neither journal nor
projection and does not bind the idempotency key.

Creating a task under a sequential epic without `--sequence` refuses before
writing with `missing-sequence` (invalid-input, exit 2, non-retryable). The
subject is null and the exact details are `{"argument":"sequence"}`. The
message names the epic and says it runs in sequence and requires `--sequence`.
Human output suggests `retry with --sequence <n>`, using the same next-free
rule as for an occupied sequence below. An empty epic starts at 1. The
refusal changes neither journal nor projection and does not bind the
idempotency key.

Creating a task with `issue create --epic <epic> --sequence <n>` refuses
an occupied sequence, including one held by a cancelled task, with
`duplicate-entity` (conflict, exit 4, non-retryable). Its message names the
holding task and the next free sequence after the epic's largest occupied
sequence (or the lowest free positive gap if appending would exceed
`issue create`'s public maximum of 2147483647); human output suggests
retrying with that `--sequence`. The issue subject names the holder.
Details use `entity_type: "issue"` and
`identity: {fields: ["parent_id", "sequence"], values: [<epic>, "<n>"]}`.
A refusal changes neither journal nor projection and does not bind the
idempotency key. Retrying a successful create with its original key still
returns that success, even though its sequence is now occupied.

**`fid issue move`** (FID-195870, approved 2026-12-05):

```text
fid issue move <task> --epic <epic> --reason <text> [--sequence <n>] --actor <actor> [--idempotency-key <key>] [--json]
```

Operation `issue.move` appends one `issue.moved` Event to move an open task
between different open epics. Done and cancelled tasks and epics refuse;
subtasks move with their task and cannot move independently. The source
must be an epic. Generic `issue update` keeps `parent_id` immutable.

Human output is `✓ Moved <task> · <old epic> → <new epic> · <actor> · <reason>`.
Both epic IDs, actor attribution and the full reason remain visible; long
reasons wrap with the other issue write receipts.

In a sequential target, `--sequence` selects a positive position. Omitted,
it appends after the largest occupied sequence (or takes 1 in an empty
epic). A taken position refuses and names its holder. Other source positions
stay unchanged, including gaps. In a prioritised target the sequence is
cleared and priority is preserved; an explicit `--sequence` is refused
before writing with the same argument, value and repair as `issue create`.
Subtask parent IDs and blocks links stay unchanged; `next` honours blocks
across epics.

A `human:*` actor may move any task meeting these rules. An `agent:*` must
be named in trusted `[actors] orchestrators`, and its task must have no
person's accept decision, epic-plan acceptance or human creator, no hold
history and no start. Neither epic may have any plan approval, current or
stale. All other agents and every service receive `authority-denied`
(exit 5); the message names the violated rule. Invalid subjects, states,
sequences and reasons receive `invalid-argument` (exit 2). Missing required
flags use the ordinary grammar refusal. Unavailable origin policy uses
`policy-unavailable` (exit 4). A refused move changes no task or links.

JSON success contains `{task_id, from_epic, to_epic, sequence, actor,
reason, replayed}`, with `sequence: null` for a prioritised target, and the
ordinary Event metadata. Text names the task, both epics, actor and reason.
An identical keyed retry returns the original result and Event, even after
the task moves again; changing the keyed request gives `idempotency-conflict`.
Without a key, each call is a new request. A move records the trusted policy
snapshot when the effective digest has changed.

Moving does not accept work. A person's move changes the source
and destination plans and stales their existing approvals. An unaccepted
moved-in task still needs `accept` or the next epic approval. `show`
includes move history with both epics, actor, reason and timestamp; JSON adds `moves` when there are recorded moves.

**`fid next`** (task 1.4a; decisions record, D8's 1.4 details) hands a
worktree its next task. It walks one order and serves the first task
nothing stops:

1. **This worktree's own hold.** A live hold is returned as it is (kind
   `resume`); one worktree never holds two tasks. A lapsed hold on a
   started task means the task was interrupted: it is kept for this
   worktree, and `--claim` takes a new hold that replaces the old one
   (kind `resume`). A lapsed hold on an unstarted task frees the task for
   any worktree, this one included.
2. **Rework in this worktree:** a review round asking for changes returns
   the builder’s kept task as kind `rework`, with a new hold linked to the
   hand-off’s ended hold. It precedes unblocking and new work. The task is
   already `in_progress`; the builder fixes, checks and hands it off again
   without another `start`. Another worktree cannot take it while kept.
3. **Review work:** the primary stream until its gate is satisfied, then
   the separate stream for Assured work. Required profiles come from the
   hand-off's frozen lane, paths and policy, as in done. Routine work without
   required profiles creates no review work. A task returned for rework
   creates none until the next hand-off. If that hand-off retains a CHANGES
   round's fingerprint and a major finding remains open, the review stream
   that asked for changes is due once when the preceding hand-off has a fresh
   builder answer for every open major. An ordinary missing primary review takes
   precedence even when the answers are incomplete. Each answer must follow the
   task's latest CHANGES round in journal order, with text that did not appear
   on an earlier hand-off or in an answer recorded before that round. They close
   no finding. A renewed CHANGES round returns the task and counts towards the
   rework cap.
   If the answers are incomplete, `next` returns the task to its kept builder
   worktree as `rework`, with the usual cap and reservation rules. A claim
   records `task.review-returned` once, naming the hand-off and prior CHANGES
   round and restoring the kept reservation to rework before taking the
   linked hold. The return's aggregate identifies both immutable records;
   its Effects restore only the issue state and the hand-off hold's `rework_at`.
   No review is recorded and no cap charge is added.
4. **Unblocking work:** tasks that another open task waits on, by a
   `blocks` or `blocked_by` link, directly or through its open epic: a task
   that blocks an epic counts only while the epic has open tasks. Until
   task 3.1, all work counts as approved.
5. **The other unstarted tasks**, in `fid status`'s order: an in-progress
   epic's, then a to-do epic's, then those with no open epic; within each,
   sequence, priority (lower first), creation and ID, a missing sequence or
   priority last.

An approved task also returns to its kept builder worktree as `rework` when
its latest hand-off head conflicts with local `origin/<default>`. Eligibility
is the same satisfied review/majors gates as status's approve/merge action,
including the existing V5 person-closure exception. A clean merge is never
served. An unavailable ref or commit is not a conflict: `--explain` describes
why the local comparison is unavailable. Other worktrees cannot take it.
Optional `rework` JSON names `{cause: "default-conflict", default_ref,
default_commit, handoff_id, head, conflicting_paths}`; non-UTF-8 paths also
include base64 `conflicting_path_bytes`. `rework_unavailable`, when present,
explains missing local evidence. The `fid-cli.v2` contract is unchanged.
The builder merges the default branch, checks and hands off again. This
return adds no review round or cap charge. Earlier rounds and approval stay
current exactly while the new hand-off's fingerprint matches. A clean
approved task cannot be taken back to fix an open minor; it needs an answer
or deferral (2.1c).

The order holds every unstarted task and every task with an open hold or kept work; a
started task with neither a hold nor kept work is never handed out. A sequential epic serves one
task at a time, across worktrees. While one of its tasks is held (a live
hold, or a lapsed hold on a started task), it serves no other. Otherwise it
serves its next unfinished task in sequence or, links beating sequence, the
first task in sequence that the next task waits on through links in the
epic (directly or through others) and that nothing blocks. Prioritised
epics, and epics with no scheduling, go by priority. Every other task is
passed over with a typed reason, the first that applies:

| Reason | When |
|---|---|
| `outside-scope` | `--epic` names a different epic, or the task has no epic; takes precedence over other reasons |
| `not-accepted` | an agent created this task and no person has accepted it |
| `held-elsewhere` | another worktree's live build hold or review reservation |
| `built-by-actor` | the claiming actor ever held this task to build it, including ended holds |
| `default-behind-cap-reached` | consecutive clean default-behind updates reached the current trusted merge cap plus person allowances; see LOOP_CONTRACT.md |
| `rework-cap-reached` | changes rounds and CI-failure returns exceed the latest hand-off policy's cap for its recorded lane |
| `interrupted-elsewhere` | another worktree's lapsed or parked started work, or its kept rework |
| `epic-closed` | the task's epic is completed or cancelled |
| `epic-blocked` | the task's epic has a blocker that isn't completed or cancelled |
| `not-next-in-sequence` | its sequential epic serves another task first; `after` names the task the epic holds or serves, or, when it can serve none, its next task |
| `blocked` | a blocker, from either link, that isn't completed or cancelled; `blocked_by` names them |

Reasons are informational, and later tasks add more: a loop never branches
on them, only on `kind`.

- `fid next` reads (operation `next.get`). It refreshes the projection like
  every read and records no Event.
- `fid next --claim --actor <actor> [--model <family/model>]` takes the served task as a hold for
  this worktree (operation `next.claim`), in one `hold.taken` Event under
  the write lock. The Event ends this worktree's earlier hold and any
  lapsed hold on the task. Re-run in the same worktree, it returns the hold
  it already has, with a null `event`; there is no idempotency key. Two
  worktrees asking at once aren't refused: the lock serialises them, and
  the second passes over the first's task as `held-elsewhere`. The
  database backs the lock up with at most one open hold per task and per
  worktree; if that ever refuses, it is a bug, reported as
  `internal-error`.
- `--epic <epic>` scopes every kind of work, including review, resume and
  rework, to that epic's tasks. The usual order, dependencies, sequence,
  holds and rework cap still apply within it. Other tasks stay in the queue
  with `outside-scope` (text: `outside scope`), even when they block scoped
  work. Nothing available in scope returns `none`; unscoped workers keep
  their usual selection. An occupied worktree whose task is outside the
  requested scope returns `none`, retaining its session. An unknown ID is
  `issue-not-found` (exit 3); an existing non-epic is `unsupported-kind`
  (exit 2); an explicit empty value is `invalid-argument` (exit 2).
- `--explain` lists every task with a verdict, eligible tasks first and
  skipped tasks afterward, with or without `--claim`. It preserves the
  planner's relative order within each group and changes only the text;
  selection and JSON's full `queue` retain the planning order.

As of RESET 1.6d, `--model <family>/<model>` is required for an `agent:*`
actor taking work and optional for a `human:*` actor. Both components
match `[a-z0-9][a-z0-9._-]{0,63}`. A person omitting it builds by hand;
old model-less holds retain unknown attribution. The model is immutable
for that hold: a repeated request returning an existing hold keeps its
recorded model, even if the supplied model differs. `--model` without
`--claim`, a missing agent model or a malformed model is `invalid-argument`
(exit 2), before project access. Parser failures name `next.get`; a
missing required agent model names `next.claim`.

A hold records its ID (`HLD-` and 6 hex digits), the task, the worktree
(the SHA-256 of its root path, and the path), the actor and model, `since` and
`expires_at`, an hour later (D8), `last_heartbeat_at` (initially `since`), and,
for a resume or rework return, the hold it replaces. Whether a hold has
lapsed is read from the clock, never stored. `fid next` reads the clock once, just before it
walks the order: after refreshing the projection and, with `--claim`, under
the write lock, so a hold that lapses while it waits for the lock counts as
lapsed. A hold ends when a new hold replaces it, or its
task is completed or cancelled, parked as interrupted, or taken over. A
parked started task keeps its worktree reservation after the hold ends.
`done` arrives in 1.6. A worktree is identified by its root path, so a moved
worktree is another worktree.

The loop-facing subset is declared and versioned in
[LOOP_CONTRACT.md](LOOP_CONTRACT.md). The JSON result, with exit 0 for every kind:

```json
{"kind": "new", "worktree": "/home/mark/projects/fid",
 "hold": {"id": "HLD-4c1e9a", "task_id": "FID-9f13aa", "actor": "agent:claude-builder", "model": "claude/opus-5.5",
          "since": "2026-11-10T09:02:11Z", "expires_at": "2026-11-10T10:02:11Z", "replaces": null},
 "task": <task>,
 "epic": {"id": "FID-e3a1c0", "title": "Operating experience", "summary": null, "progress": {"done": 0, "total": 3}},
 "queue": [<task> + {"reason": "held-elsewhere", "after": null,
                     "working": {"hold_id": "HLD-77b2c0", "worktree": "/home/mark/projects/fid-wt2",
                                 "here": false, "actor": "agent:claude-builder",
                                 "since": "2026-11-10T08:40:12Z", "expires_at": "2026-11-10T09:40:12Z",
                                 "lapsed": false},
                     "epic_blocked_by": []}]}
```

- `kind` is `new`, `resume`, `rework`, `review` or `none`.
  A loop reads `.result.kind`,
  `.result.task.id` and `.result.hold.id`, and on failure the exit code and
  `.error.retryable`.
- `worktree` is this worktree's root path. `task` is the served task in
  `fid status`'s task shape (section 3), or null for `none`. `epic` is the
  served task's epic, `{id, title, summary, progress}`, with its progress
  as `fid status` gives it, or null when the task has no epic and for `none`
  (Mark, 12 November 2026).
- Holds in `hold`, `working` and `kept` JSON include `model` (a string,
  empty for manual or historical unknown attribution).
- `hold` is the hold `--claim` took or kept; it is null for `next.get` and
  for `none`. Its times are UTC, to the second. `event` is the
  `hold.taken` Event, or null when no hold was taken.
- `queue` is always the whole order, served task included, each entry in
  `fid status`'s task shape plus `reason` (null when nothing stops it),
  `after` (the task a sequence waits for, or null) and `working` (the
  task's open hold, or null; `here` says it is this worktree's, `lapsed`
  that it had expired) and `epic_blocked_by` (the open blockers of the
  task's epic, `[]` when there are none). After `--claim`, `working` shows
  the holds as the Event left them. Task 1.4b reuses these fields, `epic`
  included, for READY in `fid status`.
- The served task, its epic and each queue entry include `summary`, the
  current issue summary as a string or null when absent, including in the
  `<task>` shapes above.

Text output is `status`'s box at the terminal's width (floor 53, no upper
cap; default 72 without a known terminal size), headed `fid next` and today's
local date. It never names the kernel's words, `claim` and `--claim`
included, and doesn't page:

```text
╭ fid next ──────────────────────────────────────────────── 2026-11-10 ╮

  ○ FID-9f13aa  [ASSURED]   Harden login rate limiting            to do

  Epic        ◆ FID-e3a1c0  Operating experience              0/3 done
  Priority    P1

  Passed over 1 task ahead of this one
      → fid next --explain
╰──────────────────────────────────────────────────────────────────────╯
```

- The served task's row has its mark, ID, lane, title and state. `Epic` (with
  `N/M done`) and `Priority` follow when the task has them, and `Working`
  (`here, since 09:02, until 10:02`) while this worktree's hold on it is
  live. Times are local `HH:MM`, with the date when it isn't today.
- Without `--claim`, a task handed out after others were passed over adds
  `Passed over N tasks ahead of this one` and `→ fid next --explain`;
  otherwise the next step is `→ fid show <ID>`.
- Rework adds `Rework here: fix the review findings, then check and hand
  off again.` and `→ fid show <ID>`. Kept JSON uses mode `rework` with
  `since` set to the first returning round’s time. Show’s Working row says
  `rework in <worktree> by <actor>, since <time>`; status and the queue
  verdict say `rework in <dir>` (or `rework here`). After taking it,
  `working` describes the new build hold and `kept` is null. Repeating
  `next` now returns `resume` with that same live hold and no new Event.
- A live hold re-run adds `Already yours in this worktree: carry on with
  it`. A resume after a lapse adds `⚠ Interrupted here: work stopped at
  <HH:MM> without a park.` and `Carry on from what's in this worktree.`,
  the time being the lapsed hold's last heartbeat.
- When nothing is ready: `○ Nothing ready here:` and a count for each kind
  of reason, in the order each first appears (`1 blocked`, `1 being worked
  in fid-wt2`, `1 interrupted in fid-wt2`, `2 not next in their epic's
  sequence`, `1 in a blocked epic`, `1 in a closed epic`). A count stays
  whole when it fits a summary row. A count wider than the row wraps at
  spaces, its continuation lines at the summary's four-column indent;
  worktree directory names stay whole, including spaces. A directory name
  longer than the line stands whole past the edge. Then
  `→ fid next --explain`. With no tasks at all,
  `○ Nothing ready here: no tasks to do`.
- `--explain` adds `IN ORDER`, eligible tasks (null `reason`) before
  skipped tasks, preserving the queue order within each group, with each
  verdict (shared with task 1.4b's READY): `next`, `ready`, `blocked by <ID>` (and
  `+N`), `after <ID>`, `working in <dir>`, `interrupted in <dir>`, `epic
  blocked by <ID>` and `epic closed`, `<dir>` being the worktree's
  directory name.
  The served and IN ORDER task rows use status's lane labels and row
  wrapping rule, keeping complete IDs and titles at every width. JSON carries
  the same effective `lane` on `task` when served and on every `queue` entry,
  null when unset.

**Review reservations and the cap (RESET 2.1).** Review JSON adds
`review: {handoff: {id, pr, head, base}, stream, required_profiles}`. Text
names the stream, profiles, hand-off, head, base and PR URL. Without an actor,
next shows the first due review; `--claim` skips a builder with
`built-by-actor` and continues to eligible work. Independence uses build holds
only, through their whole history; a review reservation never makes someone
its builder.

Taking a review writes one `review.claimed` Event. The `hold` result has the
usual session fields with an `RCL-` ID. Review reservations live separately
from build holds, so the builder's hand-off worktree stays kept. There is at
most one open review reservation per task and per reviewer worktree. Repeating
next there returns the same review and session without another Event, ahead
of other reviews. Heartbeat takes its exact ID and actor, renews it for one
hour, and refuses a foreign actor, worktree, ended or lapsed session. A lapsed
review frees the stream; it does not keep interrupted build work. Recording
a round ends that task/stream's reservation in the same Event. Recording
without a reservation remains supported, including a courier recording an
independent review. Append, replay, import and restore validate the same
reservation rules.

The rework cap counts all `CHANGES` rounds, in both streams, and CI-failure
returns across every hand-off. It uses `rework_cap` from the latest hand-off's policy and lane,
including a raised lane. Rework is served at the cap; past it, next skips the
task as `rework-cap-reached`. Cap zero stops the first automatic rework.
The builder worktree gets `none` with `waiting: {kind: "rework-cap", task_id}`;
other worktrees continue. Status adds one `rework-cap` NEEDS YOU item:
`<task> reached its rework cap (<count> rounds asked for changes; cap <cap>)`.
When CI failures contributed, the count says how many returns were CI failures.
Its first next action is `fid rework allow <task> --rounds <n> --actor
human:<name> --reason <text>`, followed by takeover or cancellation. Every
person's allowance adds to the frozen lane cap without resetting the count;
the accepted-work and allowance contract below gives the decision and next's
guidance fields. All reads stay offline.
If local objects cannot establish review freshness, next serves no review
for that task and status shows `review-unavailable` (or the existing
`approval-unavailable` for Assured work), preserving the board.

Refusals; 1.4a adds the operations `next.get` and `next.claim` and no codes
or reasons:

| Case | Operation | Code / exit |
|---|---|---|
| `--actor` without `--claim` | `next.get` | `invalid-argument` / 2, `argument: request` |
| `--claim` without `--actor` | `next.claim` | `invalid-argument` / 2, `argument: --actor` |
| A malformed actor | `next.claim` | `invalid-argument` / 2, `argument: --actor` |
| A `service:*` actor with `--claim` (trust by actor type, ADR-0014) | `next.claim` | `authority-denied` / 5 |
| The write lock still busy after its 30-second wait | `next.claim` | `lock-unavailable` / 4, retryable |
| Outside a repository, at an unsafe ledger location, or with no ledger | either | as every project command (section 1) |

Grammar refusals from the parser, such as an unknown flag or an argument,
name `next.get`. A `service:*` actor's human refusal names the actor alone
(`reason: authority-denied; actor_id=service:ci`); its JSON keeps
`authority-denied`'s details, the operation names included. Journal replay failures keep their codes; anything else
is `internal-error` (exit 7).

**Fixed states, task lanes and start (RESET 1.5a4; Mark, 14 November 2026).**

Tasks have `todo → in_progress → in_review → done`, plus `cancelled`.
A task merged into a pre-approved epic enters `in_epic` from `in_review`
after its verified merge observation. It remains in the `started` category
until landing.
A done task or a closed epic cannot be cancelled. The typed
`transition-not-permitted` refusal names `finished-work-stays-done` and says
that undoing merged work is a new task following the original PR's
`## Rollback` section (Mark, 2026-11-22).
Epics have `todo`, `in_progress`, `done`, `cancelled`; subtasks keep their
existing transitions. Human state labels are “to do”, “in progress”, “in
review”, “in the epic”, “done”, “cancelled”. The retired task states and epic `wrapped`
and `closed` are removed, without data conversion. Workflow authoring and
assignment commands are removed. Creation always uses the fixed default
workflow for the issue kind.

```text
fid issue create --kind task --title <title> [--lane <routine|standard|assured>] --actor <actor> --idempotency-key <key>
fid issue update <task> --lane <routine|standard|assured> --actor <actor> --idempotency-key <key>
fid start --hold <id> --actor <actor> --idempotency-key <key>
```

Lanes apply only to tasks. Creation, issue reads and show's issue JSON carry
`lane` (`null` when unset). A task's show text has `Lane` after `Spec`, with
`Routine`, `Standard`, `Assured`, or `not set`. Create text adds ` · Standard`
(for that lane): `✓ Created FID-c2d4e5 · (task) "Retry a rejected backup
push" · Standard`. A lane-only update reads `✓ Updated FID-c2d4e5 ·
Assured`, followed by `  lane "standard" → "assured"` for that change.
Agents may set or raise a lane, never lower it (`authority-denied`).
A person may lower a todo task's lane as a planning correction. Otherwise
lowering is refused as `transition-not-permitted`, unsatisfied
`lane-lowering-requires-waiver` and names `fid waive` after hand-off.

Start (`task.start`) validates the exact live hold under the write lock:
existence, open/unexpired status, actor, and current worktree. It needs a
task in `todo` with a lane, moves it to `in_progress`, and moves a todo
epic to `in_progress` in the same Event. It requires readable trusted
policy (`policy-unavailable` otherwise), records a changed effective policy
snapshot, requires no clean tree, and neither changes git nor records a
`when_changed` base. The latter is recomputed at checks and hand-off.

Text: `✓ Started FID-9f13aa · Standard`. The stdout receipt uses the
success role, with the task ID in the ID role. It wraps at stdout's
resolved width (floor 53, fallback 72), with two-space continuations and
whole IDs. Controls are escaped before layout and colour. Receipts never
page; pipes and non-empty `NO_COLOR` suppress colour. JSON:

```json
{"contract_version":"fid-cli.v2","ok":true,"operation":"task.start","result":{"task_id":"FID-9f13aa","status":"in_progress","hold_id":"HLD-4c1e9a","lane":"standard"},"event":{"id":"EVT-100001","occurred_at":"2026-11-14T09:00:00Z"}}
```

With a current hold on a task already `in_progress`, start succeeds without
a new start Event: `✓ FID-9f13aa is already started · Standard`, the same
JSON result and `event: null`. A fresh retry key on this harmless repeat is
**left unbound**: while the task remains in progress, reuse returns the
same already-started response; after it moves on, reuse gets the current
state's result. No retry storage or Event is added for this no-op. The key
that recorded the original start still replays that recorded response and
Event. This no-op key rule is the orchestrator's decision under Mark's
delegation for the 1.5a series, 14 November 2026.

A missing lane refuses with `lane-not-set` (precondition, exit 4,
not retryable, subject type `issue` naming the task, exact details
`{task_id}`):

```text
error: FID-c2d4e5 has no lane
reason: lane-not-set; task_id=FID-c2d4e5
next: fid issue update FID-c2d4e5 --lane <routine|standard|assured> --actor <actor>
```

Start from `in_review` is `transition-not-permitted`, unsatisfied
`task-todo`: a changes round returns rework through 1.6f, and 2.1 caps
automatic rework. Generic transitions refuse
task start (`use-start`), hand-off (`use-hand-off`), and moving a started
task back to todo (`task-already-started`). Epics also refuse manual start.
For example:

```text
error: FID-9f13aa starts with fid start
reason: transition-not-permitted; from_state=todo, to_state=in_progress, unsatisfied=use-start
next: fid start --hold <hold> --actor <actor> --idempotency-key <key>
```

Cancellation stays person-only. Task completion belongs to `fid done`
(RESET 1.6i), with `transition-not-permitted`, unsatisfied `use-done`,
for every actor attempting it through `issue transition`. Subtasks retain
their existing behavior; the epic completion guard arrives in 1.6k.

**Hold lifecycle (RESET 1.5a2; Mark, 14 November 2026).**

Heartbeat, park and takeover print stdout receipts in the success role,
with task IDs in the ID role. As with start, they wrap at stdout's resolved
width, indent continuations by two spaces, keep IDs whole and never page.
Pipes and non-empty `NO_COLOR` suppress colour; controls are escaped first.

```text
fid heartbeat --hold <id> --actor <actor>
fid park --hold <id> --actor <actor> --interrupted --reason "<text>" --idempotency-key <k>
fid takeover <task> --actor human:<name> --reason "<why>" [--model <family/model>] [--idempotency-key <k>]
fid issue transition <task|epic> --to cancelled --actor human:<name> --reason "<why>" [--idempotency-key <k>]
```

- Heartbeat (`hold.heartbeat`) takes no retry key. Every accepted heartbeat
  records one Event, renews expiry to an hour after it and records
  `last_heartbeat_at`; `since` stays fixed. The loop sends it every 300
  seconds. Text: `✓ Held FID-9f13aa until 10:05`. JSON result:
  `{task_id, hold_id, last_heartbeat_at, expires_at, heartbeat_interval_seconds: 300}`.
- Heartbeat and park validate the exact hold under the write lock: it must
  exist, be open, be unexpired (at expiry is too late), belong to the given
  actor and belong to this worktree. They never substitute another hold.
- The interrupted form of park (`hold.park`) requires `--interrupted
  --reason`; bare park gives
  `invalid-argument` naming both forms. The waiting form is described below.
  Text for started work: `✓ Parked FID-9f13aa · kept for this worktree`;
  unstarted: `✓ Parked FID-9f13aa · back in the queue`. JSON result:
  `{task_id, hold_id, mode: "interrupted", reason, kept_for_worktree}`.
  It ends the hold; started work resumes first here under a new linked
  hold and is skipped elsewhere as `interrupted-elsewhere`. Unstarted
  work is available to anyone. Its retry key is required; a same-key
  repeat returns the original result and Event, even after resume.
- Takeover (`task.takeover`) accepts an optional `--model` in the same
  form as next; omitted means building by hand. It becomes the new hold
  model, appears in hold reads and participates in the retry digest.
  Takeover is for a person; agents and services get
  `authority-denied`. One atomic Event ends the old hold or releases kept
  work, records the person's decision and takes a new linked hold in the
  person's current worktree. The old hold can be live, lapsed, parked or
  absent. Workflow state is preserved, and git changes stay where they
  are. Text: `✓ Took over FID-9f13aa · it's yours in this worktree`.
  JSON result: `{task_id, hold_id, previous_hold_id, decision_id}`;
  `previous_hold_id` is null with no previous hold. Closed tasks get
  `transition-not-permitted` with `unsatisfied: ["task-open"]`; epics
  and subtasks get `unsupported-kind`.
- A worktree holding or keeping a different task refuses takeover with
  `worktree-busy`: `error: this worktree already has FID-c2d4e5` and
  `reason: worktree-busy; task_id=FID-c2d4e5, worktree=/w/fid`.
  The person already holding this task here gets `already-held`:
  `error: FID-9f13aa is already yours in this worktree` and
  `reason: already-held; hold_id=HLD-7b2e10`. With a retry key, the
  same request returns the recorded response and original Event instead.
- A person's cancellation requires `--reason`, accepts an optional retry
  key and records a decision, ending any hold and releasing any kept
  worktree in the same `issue.transitioned` Event. Agents and services get
  `authority-denied`. Text: `✓ Cancelled FID-9f13aa`. The existing JSON
  result gains `decision_id` (null for other transitions). Subtasks keep
  their existing transitions and retry-key requirements.
- A person's decision is immutable: ID (`PDN-` and six hex digits), kind
  (`takeover` or `cancel` so far), actor, subject type and ID, reason,
  binding ID and time. These two kinds bind to their subject. Replay and
  import refuse decisions from agents or services.
- `working` retains an open hold's record, including a lapse, and gains
  `last_heartbeat_at`. `show`, next queue entries and status wherever it
  has `working` also carry `kept` (null otherwise). With no live hold,
  started work's lapse or interrupted park produces:

  ```json
  {"worktree": "/w/fid-wt2", "here": false, "mode": "interrupted",
   "reason": "Usage limit", "since": "2026-11-14T07:00:00Z",
   "hold_id": "HLD-77b2c0", "actor": "agent:builder"}
  ```

  Reason is null for a lapse. Since is the park time or the last
  heartbeat. An explicitly parked hold has `working: null`. Show's
  Working row reads `⚠ interrupted in <worktree> by <actor>: parked at
  20:00: Usage limit`; next reads `⚠ Interrupted here: parked at 20:00:
  Usage limit.` A lapse keeps `work stopped at 20:00 without a park`,
  now using the last heartbeat. Status and READY use
  `interrupted in <dir>`. Status reads these from its one projection
  snapshot; next and READY share one planner.

**Waiting and answers (RESET 1.5a3; Mark, 14 November 2026).**

```text
fid park --hold <id> --actor <actor> --waiting "<question>" --idempotency-key <k>
fid answer <task> "<text>" --actor <actor> [--idempotency-key <k>]
```

Park requires exactly one of `--interrupted --reason <text>` or
`--waiting <question>`. The waiting form ends the hold and always keeps
its task for its worktree, started or not. It inserts one question with
its own ID (`QST-` and six hex digits), text, asker and time. A task has
at most one open question. Text: `✓ Parked FID-9f13aa · waiting for a
person's answer`. Its `hold.park` JSON result is
`{task_id, hold_id, mode: "waiting", question_id, question, kept_for_worktree: true}`.
The waiting receipt uses park's colour and wrapping rules above. A retry
key is required and a same-key repeat returns its original result.

Answer binds to the task's one open question; there is no `--question`
flag. It takes no hold and changes no workflow state. It records an
`answer` decision (`PDN-` ID) whose subject is the task and whose binding
is the question. A person gives their own answer as `human:<name>`. Since
FID-468230 a listed orchestrator may give a delegated answer as
`agent:<name>`, using the trusted `[actors] orchestrators` on
`origin/<default>`. The decision records the actual actor and, for a
delegated answer, the policy snapshot authorizing that actor. Text:
`✓ Answered FID-9f13aa · it resumes in /w/fid-wt2`.
The receipt goes directly to stdout in the success role, with the task ID
in the ID role. It wraps at stdout's resolved width with two-space
continuations, keeping the full escaped resume worktree path together even
when it contains spaces or exceeds the width. It never pages. Nonterminal
output and nonempty `NO_COLOR` omit colour and retain the same text and layout.
The `task.answer` JSON result has exactly
`{task_id, question_id, decision_id, answer}`. The answer and question
text are nonempty, at most 4096 bytes, like the existing free-text reasons.
A retry key is optional; with one, a repeat replays its original answer
and Event, even after resume or cancellation. Without one, a second answer
is refused as `not-waiting`. An unlisted agent or service gets
`authority-denied`. A same-key retry of a recorded delegated answer
returns its original receipt even if the current policy has revoked the
actor's delegation.

While the question is open, this worktree's next result is kind `none`,
with null `task`, `hold` and `epic`, and a new `waiting` field:

```json
{"kind": "waiting-for-you", "task_id": "FID-9f13aa", "question_id": "QST-100001",
 "question": "Should retries include authentication failures?"}
```

Other worktrees skip the task as `waiting-for-you` and carry on. A
sequential epic keeps waiting for that task too. Next here says:

```text
  ○ Nothing here until you answer FID-9f13aa: Should retries include
    authentication failures?
      → fid show FID-9f13aa
```

After the answer, this worktree resumes the task first (kind `resume`),
under a new hold linked to the parked one. Next's new `answer` field is:

```json
{"question_id": "QST-100001", "question": "Should retries include authentication failures?",
 "text": "Exclude authentication failures.", "decision_id": "PDN-100001", "actor": "human:mark"}
```

It stays on repeated next results, including the live hold returned after
resume, until the next question replaces it. `waiting` and `answer` are
always present and null otherwise. `kept.mode` is `waiting` for a waiting
reservation, with its `question` text; it remains kept after answering
until resumed. The extra `kept.question` is omitted for interruptions.
Text's resume message is `Answer by <actor>: <text>`, then `fid show <task>`.

While waiting, status adds a `waiting-for-you` NEEDS YOU item, subject
`{type: "task", id: <task>}`, with summary `<task> is waiting for you: <question>` and
next action `fid answer <task> "<answer>" --actor human:<name>`. It shows
`waiting for you` in the task's row. After an answer, a started task kept
waiting shows `ready to resume · answered by <actor>` until it resumes or
leaves that state. Status includes an `answer` object in the open task's
JSON row, with the shape above. Show adds a `Question` row for an
open question, or the latest answer with its actor, and a `questions` JSON
array (`[]` with none), in journal order:
`{id, task_id, hold_id, question, asker, asked_at, resolved_at, resolution, answer}`.
Unresolved times, resolution and answer are null. Resolution is `answered`
or `cancelled`; an answer has the shape above. Questions and answers stay
in history. Takeover retains the open question and gives the person a
hold; an authorized actor may answer. Cancellation resolves the question in
the same Event and releases its hold or kept reservation.

For every kept task, including a started task whose hold lapsed, status
checks git's local worktree registration and the worktree's common
directory. It never fetches or releases kept work. Confirmed absence or
replacement adds NEEDS YOU kind `worktree-missing`, subject the task:

```text
  ✗ FID-9f13aa  Harden login rate limiting
    is kept for a worktree that no longer exists: /w/old
      → fid takeover FID-9f13aa --actor human:<name> --reason "<why>"
```

A check that cannot finish (permissions or git errors) adds warning kind
`worktree-unverified`, with `task_id` and `worktree` besides the standard
`kind`, `summary` and `next_action`:

```text
  ⚠ Couldn't check the worktree kept for FID-9f13aa: /w/old
      → look at /w/old, then fid status
```

These warnings follow policy warnings. Waiting and missing worktree items
precede backup NEEDS YOU items, in hold/planner order respectively. Status
reads the question, work and hold state from its one projection snapshot.

**A builder stopped without a park (RESET 3.1c; Mark, 2026-11-29).** A
started task whose open hold has lapsed without a park adds NEEDS YOU kind
`hold-lapsed`, subject `{type: "task", id: <task>}`. Its summary names the
builder's actor, the local lapse time (`YYYY-MM-DD HH:MM`), and the
worktree's directory name. The next action is the person's takeover:

```text
  ✗ FID-9f13aa  Harden login rate limiting
    stopped: agent:sol-builder's hold lapsed at 2026-11-29 14:05
    without a park, in fid-wt2
      → fid takeover FID-9f13aa --actor human:<name> --reason "<why>"
```

It sits with waiting and missing-worktree items, in planner order before
backup items. A confirmed missing worktree gets only `worktree-missing`,
never both. A live hold, an interrupted park, and a lapsed hold on an
unstarted task get no `hold-lapsed` item. The latter remains free for
anyone to take. Status remains read-only and offline; JSON adds this
kind to the existing item shape and keeps contract version `fid-cli.v2`.

**Returning a failed CI check (FID-19e1f9).**

```bash
fid rework ci-failure <task> --handoff <id> --head <sha> --check <name> \
  --run <id> --attempt <n> --url <link> --actor human:<name>
```

The caller observes a completed, failed, policy-required GitHub Actions check
on the open PR's exact hand-off head. The loop can record this with its agent
actor after it confirms the same remote observation twice. fid checks the
current trusted policy and latest hand-off under the journal lock, including
the task state, kept hold, live review claims and recorded merges. It refuses
an unresolved automatic merge request or an epic merge attempt that is pending
or records a merge. A confirmed unmerged epic PR closure permits the return
if the other conditions hold. A hand-off covered by a run must name that
current run and its branch, the approved plan must remain current, and the
current judge must have no HOLD. The writer rechecks these conditions on
retry. The CLI makes no network call.
It accepts the run link, a link to its exact attempt or a job link containing
the run ID in the hand-off's repository. The loop resolves shorter job links
through GitHub's Actions job API. The record contains the caller's actor and
current policy. JSON operation `rework.ci-failure` returns `{task_id, id, returned}`.
The same failure returns its original receipt ID with `returned: false`.
An old hand-off ID, changed head, active review or recorded merge refuses
with `transition-not-permitted`. The CI receipt, state move and kept
reservation change are one Event. `next` serves the task as rework and
includes `ci_failure` on both rework and resume through interruption, until
the next hand-off. The receipt consumes one round of the task's rework cap.

**Accepted work and rework allowances (RESET 2.1b).**

```bash
fid accept <issue>... --actor human:<name> [--reason <text>]
fid rework allow <task> --rounds <n> --actor human:<name> --reason <text>
```

Both accept `--project` and `--json`; operations are `task.accept` and
`task.rework-allow`. Agent and service actors get `authority-denied`. A missing
actor/rounds/reason flag where required, invalid rounds or a closed/unknown
subject gets `invalid-argument`. No new failure code is introduced.

An open agent-created task or subtask is unaccepted until a person accepts it.
There is no date exception, including tasks created before this upgrade.
Human-created work is accepted immediately. `next` skips unaccepted tasks with
`not-accepted`; text says `not accepted`. An existing build or review session
still occupies its worktree while waiting. Unaccepted tasks do not take the
next sequential slot; dependency links still apply. Status adds one NEEDS YOU
item per open unaccepted task/subtask, kind `accept`, subject `{type: "issue",
id}`, summary `<id>, created by agent:<name>, waits for you to accept it`, next
action `fid accept <id> --actor human:<name>` or `fid issue transition <id>
--to cancelled --actor human:<name> --reason <text> --idempotency-key <key>`.
The cancellation suggestion includes the retry key required for subtasks and
accepted by tasks. Acceptance or cancellation clears the item. The
approved-epic discovered-blocker exception and plan acceptance are described
under Epic approval and validations (RESET 3.1a) below.

Acceptance records an immutable person decision of kind `accept`, bound to
the task or subtask and its criteria as they stand at that Event in the
journal. Adding a criterion to an unstarted agent-created issue lapses
its single acceptance. Editing or retiring a criterion will also lapse
acceptance when those operations are available. A current full epic plan
approval covering the criteria satisfies acceptance. A current enabled
pre-approved run also satisfies acceptance for tasks and subtasks in its
signed plan. Otherwise `next`
skips the lapsed task with `not-accepted`, including for a held task, and
`start`, `takeover` and a subtask's transition into started refuse with
`transition-not-permitted`, unsatisfied `task-accepted` (or
`epic-plan-current` when the epic approval is required). Status uses the
same `accept` item, asks for acceptance again and names each changed
criterion by ID and text. The existing hold remains available when the
person accepts again or approves the current epic plan.

Title, summary, label, priority and status changes do not lapse acceptance.
A started task or subtask retains its acceptance even when its
criteria change. Historical acceptances cover the criteria at their
recorded journal position, and historical starts continue to replay.
A new acceptance after a lapse appends a new immutable decision for the
current criteria, retaining earlier decisions. Its optional reason defaults
to `Accepted for work`. Repeating a current acceptance returns its existing
decision without writing. When a task starts with its lapsed single acceptance
covered by a signed epic plan, the approval ID in its first start receipt
remains the acceptance decision for repeat requests. Criteria first changed
after start leave the original acceptance decision in force.
Several IDs run in argument order in separate Events; a later refusal does
not undo earlier acceptances. JSON is `{decisions: [{issue_id, accepted: true,
decision_id, reason?}, ...]}` with no single top-level Event. Text is
`✓ Accepted <issue> · decision <decision>`. Neither command takes a retry key.
Each receipt goes directly to stdout in the success role, with both the
issue and decision IDs in the ID role. It wraps at stdout's resolved width
with two-space continuations, retaining every ID whole. Repeating a current
acceptance prints the existing decision's receipt in the same form without writing.

An allowance applies to an open task, with positive signed 64-bit `rounds`.
Each invocation creates a new `rework-allowance` person decision, bound to the
task, and adds its rounds to the latest hand-off's frozen lane cap. It also
adds those rounds to the current trusted `merge.max_behind_updates` cap on
consecutive clean default-behind updates (default 3). At that separate cap,
`next` waits with `default-behind-cap` and `status` names the count and cap and
offers allowance, takeover or manual merge after checking the PR. Both caps
use the same task-wide allowances; no new command is added. All
`CHANGES` rounds and CI-failure returns across streams and hand-offs count. The effective cap
saturates at MaxInt64, which no representable count exceeds. At or below the
new cap, rework is served again in the reserved builder worktree; other
worktrees cannot take it. The `rework-cap` item clears when no longer capped.
Its first next action offers the allowance command, then takeover/cancellation.
JSON success is `{task_id, decision_id, rounds, reason}` and its Event. Text is
`✓ Allowed <n> more rework rounds for <task> · <reason>`.
The allowance receipt goes directly to stdout in the success role with the
task ID in the ID role. It keeps the exact round count and full escaped
guidance, wrapping at stdout's resolved width with two-space continuations.
Acceptance and allowance receipts never page. Nonterminal output and nonempty
`NO_COLOR` omit colour and retain the same text and layout.

For served work, `next` includes `rework_allowance: {decision_id, rounds,
reason, actor, at}` when any allowance exists, including on resume. The latest
decision in journal order supplies guidance; its rounds is that decision's
increment, not the effective cap. Rework text adds `Guidance: <reason>`.
Acceptance and allowance reads remain offline. Live append, replay, import
and rebuild share the same admission rules for `work.accepted` and
`rework.allowed`: exactly one complete, immutable person decision matching
the Event's actor, command, subject and time.

Finding answers, atomic deferral and canonical PR comments are implemented in
RESET 2.1c, described below. Review list stays offline.

**Hand-off and the worktree during review (RESET 1.5a7; Mark, 14 November 2026).**

```text
fid handoff --hold <id> --actor <actor> --pr <url> --idempotency-key <key> [--run-id <id>]
```

The first four flags are required. The PR must be a GitHub pull request URL,
`https://github.com/<owner>/<repo>/pull/<n>`. An ordinary hand-off records it
locally. Run hand-offs observe the PR's exact target and head with `gh`.
The loop supplies `--run-id` for the run it selected, or an empty value for
ordinary work. The writer checks that selection under its lock and binds it
to the retry request. Hand-off uses recorded checks.
The exact hold must be live, owned by this actor and this worktree, and
its task must be `in_progress`. The higher of the task's lane and its computed floor must have a `checks` key,
and `[review] test_adequacy` must be configured (an empty list is valid).
The worktree must be clean, including untracked files and excluding ignored
files. fid recomputes the committed comparison base with the local
`origin/<default>` ref, without fetching. Every required check must have
its latest finished result, for this task, HEAD's tree and the current
check definition, passing and counting. A commit preserving the tree keeps
the results valid. Each selected counting result's kept Artifacts must still
exist with matching digests. This is a present file check, shared with the
done evaluator; it never changes a check result or writes an availability
observation. Hand-off never executes a check. Historical replay and an
identical hand-off retry never re-read those files.

One `task.handed-off` Event records the immutable hand-off receipt, moves
the task to `in_review`, ends its builder's hold, and keeps the task for its
worktree. The receipt records the PR, head commit, tree, base, lane,
policy snapshot, required names, definition digests, counting result IDs
and time. RESET 2.2b adds `floor: {lane, paths, hard_floor, hard_paths}`
and optional `raised_from` to the receipt. Both floor lanes are nullable;
arrays are empty when no changed paths set a floor. A higher floor raises
the task's lane in the same state update; hand-off never lowers a lane.
The public hand-off success response retains its existing fields.

Show adds the current floor in `result.floor`, null when unavailable, and
keeps the immutable floor on `result.handoff`. When hand-off raised the task,
the Lane row explains it, for example `Assured · floor: internal/policy/a.go
and 2 others · raised from Standard`. Read-only show warns when it cannot
compute the current floor and retains the recorded explanation when known.
Invalid UTF-8 Git names have a readable replacement in the floor's path
strings and a lossless base64 `changed_path_bytes` list in the receipt;
checks, reviews and done use those exact bytes. A same-key retry returns the original result and Event even
after the hold ends; changed request fields cause `idempotency-conflict`.

Text success (with one required check, use `1 check passed`; with none,
use `no checks required`):

```text
✓ Handed FID-9f13aa to review · 2 checks passed · PR #63
```

The stdout receipt uses the success role and the task ID's ID role. It
wraps at stdout's resolved width (floor 53, fallback 72), with two-space
continuations, keeping IDs and the full PR number whole. It never pages.
Pipes and non-empty `NO_COLOR` suppress colour; controls are escaped first.

The `task.handoff` JSON result is:

```json
{"task_id":"FID-9f13aa","status":"in_review","handoff_id":"HOF-100001","pr":"https://github.com/mbell-nzl/fid/pull/63","head":"a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2","base":"9f8e7d6c5b4a9f8e7d6c5b4a9f8e7d6c5b4a9f8e","required_checks":["lint","test"],"result_ids":["CHK-100003","CHK-100004"]}
```

It has the original Event's ID and time in the ordinary success envelope.
All refusals change nothing. Preconditions and hold conflicts exit 4;
invalid flags and PR URLs use `invalid-argument`, exit 2.

| Condition | Code | Details and repair |
|---|---|---|
| Lane's `checks` key absent | `checks-not-configured` | `{lane}`; add checks to `[lanes.<lane>]`, then merge `.fid.toml` and `git fetch` |
| Test paths absent | `test-paths-not-configured` | `{}`; `add [review] test_adequacy, then merge .fid.toml and git fetch` |
| Uncommitted changes | `tree-dirty` | `{worktree}`; commit them before hand-off |
| Required checks without counting passes | `checks-unsatisfied` | `{checks, latest_result_ids}`; `fid check --hold <id> --actor <a> --idempotency-key <key>` |
| A selected counting result's kept Artifact is missing or changed | `kept-artifact-unavailable` | `{artifact_ids}`; restore the kept bytes or repeat the check with a new key |
| Comparison base unavailable | `comparison-unavailable` | `{ref, problem}`, with nullable ref, as for check |
| Task not `in_progress` | `transition-not-permitted` | `{from_state, to_state, unsatisfied}`; start the task first |
| Hold not current | `hold-not-current` | Exact hold checks and repair as above |
| Policy unreadable | `policy-unavailable` | Same policy source details and repair as other work commands |

`test-paths-not-configured` and `tree-dirty` are precondition codes,
not retryable, with the task as their issue subject. For example:

```text
error: FID-9f13aa has uncommitted changes; commit them before hand-off
reason: tree-dirty; worktree=/w/fid-wt2
```

After hand-off, kept work has mode `review`. Until a round asks for
changes, the task is done (1.6), or it is cancelled, this worktree's next
answer is kind `none`, with null hold,
task, epic and answer, and `waiting: {kind: "review", task_id: <id>}`.
The queue retains its usual contents. Other worktrees carry on; a review
reservation elsewhere uses the existing `held-elsewhere` queue reason.
The text's message is:

```text
  ○ Nothing here: FID-9f13aa is in review
      → fid show FID-9f13aa
```

Status labels it `in review`. Missing-worktree NEEDS YOU covers this
reservation too. Cancellation releases it in the same transition Event.
The loop opens a worktree per task (2.5); rework returns to this worktree
as kind `rework` (1.6f).

Show gains a Hand-off row, for example
`10:10 · PR #63 · lint, test passed on a1b2c3d`, after Checks. With no checks
it says `no checks required`. Its JSON always has `handoff`, null before
one, otherwise `{id, pr, head, base, required_checks, result_ids, at}` for
the latest receipt. A new hand-off after rework may name a different PR;
done uses the latest. Rework behavior and its public-command stale-round V8 journey belong to 1.6f.

### Review rounds (RESET 1.6d)

```text
fid review record <task> --input <file|-> --actor <recorder> --idempotency-key <key> [--handoff <id>]
fid review list <task>
```

Both commands accept `--project` and `--json`. Their operations are
`review.record` and `review.list`. The loop passes `--handoff` to bind the
round to its selected hand-off. The writer refuses a changed binding under
its lock, and includes the supplied ID in the retry request. Run reviews
require their own hand-off to belong to the current run with no current
judge HOLD. A direct review of older ordinary evidence remains available
for approval or judgement, while returning work to a builder requires the
current task route. `review record --example` prints an
editable template outside a project; help describes the closed input
schema. For primary and separate rounds, human success is
`✓ Recorded review <round> · <stream> · <verdict>` on stdout, in the success
role with the round in the ID role. Receipts wrap at stdout's resolved width
with two-space continuations, without paging. Nonterminal output and nonempty
`NO_COLOR` omit colour. Judge receipts use the same verb, round ID and roles,
with only the sealed/revealed text described under shadow merge calls below
as the result.

The input is a single UTF-8 JSON object of at most 1 MiB. The complete
encoded Event, including retry and finding copies, must also remain below
the existing journal scanners' 1 MiB line budget; an oversized round refuses
before append and changes nothing. Unknown
or duplicate members, missing required members, wrong types and nulls
outside the nullable location are refused before project access.

| Member | Type and requirement | Meaning |
|---|---|---|
| `reviewer` | Required object | Attribution of the independent reviewer, distinct from the recorder |
| `reviewer.actor` | Required typed work actor | `agent:<id>` or `human:<id>`; never a service |
| `reviewer.model` | Optional string | `<family>/<model>`, as on build holds; omission or an empty value means unknown |
| `reviewer.effort` | Optional short token | The declared reviewer effort |
| `reviewer.session_id` | Required short token | Attributed session identity; an assertion, not authentication |
| `stream` | Required string | `primary`, `separate` for an Assured hand-off, or shadow `judge` |
| `profiles` | Required array of unique short tokens | Every profile this session reviewed; `[]` is possible for Routine work without a test trigger |
| `verdict` | Required string | `APPROVE` or `CHANGES`; shadow `judge` uses MERGE or HOLD |
| `reason` | Required for `judge`, omitted for other streams | Reasons for the shadow merge call |
| `lane_raise` | Optional judge object | A higher `lane` and its nonblank `reason`; recorded without applying it |
| `purpose` | Required nonblank string | What the change sets out to do, as the review read it (jig's "Claim" line; fid's human text never says "claim") |
| `findings` | Required array | `[]` for no findings; the caller supplies no finding IDs |
| `findings[].profile` | Required string | One of the session's profiles |
| `findings[].severity` | Required string | `major`, `minor`, or `nit`; majors block |
| `findings[].summary` | Required nonblank string | The problem found |
| `findings[].location` | Required object or null | A file and positive integer line, or no location |
| `findings[].location.file` | Required nonblank string | The file containing the finding |
| `findings[].location.line` | Required positive integer | Its line number |
| `findings[].evidence` | Required nonblank string | Evidence supporting the finding |
| `findings[].fix` | Required nonblank string | The requested action |
| `dispositions` | Optional array | Earlier findings assessed by this round; omission and `[]` mean none |
| `dispositions[].finding_id` | Required string | An already recorded finding of the same task |
| `dispositions[].disposition` | Required string | `resolved`, `not-applicable`, or `open` |
| `dispositions[].reason` | Required nonblank string | Evidence or reason for this disposition |
| `verification` | Required nonblank string | Commands, results, probes and limitations |
| `provenance` | Optional object | Original prompt, command and raw reviewer output |
| `provenance.prompt`, `.command`, `.output` | Optional strings | Retained unchanged for later comment rendering |

Session, effort and profile tokens match `[A-Za-z0-9][A-Za-z0-9._-]{0,127}`.
These are declared attribution values. A model label alone does not prove
independence. The recorder needs the work action set; agents and humans
may courier someone else's review, including a builder couriering an
independent review. Services get `authority-denied` (exit 5), with the
actor, operation and `review` action in the standard authority details.

Admission examines **every** build hold of the task, including ended,
lapsed and replaced holds. A reviewer who ever held it is refused. There
must be a latest hand-off; the round binds to its recorded base and head
using the local `patch-id-verbatim-per-file-v1` fingerprint, never fetching missing
objects. A run-owned update repair whose head preserves the epic base tree uses
`epic-repair-commits-v1`, the SHA-256 of the algorithm name, epic base, pinned main
commit and reviewed head, each followed by LF. Replay verifies that binding
against the recorded repair, including repairs of a clean automatic merge.
Each primary or separate round must include the required profiles selected from
that hand-off's lane, changed paths and policy snapshot: `code` for Standard and
Assured, plus `test-adequacy` in any lane whose paths match the frozen test
paths. Unsupported changed paths conservatively trigger test adequacy.
Additional profiles are retained but add no gates.

A separate round needs an Assured hand-off and a different session from
every primary round of the task. The same reviewer actor may do both in
different sessions. Reusing a separate session for a later primary is also
refused. `CHANGES` is required exactly when a major is open after recording,
including majors raised by earlier rounds on any fingerprint, after this
round’s dispositions are applied. `resolved` and `not-applicable` close an
earlier finding; `open` or no mention leaves it open.

As of RESET 1.6f, recording `CHANGES` in either stream on an `in_review`
task moves it to `in_progress`, increments its revision, and changes its
own hand-off’s kept review reservation to rework, in the same Event as the
round. It requires that exact kept reservation; a round cannot move another
task or an unstarted or finished task. A `CHANGES` round on a task already
`in_progress` records evidence without moving it or changing any hold,
including when the builder already has the new rework hold. `APPROVE`
never moves state or changes a reservation. Person takeover, cancellation
and missing-worktree NEEDS YOU work for rework as for other kept work.
Review selection and the rework cap are built in 2.1. Posting and discovered
work are built in 2.1c, described below.

For example, this input adapts the actual 1.6b round-one jig-format review
of conflicting merge retries (its second, minor finding is omitted here):

```json
{
  "reviewer": {
    "actor": "agent:independent-reviewer",
    "model": "codex/gpt-6-astra",
    "effort": "xhigh",
    "session_id": "1.6b-review-r1"
  },
  "stream": "primary",
  "profiles": ["code", "test-adequacy"],
  "verdict": "CHANGES",
  "purpose": "Persist confirmed merges and completed CI attempts through replay, export and restore; reject invalid bindings without mutation and preserve local checks.",
  "findings": [{
    "profile": "test-adequacy",
    "severity": "major",
    "summary": "Conflicting merge retries have no regression coverage.",
    "location": {"file": "cmd/fid/merge_records_test.go", "line": 111},
    "evidence": "Disabling the retry conflict guard left the focused writer, archive and V8 tests green; an altered task or PR could return the old observation.",
    "fix": "Retry an existing key with changed task, PR and observation facts. Assert refusal and unchanged journal/projection alongside the identical retry."
  }],
  "verification": "The focused baseline passed, ending with ok github.com/mbell-nzl/fid/cmd/fid 14.338s. The disabled-conflict-guard probe was not caught. The builder's historical red runs and prior coverage/no-identity shard were not independently verified.",
  "provenance": {
    "prompt": "Review RESET 1.6b, lane Assured, with code and test-adequacy profiles.",
    "output": "## Review: CHANGES\nReviewer: Codex (gpt-6-astra), effort xhigh · Profiles: code, test-adequacy · Round 1 · Same-model fallback"
  }
}
```

The example's provenance is an excerpt; callers can retain the complete
original prompt/command/output there. fid stores the complete supplied
narrative and findings, so later rendering need not invent review text.

One `review.round-recorded` Event inserts the immutable round, findings and
any closures and the required rework effects atomically. Dispositions are
retained in the round; terminal dispositions also insert immutable
`finding_closures` rows.
It records a `RND-<six-hex>` ID, task/hand-off IDs, the binding
`{algorithm, fingerprint, base, head}`, recorder and UTC time. Stable finding
IDs append their one-based position to the round ID, such as
`RND-a1b2c3-1`. JSON success is the standard envelope with result `{round}`
and the original Event. Same-key retries return the same result and Event
before consulting current hand-offs or git; changed input, task or recorder
gets `idempotency-conflict` (exit 4) naming the differing public fields.
Corrupt stored responses are refused and never rendered as a review.
Text success is `✓ Recorded review RND-a1b2c3 · primary · CHANGES`.

`task.default-conflict` is the distinct Event-v2 family returning approved
work after a local merge conflict. Its work actor runs `next.claim`, with a
`default-conflict` aggregate and sequence 1, no retry result or repository
payload. Three ordered Effects insert an immutable `default_conflicts`
receipt, move the task to `in_progress` at its next revision, and set its
kept hand-off hold's `rework_at`. Evidence names the default ref/commit,
latest hand-off/head, conflicting paths and the observed fingerprint.
Admission verifies shape and ownership on append, replay and import; only
the live planner tests git. The linked `hold.taken` then uses normal rework.
An interruption between the Events preserves both the reservation and cause.

`review list` returns `{task_id, rounds: [...]}` in journal order and no
Event. Each round contains its complete recorded fields, plus derived
`other_model` and `current` booleans. Each finding adds `open`; a closed
finding also adds `closure: {round_id?, decision_id?, disposition, reason}`,
with exactly one authority ID. Other-model means the reviewer's declared family differs
from every model-bearing build hold of that task; a manual hold adds no
family, and an unknown reviewer never counts as other-model. Two different
models within one family are the same-family case.

A round is current exactly when its algorithm and fingerprint equal the
latest hand-off's; older rounds are never rewritten. A recorded round
covering the latest hand-off's exact base/head provides its already-computed
fingerprint, so imported/restored history is readable without those git
objects. A later hand-off with new endpoints needs a local computation;
missing objects refuse the freshness read. A clean rebase with an equal
fingerprint keeps the earlier round current; edits stale it without closing
its findings. Reads never use the network. Human output uses a rounded box
at stdout's terminal width, with a 53-column floor, no upper cap, and a
72-column fallback for a nonterminal or unknown size. It lists escaped,
wrapped text for stream, reviewer/model/session,
profiles, verdict, other-model, fingerprint, freshness and each finding’s
open/closed state. IDs use the ID role; major severity uses error, minor
warning and nit muted. Round headings show `✓` for `APPROVE` and `⚠` for
`CHANGES`; finding headings show `●` for open and `✓` for closed, retaining
the state words. Closed findings name the round, decision or deferral
response and task, disposition and reason. Answers retain their actor and
text. Structured location paths, including spaces and their line number,
stay whole even when wider than the box; fingerprints and other indivisible
values are never cut. Judge calls keep their existing sealed/revealed text.
An empty list shows muted `○ No reviews recorded` inside the box. Colour
depends on stdout's terminal and nonempty `NO_COLOR` removes colour only.
Human output taller than the terminal pages through the shared pager;
nonterminal and JSON output never page.

Semantic admission and fingerprint failures use `invalid-argument` (exit 2)
with `{argument:"input", value:null,
allowed:["an independent review of the latest hand-off"]}` and a bounded
specific message. Structural input failures name the exact field instead.
The common repository/project, lock and corrupt-journal refusal contracts
still apply. Replay and import validate model/fingerprint forms, exact
hand-off endpoints, hold history, profile/session/verdict rules and retry
bindings, without git or network access. Retired `review.recorded` and its
old tables remain refused.

### Finding closure (RESET 1.6e)

A round may dispose only of an already recorded finding of its own task.
Journal order establishes “later”: caller-supplied times never establish
precedence. A round cannot dispose of its own findings. The existing
reviewer independence rule applies even to ended build holds. The later
round may bind to a newer fingerprint; resolving a finding after a fix is
normal. Duplicate finding IDs, unknown dispositions and blank reasons
refuse. Minors and nits may be disposed too, without affecting the major
gate. A closed finding stays closed: another disposition of it refuses.

For example, a later independent session can submit:

```json
{
  "reviewer": {"actor": "agent:reviewer", "model": "claude/opus-5.5", "session_id": "review-2"},
  "stream": "primary",
  "profiles": ["code", "test-adequacy"],
  "verdict": "APPROVE",
  "purpose": "Persist confirmed merges and CI attempts.",
  "findings": [],
  "dispositions": [
    {"finding_id": "RND-a1b2c3-1", "disposition": "resolved", "reason": "The new retry regression catches the original fault and passes with the fix."}
  ],
  "verification": "Focused regression and required checks passed."
}
```

This passes only when that disposition leaves no major open. A builder’s
answer never closes a major; answers and deferrals are described below. A
previous APPROVE cannot hide a later CHANGES. Raw round verdicts
remain immutable even when a person later closes the last major.
`reviewrecord.OpenMajors` is the shared task-wide reader for the later done
evaluator; it never filters findings by fingerprint or review stream.

```text
fid finding close <finding> --actor human:<name> --reason <text> [--idempotency-key <key>]
```

This accepts `--project` and `--json`, operation `finding.close`. Only a
person may close a finding; agents and services receive `authority-denied`
(exit 5). No terminal is required. The one person’s-decision record has
kind `close-finding`, subject type `task`, subject ID the finding’s task,
and binding ID the finding itself. Existing decision kinds keep their
subject rules. One `finding.closed` Event inserts the decision and closure
atomically. The closure’s disposition is `closed`: the person need not
assert that the defect was fixed. The full encoded Event must remain below
the journal’s 1 MiB line budget, including retry copies.

JSON success contains `{task_id, finding_id, decision_id, disposition,
reason}` and the original Event. Text success is:

```text
✓ Closed RND-a1b2c3-1 · decision PDN-d4e5f6 · Accepted risk
```

The human receipt uses the success role with the finding and decision in
the ID role. It keeps the full escaped reason, wraps at stdout's resolved
width with two-space continuations, and never pages. Nonterminal output and
nonempty `NO_COLOR` omit colour without changing the text or layout.

An identical keyed retry returns the original decision and Event; a changed
finding, actor or reason with that key is `idempotency-conflict` (exit 4).
Corrupt stored retry results refuse. A second close without the original
retry key, an unknown finding or a blank reason is `invalid-argument`
(exit 2), changing nothing. Common repository/project, lock and journal
refusals apply. Both catalogs register the new family; live, replay and
import validate authority, bindings and single closure without git or
network. Migration 31 adds the closure projection and decision kind;
projection cache version 13 rebuilds older caught-up projections.

### Finding responses and delivery (RESET 2.1c)

```text
fid finding answer <finding> --actor <a> --text <why>
fid finding defer <finding> --actor <a> --title <text> [--summary <text>] [--epic <epic>] [--lane <lane>]
fid review post <round>
```

All accept `--project` and `--json`, with operations `finding.answer`,
`finding.defer` and `review.post`. An open finding can be answered by any actor
that held its task to build it, or by a person. Blank answers refuse. An answer
never closes a finding, including a minor or nit. Review list exposes each
finding’s `responses` in journal order, and text names the answer’s actor and
reasoning. Its JSON also lists `answers_after_changes` for open majors when
there are answers recorded after the task's latest CHANGES round in journal
order, using the answer IDs. Served review work includes earlier
`review.findings`, with closure state and responses, for the next reviewer.

Deferral is for minor/nit findings, with the same actor rule. It creates a
`todo` task, inheriting the reviewed task’s epic unless overridden. The parent
must be an epic. Lane defaults to Standard; a requested Assured lane stays
higher, and a known finding location raises it to the frozen hand-off policy’s
path floor. Routine and unknown lanes refuse. The later check/hand-off computes
its normal floor from actual changed paths. The acceptance criterion includes
finding ID, summary, evidence and requested fix. One Event includes the task,
criterion, `discovered_from` link and inverse, source revision bump and response.
An optional `--summary` sets the discovered task's issue summary, subject
to the issue summary rules above under Issue tracker. The Event includes the
trimmed summary in both the new task's row and the response. Omitting the flag
leaves the summary field absent in both stored records.
In a sequential epic it appends after the highest existing task sequence;
other scheduling leaves sequence unset. Admission checks that allocation too.
The Event actor supplies the new task’s creator: an agent’s discovery waits for
`fid accept`, as ordinary agent-created work does. A deferral’s derived closure
has disposition `deferred`, `response_id` and `deferred_task_id`, and it prevents
later answers or closures. The reviewed task’s state is unchanged.

Both mutations return `{response}` and the Event. A response has `id` (`FRS-`),
`finding_id`, `task_id`, latest `handoff_id`, `actor`, `text`, `at`, and optional
`deferred_task: {id, title, epic_id, lane, summary?}`. Answers retain supplied text;
deferrals retain the generated criterion. Text success is `✓ Answered <finding>
· <text>` or `✓ Deferred <finding> → <task> · "<title>"`. Both use the success
role, with finding and discovered-task IDs in the ID role, on stdout without
paging. Full escaped answers and quoted titles wrap at stdout's resolved
width with two-space continuations; IDs stay whole. Nonterminal output and
nonempty `NO_COLOR` omit colour. These commands have no
request retry key. Unknown/closed findings, invalid actors, blank text/titles,
invalid parent/lane and major deferrals use `invalid-argument` (exit 2), changing
nothing. Their error details name argument `finding`, with allowed input
`an open finding and a builder or person`. Invalid summaries also use
`invalid-argument`, naming the violated summary rule and recording nothing.
Common repository, journal and lock refusals apply.

After recording, fid attempts a comment rendered from its immutable round or
response. Round comments follow jig’s review layout: verdict, reviewer actor,
model/effort/session, stream, profiles, round, lane, purpose, every finding’s
severity and action, location, evidence and requested fix, earlier dispositions
and verification. Answer/deferral comments name the finding, actor, reasoning
and discovered task where applicable. No separately supplied comment body is
accepted. The latest hand-off at **recording** fixes the destination PR so an
interrupted delivery cannot be redirected by a later hand-off.

`review.posted` retains the comment URL, rendering version and canonical
body digest. New posts use version 2: bold labels and code spans for identifiers,
the lane and finding locations; reviewer-written Markdown passes through.
Version 1 remains byte-for-byte available to verify old receipts. Admission uses
the receipt's recorded version and refuses unknown versions. Schema 42 permits
versions 1 and 2; schema 41 permits only version 1. Posting is
serialized per round using a separate OS file lock in
`<git common directory>/fid-operations/`, beside the ledger. It is shared
across worktrees and released on process exit.
The file stays in place to keep one lock inode. No journal write lock is held
while listing comments or posting to GitHub. After each post, a short journal
lock refreshes the projection, checks again for an existing receipt and
records one only when absent. Two overlapping deliveries of the same round
therefore post each item once. A stable record/digest HTML marker lets fid
recover a comment after a lost local receipt: it reads bounded, paginated PR
comments before calling `gh pr comment`. An edited matching marker refuses a
second post. Reconciliation checks both supported canonical renderings; a
recovered comment retains its original render version, digest and URL in the
receipt. A receipt makes subsequent retries entirely local. `review post`
retries a round plus all responses to its findings, returning `{posted: [ids],
pending: [ids]}` without a single Event in the response (each successful post
has its own receipt Event). Human text prints `✓ Posted <id>` for each posted
ID in the success role, or `⚠ Pending PR comment for <id>` in the warning
role followed by an indented `→ fid review post <round>` retry command.
Pending responses name their containing round in that command. IDs use the
ID role. An empty result prints a muted `○ No pending PR comments for <round>`
line, including when a judge round is still sealed; no judge payload is shown.
Already receipted IDs remain in `posted` on a retry and keep their posted
receipts without another network call. All delivery receipts stay on stdout,
wrap at its resolved width, keep IDs and command arguments whole, and never
page. Nonterminal output and nonempty `NO_COLOR` omit colour. An unknown
round is `invalid-argument`, with argument `round` and allowed input
`a recorded review round`; transport failures return pending IDs.
If committing a receipt fails, delivery stops with that record and the remaining
records pending. The next retry refreshes the projection before posting further
receipts, recovering a receipt appended before its projection failed.

Failed delivery never rolls back a canonical recording or blocks `done`.
Status derives `review-post-pending` warnings. JSON keeps one item per round,
naming the round, its pending record IDs and `fid review post <round>`. Text
groups them into one warning with the number of affected rounds and the retry
command for the oldest round in journal recording order. Pending responses
count toward their round even when the round's own comment has been posted.
These are warnings, never NEEDS YOU.
Status/show/next/review-list use no network. Live append, replay and import
validate response authority, single closure, exact deferral rows, creator
attribution and receipts against the same canonical evidence. New records and
receipts survive export, rebuild and restore.

### Retained Artifact verification (RESET 1.5c2)

```text
fid artifact verify --input <path|-> --actor <actor> --idempotency-key <key>
```

Input is exactly `{"artifact_id":"ART-..."}`. Help describes this field;
`--example` prints an editable JSON object outside a project. Structural
errors identify the input field before workspace access. The typed actor
is `agent:<id>` or `human:<id>`; malformed actors give `invalid-argument`
(exit 2), and `service:<id>` gives `authority-denied` (exit 5), with the
existing actor-type authority details for `artifact.verify`.

Verification reads the retained file from the content-addressed Artifact
store populated by lean checks. Success text is an unboxed stdout receipt:

```text
✓ Verified <id> · availability: available
⚠ Verified <id> · availability: missing
```

An available Artifact uses the success role; a missing one uses the warning
role and still exits 0. The ID uses the ID role in both. These receipts
follow the recovery receipts' width, wrapping, escaping and `NO_COLOR` rules
above, keep the full ID and never page. An unchanged observation or keyed
retry has the same human form.

The JSON operation is `artifact.verify`, with result
`{artifact, changed, idempotency_key, replayed}` and the recorded Event.
`artifact` has exactly nine fields: `id`, `digest`, `media_type`,
`size_bytes`, `retention_class`, `availability`, `location_policy`,
`created_at`, `expires_at` (nullable). It emits
`artifact.availability-observed`, even when availability is unchanged.
A same-key retry replays the original metadata and Event without another
observation or write; changed public fields produce `idempotency-conflict`.

An unknown Artifact keeps its existing `invalid-argument` failure (exit 2),
null subject and details `{argument:"input", value:null,
allowed:["an existing Artifact ID"]}`. The message names the missing Artifact.
Availability updates never rewrite immutable check results or emit kernel
readiness records.


### `fid waive`

```text
fid waive <task> --lane <routine|standard> --reason <text> --actor human:<id> [--idempotency-key <key>] [--json]
```

The operation is `task.waive`; it accepts `--project`. As with approve, both
standard input and standard error must be terminals, including on retries;
stdout may be redirected for JSON. Agent and service actors receive
`authority-denied`. A reason is required. The task must be in review with a
latest hand-off. The target lane must be strictly below that hand-off's lane
and never below its hard floor. `waiver-not-in-review`,
`waiver-handoff-required`, `waiver-not-lower` and `waiver-hard-floor` are
non-retryable precondition refusals with a `paths` array (the hard-floor paths
when applicable, otherwise empty). Other input and terminal refusals use
`invalid-argument`, as approve does.

The confirmation on stderr shows the task, hand-off lane, floor and setting
paths, hard floor and setting paths, and new lane in a rounded box. It wraps
to stderr's terminal width (floor 53, fallback 72), keeps structured paths
whole, escapes controls and never pages. Lanes use their human titles.
The typed-ID prompt follows the bottom border. Only typing the exact task
ID followed by Enter confirms. Preview and confirmation hold no write lock.
After confirmation, fid locks, refreshes and rebuilds the preview, including
its hand-off and frozen floor. Changed evidence refuses with
`waiver preview changed; retry`, with no decision or retry result recorded.
An unchanged preview succeeds. EOF or another answer prints the muted
`○ Waiver cancelled; nothing recorded` on stderr and exits 0 without writing
a decision or retry result. The immutable `task.waived` Event
records a `person_decisions` entry of kind `waive`. Its `binding_json` contains
`lane`, `algorithm`, `fingerprint`, `handoff_id`, `base` and `head`;
`binding_id` is the fingerprint. Admission verifies state, reason, person,
lower lane, hard floor, latest hand-off endpoints and decision attribution
on live append, replay and import, with no git or terminal needed on replay.

The latest decision matching the latest hand-off's algorithm and fingerprint
sets done's effective lane. Unchanged re-hand-offs retain it; an edit makes it
stale. It changes required checks and review profiles and the Assured gates
(separate review, approval, rollback). Other gates, including open majors,
merge and CI, still apply. Neither task lane nor hand-off changes. Review
scheduling and admission use the same waived profiles. The JSON success
contains `decision` and `occurred_at`, with the usual Event metadata. Text
says `✓ Waived <task> · decision <decision>` in the success role, with IDs
in the ID role, using stdout's own terminal settings. Nonterminal output and
nonempty `NO_COLOR` keep the layout and symbols without ANSI. Receipts never
page. An identical retry returns the original response and Event without prompting or needing git objects; a
changed task, actor, reason or target lane conflicts in the project-scoped
`task.waive` idempotency scope.

### Shadow merge judge and person hold (RESET 2.5b)

The `fid-cli.v2` [loop contract](LOOP_CONTRACT.md#shadow-merge-judge-reset-25b)
declares `next` kind `judge`, served after required reviews, once per
hand-off, to an actor who neither built nor reviewed the task. The ordinary
`review` work object carries stream `judge`, required profile `merge`, and
the hand-off's PR/base/head. Reservations use the review heartbeat lifecycle.

`fid review record` additionally accepts stream `judge`, profiles `["merge"]`,
verdict MERGE or HOLD and required `reason`, with the usual reviewer,
purpose, verification and empty findings. Optional `lane_raise` contains
`lane` and `reason` and must recommend a higher lane. No findings or
dispositions are allowed. Shadow calls never change review requirements,
rework, its cap or the task lane. The call remains optional.

`fid hold <task> --actor human:<name> --reason <why> [--idempotency-key <key>]`
records HOLD on a task in review, without a terminal prompt or task state
change. Person authority and a nonblank reason are required. An identical
keyed retry returns the original call; changed input conflicts. Its operation
is `task.hold` and its response contains `decision_id`, `task_id`, `handoff_id`,
`actor`, `reason`, `at`, `verdict: HOLD`. `status` shows it as held with the
person's reason. A later approval or merge remains allowed.
Its human receipt is `✓ Held <task> · <reason>` on stdout, directly without
paging, in the success role with the task ID in the ID role. It retains the
full escaped reason, wrapping at stdout's resolved width with two-space
continuations. Nonterminal output and nonempty `NO_COLOR` omit colour and
retain the same text and layout. An identical keyed retry prints the same
receipt without another decision.

Approval records MERGE. New merge observations supply no person call.
Historical calls derived from observed merges are retained on replay. The first call per hand-off in journal order is used
for comparison. Before it exists, `show`, `review list`, `status`, loop
context, `review record` output and PR delivery keep the judge payload
sealed. Reads say only that the judge call was recorded and sealed; raw SQL,
journal and archives remain raw. After the person's call, those surfaces
reveal both calls and `agrees`, and fid posts the judge round through its
existing delivery receipts. Rebuild, replay and export/import derive the
same result. A new hand-off can earn another judge round.
Human `review record` prints `✓ Recorded review <round> · Judge call recorded
and sealed` before the person's call. After reveal, the result retains the
judge verdict and reason, the person's call and reason, agreement and any
shadow lane recommendation. It uses the same success/ID roles, control
escaping, width and no-paging rules as ordinary review receipts.

### Approval (RESET 1.6g)

```text
fid approve <task> --actor human:<name> --reason <text> [--idempotency-key <key>] [--json]
```

The operation is `task.approve`. It accepts `--project`. Only a person may
approve: agent and service actors receive `authority-denied`, regardless of
their terminal. The reason must contain non-whitespace text. Both standard
input and standard error must be terminals, including with `--json` and on a
keyed retry. A piped human invocation is refused. Standard output may be a
pipe: the prompt is on standard error and the success result is on standard
output, so the prompt never mixes with JSON.

The subject must be a task in `in_review`, with a latest hand-off. fid
computes `patch-id-verbatim-per-file-v1` from that receipt's recorded base
and head using local objects, never fetching. Missing objects refuse with
a repair to restore those objects locally and retry. It does not bind to
the current checkout, a new merge-base, the head SHA or the hand-off ID.

Before asking, the prompt shows the task and lane at hand-off, the full
base..head diffstat with pinned rendering, each required check's recorded
counting result and ID, each review stream's latest round with its verdict,
reviewer, model and current/stale state, every open major (including stale
rounds' findings), and earlier approvals with their freshness and reasons.
Missing streams are explicit. Assured work shows both primary and separate
streams. `no other-model review` appears when no current review's known
model family differs from every model that built the task. A historical
agent build with an unknown model cannot establish that difference; a
person without a model built by hand.

The evidence preview is a rounded box with uppercase section headings,
explicit muted empty results, human lane titles and a warning role for
`no other-model review`. It wraps to stderr's terminal width (floor 53,
fallback 72), preserving whole IDs, fingerprints, endpoint hashes and
structured paths, and escapes controls before layout and colour. Hand-off
base and head appear on separate labelled rows. Earlier approval times use
the display clock's local `HH:MM` today or `YYYY-MM-DD HH:MM` on other days.
The preview never pages; the typed-ID prompt follows the bottom border.
Stderr's own terminal controls colour; nonterminal output and nonempty
`NO_COLOR` keep the frame and symbols without ANSI.

The person types the exact task ID, followed by Enter. A different line or
end of input cancels with exit 0, the muted
`○ Approval cancelled; nothing recorded` on standard error,
no result and no Event. There is no `--yes` flag. Missing reviews and open
majors do not prevent approval; `done` will enforce its gates separately.
The preview and typed confirmation take place without the journal write lock.
After confirmation, fid takes the lock, refreshes the projection and rebuilds
the preview. If any displayed evidence has changed, it refuses with
`approval preview changed; retry`, recording no decision or retry result.
A task that ceased to be eligible likewise refuses with a retry message.
An unchanged preview is appended under the lock.

The success result contains `decision` and `occurred_at`. The decision has
`decision_id`, `task_id`, `actor`, `reason`, `at` and a `binding` with
`algorithm`, `fingerprint`, `handoff_id`, `base`, and `head`. The ordinary
success envelope names the approval Event and its time. Text says
`✓ Approved <task> · decision <id>` in the success role, with IDs in the ID
role, using stdout's own terminal settings. Receipts never page.

Approval is an immutable person's decision of kind `approve`, subject the
task. Its binding ID is the fingerprint; its structured binding retains the
algorithm and explanatory hand-off endpoints. Replay/import validate actor,
reason, task state at that journal position, fingerprint form and the latest
hand-off's task/base/head without git or a terminal. The same admission runs
before live append. Other person's-decision kinds keep their binding rules.
The full Event must fit below the journal's existing 1 MiB line budget.

A decision is current when its algorithm and fingerprint match the latest
hand-off's change, even after a clean rebase with new endpoints; otherwise
it is stale. `approvalrecord.Current` supplies the shared current/stale/missing
reader for done, status and show. Any matching immutable approval is evidence
of the current change; a new decision after edits preserves the old one.
The prompt always shows the full diffstat when a new decision is requested.
Status and show present that state as described in section 3 (RESET 2.3).

An optional retry key covers actor, task and reason in the project's
`task.approve` scope. An identical retry returns the original decision,
Event and time without re-prompting, recomputing git evidence or requiring
the task still to be in review. It still requires a person on terminals.
Changed inputs under the same key receive `idempotency-conflict`; a new
approval after an edit needs a fresh key. Semantic, fingerprint and terminal
refusals use `invalid-argument` (exit 2) and change nothing. Existing project,
lock and journal refusal envelopes still apply.


### Epic approval and validations (RESET 3.1a)

```text
fid epic validation add <epic> --claim <text> --verifier <verifier> [--recipe <path>] [--after-landing <reason>] --actor <actor> --idempotency-key <key>
fid epic validation update <epic> <id> --claim <text> --verifier <verifier> [--recipe <path>] [--after-landing <reason>] --actor <actor> --idempotency-key <key>
fid epic validation remove <epic> <id> --actor <actor> --idempotency-key <key>
fid epic approve <epic> --actor human:<name> --reason <why> [--idempotency-key <key>]
fid epic validation verify <epic> --actor <actor> --idempotency-key <key>
fid epic validation pass <epic> <id> --actor human:<name> --reason <why> [--idempotency-key <key>]
```

All accept `--project` and `--json`; operations follow the dotted command
names. Validations belong only to epics. Tasks and subtasks retain acceptance
criteria. Validation IDs are epic-local `V1`, `V2`, and so on, monotonically
allocated and never reused after removal. Claims must be nonblank. Verifiers
are `check:<name>`, `review:<profile>`, or `human`. Check names come only from
the effective default-branch policy, never working-tree or index changes.
Known built-in review profiles are `code`, `test-adequacy` and `merge`;
additional profiles become known when recorded in a review. Human validations
require a project-relative recipe path, trimmed and cleaned, without escaping
the project. A recipe may be written in a later PR. An eleventh active
validation adds a warning recommending an epic split and still succeeds.
Agents and people may maintain the list; services cannot.
Each validation is due before landing by default. `--after-landing <reason>`
records why it must wait until the epic's work reaches the default branch.
The reason must be nonblank. Updating a validation replaces its timing and
reason along with the other fields, so omitting the flag makes it due before
landing. The optional JSON field `after_landing` contains the reason when a
validation is due later. Its absence means before landing, including in
historical records.

Epic approval is person-only. Both input and error streams must be terminals,
including keyed retries. The preview lists tasks and subtasks, states, their planned lanes, criteria,
sequence, scheduling priorities, declared blocking links, the epic scheduling
and blockers, validations and verifiers, recipes, and every agent-created issue
that approval will accept. A DOCUMENTS section lists the locally known
default-branch commit and every linked brief and human recipe by owning issue
or validation, path and SHA-256 digest of its exact committed bytes, or
`missing` if absent. The preview names changed fields by issue and validation
ID since the last approval. Human output puts the preview in a rounded
`fid epic approve` box on stderr, with PLAN and VALIDATIONS sections. The
PLAN lists every task and subtask, including cancelled ones. Task rows use
the same layout as an epic's `TASKS` in `fid show`: a state mark, the full
ID, the lane as `[routine]`, `[standard]`, `[ASSURED]` or `[no lane]`,
the whole title wrapped under itself, and the human-readable state flush
right. The preview shows the planned lane covered by approval, before any automatic
raise at hand-off. Subtasks
use reference rows without a lane. As in `show`, the state moves beneath
the title if fewer than ten title columns would remain. Each issue that
approval will accept, including those needing renewed single acceptance, has a
`will accept` line beneath its title. Validation rows retain every claim,
verifier, recipe, timing and reason for later work.
`fid show <epic>` also displays the timing and reason. The epic report includes
the reason in the active validation and its revision history. Empty sections say
`○ No tasks` and `○ No validations`. The preview uses stderr's width and
colour settings, wraps prose while keeping IDs and recipe paths whole, and
never pages. The `Type <epic> to approve:` prompt follows the bottom border.
The person types the exact epic ID. A different
line or EOF cancels with exit 0, no success envelope and no Event. There is
no `--yes`. Cancellation prints muted `○ Epic approval cancelled; nothing
recorded` on stderr. The journal write lock is taken only after confirmation. Under
that lock fid refreshes and compares the complete preview, including the document
versions from the default branch. A changed plan refuses with a retry message and
no approval or acceptance. A keyed identical retry returns the original
decision and Event without prompting again.

Human write receipts use verbs and include the validation's ID and claim:

```text
✓ Approved epic FID-123456
✓ Added validation FID-123456 · V1 · The fixture produces a receipt
✓ Updated validation FID-123456 · V1 · The fixture keeps every receipt
✓ Removed validation FID-123456 · V1 · The fixture keeps every receipt
✓ Passed validation FID-123456 · V2 · A person reviewed the fixture
```

Receipts stay unboxed on stdout, use its width and semantic success/ID roles,
and wrap long claims without cutting them. Soft-cap warnings follow in the
warning role. Generic human refusal advice names epic approval or validation
requirements; canonical JSON details, exit codes and streams are unchanged.

One immutable `approve-epic` person decision binds to the plan snapshot and
its digest. It includes the epic's scheduling and declared blockers, every
task and subtask (including closed ones), their placement, planned lanes,
sequence, priority where sequence does not determine order, acceptance
criteria (IDs, ordinals and text), declared blocking links, and the validation
list's IDs, claims, verifiers, recipe paths, timing, reasons for later work
and generation. Changing a validation's timing or reason lapses the approval
and its existing pass. Historical approvals and passes retain their recorded
encoding and currency. The snapshot also
binds the epic's and every task and subtask's linked brief and each human
validation's recipe. It records their owning IDs, paths, a digest or missing
state for each and the default-branch commit from which they were read. The
commit is omitted when there are no linked files. Reads use local Git objects
only. A missing file can be approved. An unreadable object or non-regular entry
prevents approval. Approval accepts all then-unaccepted agent-created tasks
and subtasks in the same Event.
The empty plan may be approved.

An addition, removal or edit to bound plan fields makes approval stale.
Any later validation change also increases its generation, including a
change later reversed. Status reports the changed fields by task or subtask,
even when no task remains to start. The next approval preview shows that
list and the current plan. Status withholds the close action while a plan
needs re-approval. Progress (including closing a task or blocker,
holds, reviews, usage and automatic raises of lane at hand-off), titles,
summaries and labels do not affect the plan binding. Open epics approved
under the older validation-only rule require a new approval before another
task starts or the epic closes. Their earlier decisions remain in history.
Historical closes replay using the approval rule they relied on.
A current full plan approval also covers individually accepted tasks whose
criteria changed since their single acceptance. It can serve those tasks
under the approved plan without a separate acceptance decision when the
approval's signed snapshot includes the issue and its current criteria.
Changing a linked file's bytes, adding a missing file, removing a file or
editing a document link lapses an
open epic's approval and names the path in status and the next preview.
An unrelated default-branch commit whose linked file versions are identical
leaves approval current. Working-tree or index edits do not affect currency.
Unavailable committed document evidence leaves an open approval stale with a
reason. Older full-plan approvals remain in the record. An open one with linked
files needs approval of their versions before starting another task or closing.
Replay checks the recorded links and digest structure against the ledger
without accessing Git. Closed epics retain their recorded approval evidence.

`next` skips an epic's unstarted tasks with `epic-not-approved` while approval
is missing or stale. No served task means `kind: none` and `waiting: null`.
A kept hold or review reservation still occupies its worktree. Under the
write lock, `start` requires current approval of the task's parent epic
before moving a todo task and refuses missing or stale approval with
`transition-not-permitted`, unsatisfied `epic-plan-current`. Started resume,
rework, review and judge work continues. The first start receipt of a task under a
full-plan approval records `approved_brief`, the approval ID, source commit
and its linked brief's path and digest or missing state. An absent brief is
recorded with no path. This binding is exposed in `fid show <task> --json`
and remains the same through resume, rework, review and later epic approvals,
even if the task's spec path is edited. An old start receipt without the binding
continues to replay. Tasks without epics use the single-acceptance rule above.

An agent-created task or subtask filed in the epic under its current plan
approval receives a discovered-blocker exception when it first blocks
an open task in the same epic under that approval. The filing Event
records which approval the new issue follows. The link Event records the
exception in the derived projection with the blocker plan and exact target.
An older task moved into the epic does not qualify. The recorded addition and
link do not lapse the approval. A discovered blocker can refer to a brief
already covered by the approval. A newly linked unapproved file needs approval.
The exception records the blocker's brief link and a later edit to it lapses
that approval. Closing either task leaves the exception intact. Later changes to the blocker's criteria or other bound fields lapse
the approval, as do changes to tasks already in the approved plan.
Re-linking the blocker cannot replace the exception's recorded plan.
An unstarted blocker can use the acceptance exception only while the epic's
approval is current. If its single acceptance has lapsed, the blocker needs
a new individual acceptance or an epic approval whose signed snapshot includes
its current criteria. Started work continues after approval lapses.
For historical validation-only approvals, replay records a started
blocker's eligibility when it first blocks an open task in the same epic,
including a link added after start or a move bringing the tasks together.
Its continuation survives subsequent moves, link removal and re-approval.
The exception affects subtasks' acceptance only: `next`, `start` and `check`
remain task-only, subtasks get no lane and are never served (Mark's answer
`PDN-8fdd14`).

Verification requires a work actor (`agent:*` or `human:*`); `service:*`
actors have no permissions, as ADR-0014 requires (Mark's answer `PDN-112703`).
Verification refuses open tasks and resolves the locally known default-branch
commit without fetching. It checks that this commit contains every completed
task's recorded merge. A validation due after landing requires the epic's
work to have landed. For an ordinary epic, this additionally requires at least
one recorded completed-task merge. A person pass has the same requirement for
a later validation, including no open tasks and proof of merge ancestry.
Replay checks the recorded completion state and merge identities, with Git
ancestry established by the owning command. Verification creates a clean
detached checkout, executes each
`check:` definition with the check executor's timeout, environment, output
capture and Artifact retention, records both passing and failing outcomes,
and removes the checkout, including after a failed or cancelled check. The
checkout is a local shared clone with its own `.git` directory, so Go VCS
stamping observes the verified commit even when a stray `.git` directory
exists above the temporary directory. It borrows local git objects without
fetching and acquires check slots against the caller's shared ledger.
It never modifies the caller's tree or index.
Checks need not appear in a lane. An identical keyed retry returns stored
results without executing again. The reply is the batch result: `epic_id`
and `checks[]`, each with `id`, `validation_id`, `generation`, `commit`,
`merges`, `actor`, `at`, `outcome`, definition and execution evidence. A
completed batch exits 0 even if individual checks failed; callers inspect
every outcome. Human output says `✓ Recorded verification <epic>` to describe
the successful recording, then shows each validation's ID, `passed` or
`failed` outcome, complete commit and claim with the corresponding `✓` or
`✗` role. A batch with no check validations says `○ No check validations`.
Pass and verification receipts use the recorded validation revision's claim,
including on keyed retries after an edit or removal. Admission/execution
errors use failure envelopes.

A person's pass is only for `review:` and `human` validations. Both standard
input and standard error must be terminals, including keyed retries. The
reason must be nonblank and contain no unfilled placeholder. A placeholder is
text enclosed in angle brackets with a letter immediately after `<`, such as
`<seconds>`. Ordinary text such as `5 < 10 seconds` and `<5 s` is accepted.
The refusal names the placeholder and records nothing. Existing records
replay unchanged. `verify` still runs named checks without a terminal. A pass
records one person decision and validation result, with the local default-branch
commit and completed-task merges. A human recipe must be a regular file in
that commit. Its exact-byte SHA-256 digest is recorded in the pass and person
decision. A changed or removed recipe on the locally known default branch
makes the earlier pass stale, even when its validation revision is unchanged.
For an older pass without a recorded digest, fid uses its recorded commit to compare
the old recipe if that object is available and otherwise requires a new pass.
Historical closed evidence replays without Git. Review evidence lists the
epic's recorded rounds containing that profile. A pass is current only for the same validation revision while
its commit contains every completed-task merge. Editing the validation, or
recording a merge outside that commit, makes the pass stale. A completion
recorded later does not stale a pass whose commit already contains its merge. A failed verification replaces earlier
passing evidence for that validation revision.

`fid done <epic>` retains its open-task and person checks and refuses with
`done-epic-evidence-required` (exit 4) if approval is missing/stale or any
validation is missing, stale or failed. Its message and `record_ids` list
every unmet validation with verifier and state, plus the approval state when
needed. New closes use `epic.validated-close`; historical `epic.closed`
records retain their original admission for replay compatibility. The closing
decision records the approval, result IDs and completed-task merges it counted,
including ancestry proved since those results were recorded. Replay preserves
that closure evidence without consulting Git objects.

`show <epic>` adds Approval and VALIDATIONS after Spec. JSON adds
optional `epic_approval`, `plan` and `validations`. Each task and subtask in
`plan` includes its current `summary`, or `null` when absent. A task's
`plan[].lane` is its recorded lane, omitted when unset. The `children[].lane`
field gives the effective lane used by `TASKS`, following the hand-off and
waiver rules in section 3, or `null` when unset. Each validation
shows its claim, verifier, recipe, state and evidence commit. Review ones
include round IDs. Human ones add the committed recipe's text or error to
JSON as `recipe_text` and `recipe_error` as described in section 3. NEEDS YOU
adds `epic-approval` for any open epic with stale plan approval, including
when all its tasks have finished, and for an epic with unstarted tasks
awaiting its first approval.
With no open tasks it lists `epic-validation-verify` or
`epic-validation-pass` for outstanding validations before any close item,
with commands. The `epic-ready-to-close` item is withheld while the epic
awaits re-approval. Read commands remain offline and append no Events.
Validation revisions, results,
approvals and acceptance membership survive replay, rebuild, export/import
and restore. Migration `0045_epic_validations` has a down path.

When this upgrade lands, every existing open epic starts unapproved. The loop
serves no unstarted task in an epic until a person approves that epic.

### Epic pre-approval (rehearsal only)

```text
fid epic pre-approve <epic> --actor human:<name> --reason <why>
fid epic withdraw <epic> --actor human:<name> --reason <why>
```

These commands accept `--project` and `--json`. Pre-approval is a separate
person decision covering the epic's own branch `epic/<epic ID>` and the full
plan in ADR-0016. A normal build refuses pre-approval and all permissions
under a pre-approval. The `fid_epic_rehearsal` build tag enables the starting
command and currency gate for throwaway-ledger rehearsals only. The ordinary
`epic approve` command retains its existing authority.

Input and stderr must both be terminals. The preview includes the full plan,
all linked committed brief and recipe text, the starting default-branch
commit, repository, protected paths, and before- or after-landing validation
timing with the reasons for later checks. All linked documents must be
readable text at that commit. Typing the exact epic ID confirms the plan and
that no task needs an earlier task installed first. Other input or EOF
cancels without an Event. The epic must be open and sequential, with at least
one validation due before landing. Only one run may be open in a project.
The `epic.protected_paths` list must cover `.fid.toml`. The epic branch must
have a different name from the default branch, even if the two refs would
point to the same commit. Admission and permission readers refuse a recorded
collision as well.

GitHub must show green push CI on the exact locally known default-branch
commit, and that commit must still be its default-ref tip. The repository's
current default branch on GitHub must match the locally known default branch.
fid reads these facts before and after the terminal prompt, and compares
the preview and open-run condition again under the journal lock before
recording. The command fetches no refs and creates no branch or merge.

The immutable `epic.pre-approve` Event creates an `epic_runs` record with its
run ID, actor, reason, time, base, CI observation, protected paths, plan
binding and installation confirmation. The `epic.withdraw` Event writes an
`epic_run_withdrawals` record bound to that run and its withdrawing person.
Both survive replay and portable recovery (migration 56). The latter can
be made even in a normal build or while the plan is paused. A second
withdrawal of the same run is refused with the prior actor and time. Epic
task merge attempts and their observed outcomes are included in the
withdrawal receipt's `merge_attempts` list. An attempt whose outcome has not
been observed is identified as awaiting GitHub observation.
A fresh pre-approval is refused while an earlier run for that epic has an
unobserved attempt or a recorded merge requiring reconciliation, including
work already in the epic. The check also covers any task in the proposed
epic with an unreconciled attempt from a different epic. The refusal names
the attempt. A confirmed closed, unmerged PR permits a fresh pre-approval.

`fid show <epic>` includes an optional `pre_approval` object with the record,
state (`current`, `paused`, `disabled`, or `withdrawn`), changes, and
withdrawal when present. `fid status` names a paused or disabled open run
and explains why. `fid epic report` prints the recorded run, starting commit,
protected paths, changes and withdrawal. Approval currency compares the signed requirements, order,
links, cancellation, validations and committed documents with the live plan,
without the ordinary approval's discovered-blocker exception. Automatic lane
raises retain the planned lane. A changed origin, default-branch identity or
protected list also pauses permission.

Running `fid epic pre-approve` again for the same paused run previews changes
against its last pre-approval, including changed criterion and validation
values, document links and changed lines of committed text. The original run
ID, branch and starting commit stay fixed. The new default-branch commit
must have green push CI and still be the default tip before and after
confirmation. The repository and default-branch identity must match the
run's starting identity.

For every started or completed member of the proposed plan, the person sees
its state and the previous governing brief and proposed brief, with their
commits and digests (or no linked brief). They type `yes previous` or
`yes current` to confirm that the work still counts and choose the version
for its remaining work. Previous means the last confirmed version or the
version from the task's start receipt, with the prior plan's version used
if there was no start binding. A missing previous brief cannot be selected.
Typing the epic ID then confirms the changed plan and installation condition.
Declining or leaving a confirmation incomplete cancels the approval. Removing
or newly cancelling a member of the previously approved plan is refused,
with the instruction to send the epic back for a fix or refuse it. The
preview, prior approval identity and required task confirmations are checked
again under the journal lock.

The `epic.reapprove` Event (command `epic.pre-approve`) appends a record in
`epic_run_reapprovals` (migration 58). It links the preceding approval,
records the person's actor, reason, exact revised plan, document source,
green CI, protected paths and each confirmation with its selected brief
binding. Replay validates membership and confirmations against the preceding
and proposed plans without Git. The CLI receipt adds `reapproval`. The epic
show JSON includes the ordered `pre_approval.reapprovals` history, and its
report names each confirmed change and task choice. The run currency gate
uses the latest approval's plan and approval ID, retaining the original run
identity. While a rehearsal run is open, a confirmed brief is exposed as the
task's `approved_brief` for subsequent agent sessions. The original start
receipt remains in history. With no such confirmation, the usual start
binding applies. A normal build still cannot issue or use a pre-approval.

### Task targets in a pre-approved run

All worktrees resolve a run task's branch from its recorded plan and run
identity. A task added to the live epic, or moved out of the recorded plan,
keeps the run's target while the changed plan awaits confirmation. The latest
confirmed plan governs membership, including after withdrawal. While the run
is open, `status` uses that plan when deciding which tasks need individual
acceptance. A first start uses that approval's ID and committed brief, retaining
the run's original identity and branch.
Ordinary plan approval and individual acceptance cannot authorize a paused or
disabled run. `check` refuses work under a paused, disabled or withdrawn run
with `transition-not-permitted` and the task as its subject. Withdrawal ends
permission even before the first start. A claim, start, check or hand-off
receipt retains its recorded run target.
Without such a receipt, a task in the withdrawn plan still targets its
latest withdrawn run unless journal order establishes that a builder hold
was taken strictly after that withdrawal. This works even when the two
timestamps are equal or the clock moves backwards. An older hold, a renewed
heartbeat or a review reservation cannot establish ordinary work.

For run work, `next` includes `target` on queue entries and on the selected
result, and `run_state` on queue entries. `start`, `check` and `handoff` include
the same `target` object, with `run_id` and `branch` (the branch name, without
`origin/`). Claim, start, check and hand-off receipts retain it through
replay and portable recovery. When the run has no receipt for a task,
`next --claim` records a `task.run-bound` receipt before returning its new,
live, resumed or rework hold, including a takeover of an `in_review` task.
A direct `start` under an existing hold also
binds already-started work if needed. These bindings preserve the task's
status, revision and first approved brief. `next` offers or reserves review
and judge work for a run only when the hand-off has that run's target. Checks
count for a hand-off when their target, tree and check definition agree. `show`
also names the target. Ordinary work omits these fields and follows its
existing default-branch route.

For a run task, `handoff` reads the PR from GitHub before taking the journal
lock. It requires the recorded run repository, base branch and local head,
and confirms that GitHub still names the run's recorded default branch.
This catches a default-branch change even when the local tracking ref is
stale. It then rechecks the run under the lock. A wrong base, including
`main`, is refused with the expected epic branch. Ordinary hand-offs remain
offline.
The ordinary `merge record`, merge observation and `done` paths refuse run
work with the expected branch in their message; ordinary merge readiness is
false with `epic-run-target` in `missing`. Epic task merge attempts and observations have their own records. Landing
will supply the epic's completion record.

Checks, the lane floor in `show`, and hand-off compare committed work with
`refs/remotes/origin/<target.branch>` when there is a run target (FID-5f0d11).
They use its merge-base with HEAD. The hand-off pins that base and head for
review and judge fingerprints. The tracking ref must name an available
commit directly. A missing or symbolic target is unavailable evidence, and
hand-off also requires its observed GitHub base tip to match the local target
tip. Policy, including lanes, check definitions, review profiles and protected
paths, still comes from `origin/<default>`. Explicitly named checks retain
their existing comparison-independent selection. Run work retains ordinary
merge readiness's `epic-run-target` refusal; `base-not-current` also appears
when the target tip is unavailable or differs from the hand-off base (or the
hand-off targets another run). `next` inspects reviewed run work against its
epic target, naming a conflict, behind base or unavailable comparison in the
kept builder worktree's waiting diagnostic. It sends no ordinary default-update
return for that work, and journal admission refuses such a return. Epic branch
reconciliation and permission are separate subsequent steps.

### Task merge receipts in a pre-approved run (FID-2dec57)

In a rehearsal build, `mergework.RecordEpicMergeAttempt` rechecks the exact
permit against fresh GitHub facts and then rechecks the local gates under the
ledger lock. A successfully appended attempt permits one merge request, with
the recorded PR, target, expected head and merge method. A repeated attempt
for that task and run is refused. An unresolved or mismatching observation
also blocks further merge attempts in that run. The loop's merge caller will
use these receipts when sending its request.

`mergework.ObserveEpicMerge` reads the attempted PR and GitHub's immutable
merge commit and records the actual target, head, ordered parents, tree,
observed target tip, repository scope and merge time. The task enters `in_epic`
only when the PR targets the expected branch within the run's repository, its
head and the merge's two parents match the attempt, the tree equals the tested
hand-off tree, the target tip is the merge commit, the reported merge time is
at or after the attempt time, and the hand-off still has its review reservation.
Both recorded times have second resolution. Earlier reported merges require
reconciliation even if clock skew is possible. The observation independently
checks that the exact review reservation still exists. If the reservation
differs, the observation retains the reported merge facts and leaves the
task state and reservation as found. A mismatch or a PR closed without merging is
retained as an observation requiring reconciliation. An open PR or a failed
read leaves the attempt pending. Retrying observation returns its existing
receipt, or reads GitHub if no observation is yet recorded. Observation of an already
recorded attempt remains possible after withdrawal in the rehearsal build.
Both writers are disabled in a normal build.

The verified observation advances the task revision and releases its exact
review reservation in the same Event. The task remains started and counts as
open for epic closure and global dependency checks. Within the same current
run, its sequence and direct dependencies are satisfied, allowing the next
task to start. The state cannot be entered by an issue transition; a task in
this state cannot be cancelled, moved or taken over. For a task that remains
in review while its attempt awaits observation or records a merge requiring
reconciliation, fid refuses cancellation, a task move, takeover, replacement
or release of its review reservation, and a CHANGES review that would return
it for rework. A delayed CI failure return is refused too. Its epic cannot
be cancelled while an outstanding attempt or work already in the epic
awaits landing. These refusals name the attempt. Cancellation and takeover
use `transition-not-permitted` with `epic-merge-unreconciled`. Journal
admission enforces these rules on replay and import as well. A confirmed
unmerged closure permits the ordinary commands again when their other
prerequisites hold.

A planned lane edit pauses the run for re-approval. Its previously sent
merge remains bound to the original permit, including the check lane and
any waiver at the time of the attempt. A subsequent waiver leaves those
recorded facts intact.

`fid status` uses outstanding blockers within the current run, and `fid show`
text omits satisfied same-run blockers while its JSON retains every link.
After withdrawal, merged work does not prompt for individual acceptance.
An acceptance prompt for a task whose merge attempt is still pending or
requires reconciliation names that attempt and omits the cancellation command.
A missing review worktree in that state also names the attempt and directs
the person to its receipt in `fid show`.
Re-approval of an open run refuses a newly added task with an unreconciled
merge attempt from a different run, before preview and at journal admission.
Status names the attempt that must be reconciled before re-approval. A
confirmed unmerged closure permits re-approval, and work already counted in
the current run can still be confirmed in its renewed plan.
`fid status` and `fid show` display “in the epic” and include an optional
`epic_merge` object with the attempt and its observation (null while pending).
For `in_epic` tasks, `show` displays the recorded counting checks and comparison.
These records attribute the merge to the sending agent under the pre-approval. They create
no person decision or ordinary task completion. The normal build can read
and recover these rehearsal records.

### Epic branch accounting (FID-3ce354)

The run's original recorded starting commit anchors its branch history, even
when the plan is re-approved. From that commit to the fetched epic tip,
fid accounts for every first-parent commit in order using a verified merge
observation, including its ordered parents and tree. Missing recorded merges
and unaccounted commits refuse further merge permission with the commit named.
Journal admission also requires a new attempt's base to continue the verified
receipt chain, including during replay. A pending or mismatching attempt
requires reconciliation first. The first version of this reader uses task
merge receipts. The main-update and whole-epic fix tasks extend it as they
introduce their own merge receipts.

The fetched default tip must descend from the run's starting commit. fid
checks all commits newly reachable from the default tip for epic merge
commits, checked heads and task commits, including those reached through a
second parent. It refuses shallow history. Every hand-off and checked head
of a task in the approved plan counts, including records from before the run,
from a withdrawn earlier run, and those superseded by later work. To account
for replays under new commit IDs, fid uses the complete recorded hand-off
comparisons, the checked heads' comparisons from their latest accounted
first-parent ancestor and individual single-parent commits in these task
histories. For a checked branch that left main before the run, the complete
comparison starts at its common ancestor with the run's starting commit.
fid recovers the comparison base even after an intermediate checked head
becomes part of a recorded epic merge. A checked and handed-off head may
have two different comparison bases; both comparisons count. A check at
the accounted base itself introduces no task change. Commits already
reachable from main at the run's starting commit are excluded from individual
task comparisons and source checks. A hand-off whose whole history was
already reachable there supplies no replay comparison. A task-branch
merge's first-parent change is excluded from individual replay
comparisons because it can contain main's own work. Exact commit identity
still counts. A commit on main whose Git cherry-pick source line names any
commit of a task requires reconciliation, including intermediate merges and
empty commits, even if the copied patch has changed.

For replay matching, fid applies each nonempty recorded change using Git's
three-way merge in a private object store, first to the candidate commit and
then (if its tree is unchanged by the application) to the candidate's first
parent. The candidate must already contain the change and its first parent
must not. This catches a cherry-pick after a nearby edit or rename, and a
squash or other copy together with independent work. fid names every matching
task for the offending commit. It also compares cumulative deltas from the
run base to the recorded epic merges, pending hand-off heads and checked
heads based on those merges, since a later task can undo part of an earlier
one. A matched epic merge names the run and the latest matching merge. For exact commit
identity, fid names the run, the latest reachable recorded epic merge and
all tasks whose recorded merges reached main. Main takes changes through
pull requests. Content matching requires the whole unedited change of a
recorded hand-off, checked version, individual non-merge commit or cumulative
recorded epic comparison to apply cleanly to the candidate without changing
its tree, while its first parent did not already contain that change. A
conflict applying the change to the candidate is outside content matching,
even when the task's own changed lines are identical. For example, an
independent edit to the line immediately before a task's change on main can
make a later manual copy of that change conflict. Mark accepted this limit
on 2026-12-31 (PDN-b040fd). Other manual copies that match none of those
complete changes also fall outside content matching, including copies that
edit the task's own changed lines, copy only part of a change, or copy a
merge commit's own first-parent delta without a source line. Exact commit
IDs, cherry-pick source lines and known PRs are independent reasons for
refusal. The default-branch replay scan runs outside the ledger write lock
against the captured commit IDs. Before granting permission or recording an
attempt, fid revalidates the captured
history and reuses the scan only while the snapshot is identical. fid also
reads the tasks' known pull requests, including old PRs superseded by a
later hand-off, to catch an early merge made with a different commit identity
(such as a squash merge). Any known open PR of a covered task that targets the
default branch stops the run, including PRs handed off before the run. An
open PR handed off in the current run must still target its epic branch.
Earlier work already on the default branch when the run started does not
count as an early merge. A PR already counted by a verified merge receipt
needs no further PR lookup.

`mergework.VerifyEpicRunBranches` is a read-only run gate for the loop and
landing caller. Call it after fetching both branches and reconciling any
outstanding merge attempt, before selecting more work or landing. It requires
the current run and complete local Git history, and confirms GitHub's branch
identities and tips against those exact local commits. It refuses a mismatch
with the observed commit and asks the caller to fetch and recheck. The task
merge permission gate performs this accounting too, and rereads the ledger
and local evidence after GitHub observation and under the attempt's append
lock. Changes to the history snapshot during observation invalidate permission.
The run-level gate returns a refusal to stop the caller. The task that builds
the epic loop will use it between tasks. Normal builds cannot use the gate.
No new journal record or output field is needed.

### Loop-facing epic task operations (FID-4f6628)

The loop uses these commands with its work actor and the accepted executable.
Permission and writing are enabled only in a rehearsal build.

```text
fid merge epic-verify <epic> <run> --actor <actor>
fid merge epic-update <epic> <run> --actor <actor> [--early <reason>] [--repair --base <sha> --main <sha>]
fid merge epic-record <task> --actor <actor> --handoff <id> --head <sha> --base <sha>
  --pr <url> --run-id <id> --branch <branch>
fid merge epic-observe <task> <attempt> --actor <actor>
```

The branch verification command invokes `VerifiedEpicRunForWork` and returns
the epic and run IDs and whether a main update is needed. The task record
command calls `RecordEpicTaskMerge`, which prepares and rechecks the exact
request before recording the attempt. Its success result is
the new immutable attempt with its permit. Unsettled PR CI returns
`done-ci-waiting` without recording an attempt. All other permission refusals
also prevent a send. The caller may only send once following a newly
recorded attempt. The observe command calls `ObserveEpicMerge` and returns
the verified observation. An unknown result remains pending, including
after a lost reply. A confirmed mismatch or unmerged closure is durably
recorded and refused. These operations reuse the existing attempt and
observation event families.

`status` includes `epic_run` while a run is open, containing its original
ID, epic ID, branch, starting base ref and commit, repository, current state
and any change reasons. The full approval remains on epic show.

An update from main is a separate PR into the epic branch. At an idle task
boundary, `merge epic-update` inspects the exact fetched tips and requires
green push CI on main. Unsettled main CI returns a waiting state, and red
main CI stops the run. The update is due after the final task, or earlier if
a conflict is found or a reason is supplied. The clean plan binds Git's own
merge tree. A clean proposal has exactly the epic tip and the fetched main
tip as its ordered parents. Recording it uses `merge epic-record <epic>`
with an explicit empty `--handoff`; fid checks the proposal's parents and
tree itself and requires the exact PR's green CI. A separate observation
counts the merge only when GitHub reports the expected parents and tested
tree at the epic tip. The same attempt ledger orders task and update
receipts. Pending clean attempts are visible in `status.epic_updates` and
remain recoverable after withdrawal.

Git conflicts, or an update whose clean tree requires edits, create a
durable Assured repair item under the current approval (PDN-ed404d).
Before creating a repair for a clean update's failed CI, the loop confirms
the same required Actions job failure twice and includes its job link and
attempt in the repair reason. If the failure disappears on retry, the repair
can retain the exact automatic merge tree and record no edited paths. It
still needs its Assured checks, both reviews and judge.
Only fid creates these items. The repair belongs to the run and keeps the
pinned base, green main commit, conflict paths and Git merge tree. Its
membership is excluded from the frozen plan, planned task progress and
ordinary merge or done permission. Its sessions and actors count when checking
whole-epic review independence. It receives its own builder hold,
checks, hand-off, separate reviews, judge and ordinary rework cap. No
ordinary task can overtake it. The update receipt records the repair paths
and PR report describing its resolution. The comparison with Git's merge
tree and the conflict paths identifies repair edits for the protected-path
gate. Approved plan documents are protected too. Those edits also count in the
committed path comparison against the epic base for check selection, lane
floor and both review profiles. Automatic repair checks retain this expanded
set in `changed_path_bytes`. The hand-off records the exact edits in
`repair_path_bytes` (base64 path bytes) alongside its full policy path set.
A missing automatic tree is recreated from the pinned tips outside the journal
lock. Merge admission checks both path sets against Git. Replay requires the
permit's repair paths to agree with the hand-off and the check and review
receipts to satisfy policy on the recorded path set. Report and replay use the
recorded update receipts. The repair can merge only into the epic branch.
A person may cancel an unfinished repair after withdrawing its run, subject
to the ordinary cancellation gates, including reconciliation of pending
merge attempts. Its original run and repair records are retained.

The new update receipt fields and repair event require migration 63. Stop
the loops and accept a matching executable and loop before writing the
new records. After a new record is written, fix forward.

The recorded run target on a task hand-off makes its judge round visible
immediately in JSON, text and PR delivery, with no synthetic person call.
A later withdrawal, rework or rebuild preserves that visibility. Ordinary
task judges retain their sealed shadow comparison. The whole-epic judge
continues to use its own sealing rule. The loop schedules both Assured
review sessions for a run, including when ordinary policy disables the
separate review or an individual waiver lowers the check lane.

### Exact-head landing checks and validations (FID-8134c0)

```text
fid merge epic-landing <epic> <run> --actor <actor>
fid merge epic-landing <epic> <run> --actor <actor> --pr <url> --head <sha> --base <sha>
```

The rehearsal-only operation `merge.epic-landing` first reads the current
run. Collection is due when the planned tasks have entered the epic, no
repair or merge attempt needs reconciliation and the fetched default tip
is an ancestor of the accounted epic tip. The loop opens or recovers a
draft PR with exactly those branches and tips. It uses separate commands
for collection and any later permission to land.

The full checks are the default-branch policy's Assured checks, selected
against the combined committed change from the fetched default tip to the
epic tip. Each missing check runs with the existing check executor, slots,
timeouts and Artifact retention in its own clean detached local shared
clone at the epic head. The receipt retains the exact start and finish
objects, result, definition, actor and binding. Even a change of commit
without a change of tree during a check prevents its result counting.
A failed attempt is retained and needs another passing attempt. Collection
skips current non-counting check receipts on the same binding unless the caller
explicitly requests `--retry-failed-checks` with the draft and tips. This allows
an investigated failure to be retried. The loop only uses ordinary collection.
Missing Artifacts from counting receipts can still be collected again. The writer
rechecks the binding under the journal lock after execution.

CI observation requires the same-repository open draft, green default
push CI, effective branch protections, the configured GitHub checks and
all six required Actions jobs, and the exact workflow attempt's tested-tree
artifact. The tested merge must have the recorded endpoints and the epic
tree. The reader observes the branches and PR again before recording.
Pending check runs and unsettled commit statuses leave CI waiting. An
unsuccessful required Actions job on a landing draft also leaves CI waiting
while its workflow is unsettled. After the workflow completes, fid requires
successful CI or a confirmed failure that qualifies for repair. A mismatching
attestation refuses collection. The loop retains failed local checks and
check validations while polling draft CI, including the poll that settles CI.
It skips the check validation batch if a current validation has failed. If CI
settles green, the missing local passes must be resolved before whole-epic
reviews. A repeated identical successful CI observation reuses its receipt.

A completed draft CI failure qualifies for repair when fid confirms the
same required Actions job on the exact draft, workflow and attempt twice.
A current whole-epic primary or separate review requesting changes also
qualifies. Collection creates a run-owned Assured fix under the current
approval, using the repair lifecycle outside the frozen plan. The new
`epic.landing-fix-created` event records the original landing binding
through the repair's pinned epic base, main commit, tree and approval,
and records the draft plus the source review ID, failed job identity or
both if CI failed after a review requested changes on the same head.
Replay requires the exact changes review when that is the source.
Automatic landing returns spend one round of the run's Assured rework cap
per repair, including when both sources are present. The count includes
previous landing repairs already merged into the epic. Before creating a
repair, fid snapshots the current default policy under the journal lock and
enforces the cap at journal admission, including replay. A further automatic
return once the budget is exhausted stops for a person. A person's send-back
is exempt under ADR-0016. The repair task has its own ordinary rework cap.
The task starts on the pinned epic tip with main already included.
The merge permit binds its repair paths, PR report, checks and all three
review rounds. The verified merge releases the repair reservation.
The open draft's new head needs fresh full checks, CI, validations and
whole-epic reviews, and the report retains the source and resolution.
An older executable cannot read the new record or permit shape. Stop the
loops and accept matching fid and loop code before writing it. No new
projection table is required.

The response includes `state`, the current `binding` if collection is due,
`required_checks`, `missing_checks`, `missing_validations`, `ci_current`
and `records`. A receipt's current flag describes its binding and the
latest applicable observation; a current failed check still needs a pass.
The page's CHECKS BY COMMIT and CI BY COMMIT sections list whole-epic receipts
and missing evidence. In a local read, `ci_current` identifies the last recorded
successful CI observation for the current binding. A failing rerun on that same
head prevents a fresh success receipt and can qualify for repair even when an
earlier success is still current in the ledger. Collection observes GitHub each
time, and any later landing
permission must recheck CI before merging.

While a pre-approved run is open, the existing terminal-only
`epic validation pass` and keyed `epic validation verify` use the landing
binding, with the committed recipe and named check definitions. They
record only validations due before landing, using the same person and work
actor rules. Verify skips later validations and records its exact binding
even for an empty batch. A person cannot pass a later validation early.
A human recipe is read from the binding's default-branch commit and must
match the approved document. The pass, verification reply and each validation
receipt name the exact epic head. The result's optional
`landing` field is absent for ordinary epics. A same-tree new commit or
approval supersedes prior landing evidence. The report and show mark
validation receipts stale, and the landing plan lists every required pass
still missing. Ordinary epic closure cannot consume a run's pre-landing
pass directly; the later landing-completion record owns the carry-over.

The ordinary paths keep landing drafts outside task publication and
automatic merge, including if a hand-off happens to name such a PR.
The operation supplies evidence only. The loop leaves the draft open
for the later whole-epic review and landing decision.

### Whole-epic review evidence (FID-43beae)

In a rehearsal build, `epicwork.SubmitLandingReview` records evidence
against the current run, its approval ID and the full landing binding
(see FID-d718d6 below). Each receipt has its own ID, recording actor and time.
Review receipts retain the reviewer's actor, model, session, profiles,
verdict, findings and verification. Rollback receipts retain the text of
the rollback plan. Head-only receipts from earlier rehearsal builds are
refused.

Both the primary and separate reviews must approve, each with the code
profile. A CHANGES review retains its findings for the next fix. The
separate review follows an approving primary. Each review uses a fresh
session. Admission refuses a reviewer attributed as a builder of any
covered task, a recorded task builder session, a session with a review
of any covered task, or a reused whole-epic review session. A configured
reviewer actor may review the whole epic in a fresh session.

A judge can record one MERGE or HOLD call after both reviews approve and
the rollback plan is recorded. A waiver or a project policy that omits a
task's separate review cannot supply any of these receipts. The exact
landing binding admits one receipt of each kind. A repeated record is
refused and the earlier receipt remains available to read.

`epicwork.ReadLandingReviews` returns the latest run's history and whether
its current binding has complete review evidence. The current approval, both remote-tracking tips and the tested tree must
match exactly. After a new commit or plan
approval, earlier reviews, rollback and judge calls remain historical.
A missing target, paused or withdrawn run, or disabled build counts no
review evidence. Completeness describes the presence of the reviews,
rollback and a judge call. Landing also requires current landing evidence,
branch accounting, the decision page and the person's decision.

The recording result, read view and `fid epic report` expose only the
identity and binding of a sealed whole-epic judge. Its verdict, reason,
reviewer, verification and provenance remain hidden. The landing-decision
writer records the person's first answer (accept, send back or refuse)
against that judge's receipt and binding before showing the call. The
answer reveals that judge permanently, including in history after a new
commit. A different judge retains its own seal. The answer receipt supplies
disclosure evidence. The subsequent landing-decision task owns its
interactive command and the separate binding and gates for acceptance.

The REVIEWS section of `epic report` includes these whole-epic receipts
with their recorded head, approval and locally known currency, including
the rollback text and the judge's sealed or disclosed state. Recording and
disclosure do not use ordinary task-review or individual approval records.

### Whole-epic decision page (FID-d718d6)

The loop uses the existing `merge epic-landing` operation to submit review
and rollback evidence with `--review-input <file>`. The input identifies
one full landing `binding` (run, approval, head, base and tree) and either
`review` or `rollback`. Primary review input also includes an `assessment`:

- `commits` maps every commit in `base..head`, including merge and repair
  commits, to the reviewer's explanation of its role in the approved plan.
- `later_validations` maps every approved after-landing validation ID to
  `confirmed` and a `reason`. An unconfirmed reason requires a CHANGES review.
- `check_effect` is `weakened` or `not-weakened` and `check_reason` explains
  the assessment. `rollback` describes how to undo the epic.

The writer refuses another binding, incomplete commit or validation
accounting, a review out of order, or missing whole-epic checks, check
validations or CI. CI retains the observed default policy and combined
changed paths. The review receipt names the required check, CI and check
validation IDs that counted when it was written. Replay and import verify
these against the ledger at that event, using the frozen requirements to
select checks and review profiles. The primary reviewer, separate reviewer and judge each
use a fresh session at the exact detached epic head, with prompts and
instructions from the default branch. The earlier review admission rules
apply, with the required profiles selected by the default policy and the
combined changed paths. The loop records the rollback plan from the primary review as its own
receipt. It refreshes both branches before recording a session. The ledger
allows restart from the next missing stage. CHANGES preserves the findings
and stops page preparation for repair. A judge call is sealed even if HOLD.

The `whole_review` result lists the exact approved plan, epic-only commits,
current receipts and next review stage. `fid epic report` gives the binding
and missing evidence, including before-landing validation passes, and a
REVIEWER OPINION section for the current primary and separate reviews.
The existing rules, plan changes, conflict resolutions, questions, checks,
CI and validation sections retain their recorded facts. For a pre-approved
run, its approval and re-approvals attribute the confirmed validation
revisions. Ordinary approvals, when present, appear as their own history. A new head or
approval supersedes the page, even when the tree is unchanged. The page
reader uses one observed binding for checks, reviews and validations and
refuses if the fetched tips change while assembling it. The reports and the
review stages grant no landing permission. The later decision
command owns acceptance and any merge.

### Epic evidence report (FID-6b87d5)

```text
fid epic report <epic> [--json] [--project <path>]
```

The operation is `epic.report`. It reads any epic by exact ID, including
completed epics, and emits a single facts page. Tasks and unknown IDs are
refused. It requires no actor or hold and has no approval or merge effects.
The sections appear in the following order.

- RULES CHANGED opens the page with the locally known default-branch policy
  and each task's recorded hand-off and head. It identifies Assured paths
  under that policy and under the policy frozen at hand-off. Files defining
  configured checks, the check policy and CI workflows are marked. The
  caller's working tree is never used to attribute changes to another task.
- WAIVERS lists decisions, their actors, reasons, target lanes and currency
  against recorded hand-offs. OPEN FINDINGS lists every still-open finding,
  including findings on earlier changes and those below major severity.
- CHECKS BY COMMIT lists each recorded attempt, its starting commit, outcome
  and whether the receipt counts, with missing hand-off evidence named
  explicitly. It also names missing checks required by a current waiver,
  using the hand-off's frozen policy and changed paths. For a completed task
  this evaluation uses only results recorded before completion. Later
  attempts still appear in the history. Epic validation check attempts
  include their original revision and verifier, even after a retry, edit
  or removal. CI BY COMMIT lists observed merges and completed CI
  attempts with commit, run, attempt and conclusion. Earlier or ignored
  attempts remain visible. Ordinary task PR-head CI is missing from the
  current ledger format. A run task's epic merge receipt supplies its
  PR-head CI, tested tree and observed epic merge under the pre-approval.
- REVIEWS lists builder and reviewer models, review streams, profiles and
  their recorded commits. Reviews from a builder's model family are marked.
  Missing model attribution stays unknown. Required review evidence gaps
  are named. A task judge's verdict remains sealed under the existing
  person-call rule.
- CONFLICTS lists recorded default-branch conflict and update observations
  with their commits and paths. QUESTIONS lists recorded questions and
  answers, their recorded actors and missing answers. Delegated answers
  identify the orchestrator. A legacy answer under a person's name cannot
  establish who actually gave it.
- PLAN CHANGES lists the epic approval's plan and validation-list currency,
  differences between successive full-plan approvals with the confirming
  approval and actor, recorded blocker exceptions, and changes awaiting
  approval. These include changes to linked documents by path, using the
  recorded document bindings for approval history and locally known default
  branch versions for current approval currency. Unavailable Git evidence
  is reported as such without preventing the report. A first full-plan
  approval establishes the baseline. Changes
  before it or across validation-only approvals are not known. The section
  also lists recorded validation revisions across approvals, including
  removals. Each revision identifies the approval that confirmed it, whether
  it awaits approval or whether it was superseded before approval.
  VALIDATIONS lists each active claim,
  verifier, recipe if declared, state and evidence commit and actor if
  recorded. Evidence from a previous revision is identified explicitly.
  When none is active, it indicates whether validation history exists.

A gap is shown as missing or not known, and an empty record list is
identified as such. The report makes no judgment about accepting the epic.
Human output uses one rounded box with escaped text, uppercase section
headings and indented facts, without a pager. JSON uses the ordinary
`fid-cli.v2` success envelope with `event: null`. Its result has
`epic_id`, `title` and `sections` in display order. Each section contains
`heading` and `facts`, and each fact contains `text` and, for task facts,
`task_id`.

The report consults the ledger and local Git only. It neither fetches nor
runs checks, reviews, or GitHub queries. It reads one projection snapshot
without updating the installed SQLite file or the journal. If the installed
projection needs replay or validation, it uses a private in-memory replay
with the ordinary admission rules. An applied journal edit retains the
usual warning, saying a private projection is used. Missing Git objects
and policy leave the corresponding evidence gaps visible.

### Completion and reconciliation (RESET 1.6i–1.6k)

```text
fid done <task> --actor <actor> [--idempotency-key <key>] [--json]
fid done <epic> --actor human:<name> --reason <text> [--idempotency-key <key>] [--json]
fid done --actor <actor> [--json]
```

The operation is `task.done`, accepting `--project`. Agents and people may
finish a task; services get `authority-denied`. No live hold is required.
The task must be `in_review` with its latest hand-off's review reservation.
An epic takes the person-only path below. Subtasks are `invalid-argument`
(exit 2) and use their plain transitions. With no task, fid reconciles the current in-review work
as described below.

Each invocation observes GitHub once, outside the ledger write lock. The
PR comes from the latest hand-off, the repository from `origin`, and the
default branch from local `origin/HEAD`. fid never fetches, polls, merges,
or starts background work. Under the write lock it refreshes the projection
and compares the original task/evidence snapshot and its hold/question
history. A takeover, cancellation, lane change, newer hand-off or changed
evidence refuses as `done-observation-stale` before any observation is
recorded. A takeover already present when the call starts needs a new
hand-off too.

A confirmed merge whose head tree matches the hand-off is recorded even
while CI is pending. Every completed CI attempt is recorded through the
merge/CI writers. The single done evaluator then applies the latest
hand-off's frozen lane and policy. Missing or pending CI says "merged,
waiting for CI" and keeps the task in review. GitHub failure says "GitHub
confirmation unavailable", or "merged, waiting for confirmation" when
there is a recorded merge for this hand-off, including one independently confirmed earlier
in this invocation. No failed or waiting result binds a retry key.

Successful text is `✓ Completed FID-9f13aa · merged with CI green`, in the
success role with the task ID in the ID role. It goes directly to stdout,
wrapping at stdout's resolved width with two-space continuations and the
complete ID kept together; it never pages. JSON
has `result: {status: "done", completion: <record>}` and the completion
Event's ID and time. The completion names its task, latest hand-off, merge,
all completed CI results observed by this call, the selected counting CI
results, review rounds and approval. It also records the locally computed
fingerprint, the Rollback observation, other-model disclosure, actor and
time. One `task.finished` Event inserts that immutable record, moves the
task to `done`, releases its review reservation, and resolves an open
question as `finished-before-answer`, without an answer or cancellation.
Replay/import validate the same recorded gates without network, git objects
or present Artifact files. An identical keyed retry returns the original
response/Event before any GitHub or git observation; changed task or actor
under that key is `idempotency-conflict`.

All `done-*` refusals below are preconditions (exit 4), with an Issue subject
and exact details `{gate, reason, record_ids}`. `reason` retains the done
evaluator's specific reason even when related repairs share a public code.

| Code | Evaluator reasons | Retryable |
|---|---|---|
| `done-task-not-in-review` | `task-not-in-review` | no |
| `done-handoff-required` | `handoff-missing`, `handoff-mismatch`, `lane-changed`, `pr-mismatch`, `repository-mismatch`, `branch-mismatch`, `merge-invalid`, `head-tree-mismatch` | no |
| `done-evidence-required` | `fingerprint-unavailable` (local computation), `prerequisite-missing`, `policy-missing`, `policy-mismatch`, `checks-not-configured`, `test-paths-not-configured`, `artifacts-not-verified`, `pr-unavailable`, `merge-missing`, `merge-mismatch`, `ci-mismatch`, `ci-unrecorded` | no |
| `done-checks-unsatisfied` | `checks-unsatisfied` | no |
| `done-kept-artifact-unavailable` | `kept-artifact-unavailable` | no |
| `done-review-required` | primary `review-missing`, `review-stale`, `profile-missing` | no |
| `done-separate-review-required` | separate `review-missing`, `review-stale`, `profile-missing`, `separate-session-required` | no |
| `done-open-major` | `open-major` | no |
| `done-approval-missing` | `approval-missing` | no |
| `done-approval-stale` | `approval-stale` | no |
| `done-rollback-missing` | `rollback-missing` | no |
| `done-not-merged` | `not-merged` | yes |
| `done-ci-waiting` | `ci-waiting` | yes |
| `done-ci-not-green` | `ci-not-green` | yes |
| `done-observation-stale` | command revalidation failed (`observation-stale`) | yes |

A missing task is `issue-not-found`. `github-unavailable` is a retryable
precondition (exit 4), Issue subject, exact details `{reason, merged}`;
`reason` comes from the GitHub adapter's unavailable reason. Local policy
failures retain `policy-unavailable`. Every refusal supplies a repair in
human text. A hard evidence failure takes precedence over waiting, with
gates considered in the evaluator's fixed order.

**Closing an epic (RESET 1.6k).** The explicit Issue's kind dispatches to
this local path under the same `task.done` operation. Only `human:*`
actors may close an epic; agents and services get `authority-denied`
(exit 5). A missing or blank `--reason` is `invalid-argument` (exit 2),
naming `--reason`. `--reason` is accepted only with an explicit epic; using it for a task or
reconciliation is invalid usage. No terminal or GitHub access is required. The epic must
be `todo` or `in_progress`, and every direct task must be `done` or
`cancelled`; an empty epic may close. Subtasks belong to their tasks and
do not affect eligibility. All tasks are re-read under the ledger write
lock, so a new or reopened task defeats a stale read.

Text says `✓ Closed <epic> · <reason>`, using the same stdout colour roles,
wrapping and direct-output rules as task completion. The complete escaped
reason is retained. Nonterminal output and nonempty `NO_COLOR` omit colour
for both receipts while keeping the same text and layout. JSON returns
`{status: "done", revision: <new revision>, decision: {id, kind: "close-epic",
actor, subject_type: "epic", subject_id, reason, binding_id: <epic>,
decided_at}}`, plus the close Event. One `epic.closed` Event inserts the
immutable person's decision and moves that epic to `done`, with one
revision bump and an optional retry result. A keyed retry returns the
original response/Event unchanged; a changed request under that key
conflicts. An unkeyed repeat refuses a closed epic. There is no generic
`todo → done` edge: this command alone owns that move.

`done-epic-not-open` and `done-epic-open-tasks` are preconditions (exit 4),
not retryable, with an Issue subject and exact
`{gate: "epic", reason: "epic-not-open" | "open-tasks", record_ids: [...]}`.
The latter lists all open direct task IDs in ID order; the former has an
empty list when no task is open. Both point to `fid show <epic>`.
Generic `issue transition --to done` refuses every actor with
`transition-not-permitted`, `use-done`, and the person's `fid done` action.
Person cancellation is unchanged. Epic validations/plan approval belong
to RESET 3.1; reconciliation below continues to select tasks only.

**Reconciliation.** With no task argument, the same `task.done` operation
selects every task currently `in_review` with a hand-off, ordered by task ID.
It runs the exact single-task observation, locked revalidation, recording,
evaluation and completion path once per selected task. A task changing during
observation is refused for that task; the other tasks continue. Tasks completed
before the next invocation are excluded. Identical merge and completed CI
observations reuse their natural keys and append nothing.

All per-task outcomes go to stdout and the command exits 0, including when
none complete. Command failures (such as no ledger, unavailable write lock,
policy failure or invalid usage/actor) retain their ordinary nonzero exit
contract. No task argument still requires `--actor`. `--idempotency-key` is
invalid without a task (exit 2); per-task completion and observation keys
already make repetition harmless. The live and keyed-leaf inventories keep
one `done` leaf; only its explicit-task form is keyed.

Text prints one item per task: `✓ Completed` in the success role,
`⚠ Waiting` and `⚠ GitHub unavailable` in the warning role, or `✗ Refused`
in the error role, followed by its ID in the ID role and the full reason.
A refusal includes its gate. Each known repair follows on an indented `→`
line in the item's role; prose wraps under its text, and commands use shell
continuations without splitting flags from their values. Items wrap at
stdout's resolved width with two-space continuations, keeping IDs whole,
and never page. No eligible tasks prints a muted
`○ No tasks in review to reconcile`. Nonterminal output and nonempty
`NO_COLOR` omit colour. JSON has
`event: null` and `result: {outcomes: [...]}` (an empty array when none).
Each outcome has `task_id`, `status` and exactly one of `completion` or
`refusal`. Status is `completed`, `waiting`, `refused` or
`github-unavailable`. Waiting covers not merged and pending/missing CI;
failed CI is refused. A completion is the ordinary immutable completion
record. A refusal has `{code, message, next_action, details}`, preserving the
single-task code and gate/reason/record IDs (or GitHub reason/merged fields).

**Offline reads.** `status` and `show` never contact GitHub. For an in-review
task without a completion, only a merge bound to the latest hand-off counts.
The IN PROGRESS row in status and the `Merge` row after `Hand-off` in show
say `merged automatically`, `merged manually` or `merged (attribution unclear)`
according to the recorded attempts and outcomes. They append `, waiting for CI`
when recorded CI is pending or missing, or `, CI not green` for a selected
completed failure. Selection uses the same latest-attempt, push-event,
exact-commit and skipped-result rule as `done`, applied only to durable completed
receipts.
A merge without completed results is waiting. Rework, cancellation, completion
and a newer hand-off without a merge remove that view.

Both JSON answers add `merge: {merge_commit, ci, attribution, automatic}` only
when that offline merge exists: on each in-progress task in status, and at
result level in show. `ci` is `waiting`, `not-green` or `green`. `attribution` is
`automatic`, `manual` or `unclear`. The `automatic` flag is present and true for
automatic merges. When the recorded results are all green but another gate has
blocked completion, text shows the merge attribution label without a CI suffix.
Green receipts alone are never fresh confirmation that all current GitHub CI is
green because pending attempts are not durable. Only `done` confirms GitHub. It
continues to say `merged, waiting for confirmation` when GitHub is unavailable
after this hand-off's merge has been recorded.

## 4. Common Mutation Behavior

Every mutation:

1. resolves the project and the authority required by that command;
2. validates contract/schema, Actor provenance, authority, idempotency, expected
   revision, references, and domain preconditions;
3. computes one complete atomic Event/effect set;
4. holds the write lock across catch-up, append, fsync, projection transaction,
   and metadata update; and
5. returns the entity revision and Event identity.

The journal lock waits up to 30 seconds for an ordinary writer, including
reads that need projection catch-up. After that bound, `lock-unavailable`
remains retryable and retains its lock path and existing holder diagnostics.
If the lock's `owner.json` names this host and a positive PID whose process
probe reports that it no longer exists, the refusal message also names that
PID, host, command and start time. It gives a shell-quoted recovery command
that removes only `owner.json` and the empty `write.lock` directory. Paths
with control characters or invalid UTF-8 use POSIX `printf` octal escapes
inside a quoted shell substitution, so the terminal-safe command retains
the original path bytes in both text and JSON refusals. Before
using it, stop every fid process using the ledger and inspect the journal
tail; afterward, run `fid maintenance check` from the project's worktree
before retrying any write. If validation fails, keep writers stopped and
repair or restore the journal. Fid never removes an abandoned lock itself.
Live or reused PIDs, other hosts, missing or malformed metadata and process
probe errors retain the ordinary refusal. The `lock-unavailable` code,
retryability and closed JSON details (`lock_path`) are unchanged.
A read with a fresh projection never waits for the write lock. If suspicious
file stats need refreshing after a matching hash, it tries the lock once and
defers the stat write when the lock is busy.
No terminal prompt or network operation may run under this lock; prompt
confirmation and external observations precede it, followed by a refreshed
state check before appending. Local git reads needed to recheck evidence
remain inside the short write transaction.

Git worktree observations (including hand-off status) and merge-conflict
inspection may execute configured clean filters or merge drivers. Run those
before acquiring the journal lock. A repository capture compares two full
observations. On a `changed-during-capture` refusal, repeat the whole capture
(up to three more attempts, one second apart) outside that lock. Each attempt
needs two matching observations and, for a preview, an unchanged raw-state
binding. Other observation refusals stop immediately. Exhaustion gives
`repository-unavailable` (precondition, exit 4, retryable), with
`reason: changed-during-capture` and a diagnostic `detail`. Bind the observation
to the raw worktree bytes, index entries and flags, HEAD, effective replacement-ref mappings,
operation marker, effective Git config and attributes; recheck those inputs
under the lock without invoking helpers. Replacement mappings include both
original and replacement object IDs in Git's selected namespace, independent
of loose or packed ref storage.
Conflict claims also recheck the local default ref/commit and the refreshed
hand-off identity and head. Changed inputs refuse stale evidence with a retry
message rather than recording it. Raw validation disables filesystem monitors
and lazy fetching. A changed raw-state recheck under the lock also refuses with that reason.
A keyed check or hand-off retry looks up its original result before running helpers and repeats that lookup under the write lock.

`epic validation verify` serializes its project-scoped retry key with a
separate OS operation lock before reading the retry result or running checks.
Overlapping identical requests run the checks once and return the same result
and Event. A conflicting request with the same key is checked after the
first finishes. This lock holds no journal lock while checks execute; process
exit releases it, and a completed keyed result remains canonical.

For a keyed mutation, the request digest covers the closed input object as
written, plus the operation, project ID and resolved Actor components already
used by its family. Optional members enter the digest only when supplied. Values
observed by fid, including repository state and Source digests, do not enter
the request digest. A same-key replay returns the original result before any
observation. Each keyed mutation also records a `sha256:` digest of the
canonical JSON value for every top-level public input name and `--actor`.
Flag names include `--`; positional names follow the leaf's `Use` line.
An `idempotency-conflict` JSON details object contains the operation scope,
key, stored and supplied request digests, and `differing_fields`: the sorted,
unique, nonempty names whose field digest or presence differs. The conflict
appends no Event.

Validation failure appends nothing. A projection failure after append is a
detectable catch-up state and never a reason to append a duplicate Event.

### Checks (RESET 1.5a5–1.5a6)

`fid check <name>... --hold <id> --actor <a> --idempotency-key <k>` executes
trusted `[checks.<name>]` definitions at the worktree root, in name order,
dropping duplicates. With no names it selects the required checks at the higher
of the task's lane and the committed changed-path floor, without changing the
task's lane,
filtering `when_changed` against committed files since the freshly computed
merge-base with local `origin/<default>`. Deletions and both rename paths
count; absent or empty `when_changed` always requires the check. Unknown names
are refused before execution, with the unknown name as `value` and the sorted
defined names in `allowed`. A named check executes even if the lane does not
require it. Explicit names do not need a comparison. An unavailable base
refuses as `comparison-unavailable`; fid never fetches.

The task must be `in_progress`, with a lane and this actor's exact current hold
in this worktree. Missing lane checks refuse as `checks-not-configured`; an
explicit empty set permits named checks. Unreadable policy gives
`policy-unavailable`. A changed effective digest records a policy snapshot.
Missing `[review] test_adequacy` does not stop check. An empty required set
records a completed request with no starts or results; text says
`✓ No checks required for Standard` (using the lane selected for this check), JSON has
`{task_id, checks: []}` and the completion Event, and the exit is 0. Retry
returns that same recorded response even if policy or the comparison changes.
When a floor raises the selected lane, the check start and stored retry
response retain the comparison's `changed_path_bytes` as base64 bytes, so journal
admission can recompute that selection even for unsupported Git names. The
same rule admits a configured higher lane when the planned lane is not set
up. Automatic update-repair checks also retain their expanded policy path set
when the lane stays Assured. Explicitly named checks keep the existing lane and
need no comparison.
Before recording each start, fid takes one of the ledger's check slots,
controlled by user config `[checks] max_parallel` (default 1; config spec
section 2.2). Task checks and `epic validation verify` share these slots.
Waiting holds no journal write lock and has no timeout of its own; the check's
`started_at` and timeout begin after acquiring a slot. Ctrl-C while waiting
ends the wait without recording a start. In text mode each wait prints one
warning line to stderr, naming the waiting task/check/worktree and every slot
holder's task, check, worktree and since time. It starts with `⚠` and uses
the warning role with stderr's own terminal colour setting. The full escaped
wait message stays on that single line, including when it exceeds the width,
preserving the existing wait-output contract. In `--json` mode no wait line is emitted:
success remains one envelope on stdout and failure one envelope on stderr,
preserving `fid-cli.v2`. JSON callers see waits through `fid status`'s optional
`result.waiting_checks` field. A slot stays held until the check's process
group has stopped. A guardian shares the slot lock and watches the invoking
fid through a pipe; if fid dies, the guardian kills the check group before
releasing its lock. Targeted tests outside fid take no slot.

The start is durable before spawning. The write lock is released while the
child executes; process identity is recorded as soon as known. Every five
minutes the command renews its exact hold, one Event each. A refused renewal
kills the process group, records `ownership-lost`, starts no later names, and
returns `hold-not-current`. Timeout also kills the process group, without the
old executor's ten-minute cap.

On a terminal, output streams with controls escaped (line feeds retained).
`--json` captures output and emits exactly one final envelope:

```json
{"contract_version":"fid-cli.v2","ok":true,"operation":"check.execute","result":{"task_id":"FID-9f13aa","checks":[{"id":"CHK-100001","name":"test","outcome":"passed","exit_code":0,"counts":true,"reasons":[],"artifact_ids":[],"last_output_line":"PASS"}]},"event":{"id":"EVT-100004","occurred_at":"2026-11-14T09:05:00Z"}}
```

Human output announces `● Checking test…`, then `✓ test passed · counts for
hand-off`, `✗ test failed`, or `⚠ test passed, but doesn't count: the tree had
uncommitted changes`. Other reasons read `the tree changed`, `ownership was
lost` and `a listed file wasn't kept`. An unavailable end observation reads
`the repository could not be observed`. Progress uses the normal role; results
use the success, error or warning role respectively. Each retained file adds
`  Kept <path>`. Progress, results and kept-file details wrap at stdout's
resolved width with two-space continuations; a complete escaped path stays
together even when it contains spaces or exceeds the width. Unfinished-check
warnings retain one `⚠` and use the warning role on stdout. The empty-set
receipt uses the success role. These items never page. Nonterminal output
and nonempty `NO_COLOR` omit colour; width falls back to 72 without a known
terminal size, and terminal widths have a floor of 53 and no upper cap.
Child output keeps its existing escaping and terminal-only streaming,
without layout or semantic colour added to the child's bytes.
Ordinary unsuccessful checks do not stop later names. All passing and counting
returns 0; any unsuccessful outcome returns 8; all passed but some do not count
returns 4. Failure envelopes have no `result`, and ordinary check failures
name the relevant check IDs. If capture of the end observation fails with
`changed-during-capture`, record the actual child outcome and output with
no end-tree observation, `counts: false` and qualification reason
`tree-unavailable`. Its end tree uses empty `head` and `tree`, false
`dirty` and null `dirty_digest` to represent the unavailable observation.
Close the request, stop later names and return retryable
`repository-unavailable` with the capture reason and original diagnostic detail.
A capture refusal before
a later check starts also closes the request; a refusal before the first
start records no check. Replaying a closed request with the same key returns
the original refusal. Retry execution once with a fresh key, as specified
in the loop contract.
Success summaries include `last_output_line`, the last non-blank retained line
or `""` for empty or blank output. It skips the inserted omission marker and
falls back to the retained head when the tail is blank. For `check-unsuccessful`
and `check-not-qualified`, `error.details.checks` includes every completed
check's `id`, `name`, `outcome` and `last_output_line`. These fields are additive in
`fid-cli.v2`; same-key retries derive them from the original receipts.
The [loop contract](LOOP_CONTRACT.md) describes the bounded excerpt's head,
omission marker and tail.

`show` adds `result.checks` (an array, empty when absent), each
`{name, start, process, result, required, satisfied}`, in name order. It selects
each name's latest finished result on HEAD's tree with the current definition,
or its latest historical result if none matches, plus every unfinished start.
A required check without a task record has null start, process and result.
Start contains ID, task, hold, actor, name, resolved
definition/digest, environment-value digest, policy snapshot sequence, time,
HEAD/tree/dirty observation and the owning fid process. Process identity has
machine, separate boot ID (empty on other Unix systems), PID and start identity.
Linux machine identity uses `/etc/machine-id`, falling back to the hostname.
Result contains finish time, outcome (`passed`,
`failed`, `timed-out`, `cancelled`, `spawn-failed`, `signaled`), nullable exit
code/signal, second tree observation, bounded output digest/excerpt/total byte
count/truncation, resolved executable/digest/platform/fid version, kept and
refused files, `counts` and `reasons`. Qualification requires success, a clean
unchanged tree, current ownership at completion and every listed file kept.
Reasons are `tree-dirty`, `tree-changed`, `tree-unavailable`, `ownership-lost`,
`artifact-not-kept`. For `tree-unavailable`, the second tree observation uses
the empty end-tree representation described above.

Show's text adds, for example:

```text
  Checks      ✓ lint passed at 10:05 · required · counts on HEAD
              ○ test required · not checked yet
```

`satisfied` describes the check's counting pass on HEAD, independently of
whether the lane requires it. A newer unfinished start does not erase a
finished pass. It is null if policy or the current definition is unknown.
`required` is null when policy is unavailable or the lane's `checks` key is
missing. If the base cannot be found, only conditional lane checks have null
required; unconditional lane checks remain true. Checks outside a configured
lane's list are false. Unknown is never represented as false.

`result.checks_base` is the base commit used, null when unavailable or not
needed (no conditional lane checks). `result.warnings` is always an array,
empty when healthy. Show never refuses because Checks cannot be evaluated:
it uses status's warning shape (`kind`, `summary`, `next_action` and that
kind's details). Policy-unavailable carries nullable ref and commit plus
problem; checks-not-configured carries the lowercase lanes list;
comparison-unavailable carries nullable ref and problem. Text adds one `⚠`
line under Checks, wrapping as needed, explaining why fid cannot tell. Show
never writes a policy snapshot.

A same-key repeat returns the original response without spawning. A keyed
request cut off before completion gives `check-incomplete` without a result.
Before a fresh check, unfinished starts on the task are inspected by machine,
boot, PID and start identity. On the same machine, an earlier Linux boot proves
the process stopped. A different or uninspectable machine still refuses.
A stopped process permits execution, with human warning
`⚠ CHK-100001 never finished; its process has stopped`; a live one refuses as
`check-still-running`, suggesting waiting or stopping its PID and trying again.
The old start remains unfinished in either case.

| Code | Category / exit | Exact detail keys |
|---|---|---|
| `checks-not-configured` | precondition / 4 | `lane` (string) |
| `comparison-unavailable` | precondition / 4 | `ref` (nullable string), `problem` (string) |
| `checks-unsatisfied` | precondition / 4 | `checks`, `latest_result_ids` (string arrays; used by hand-off from 1.5a7) |
| `check-unsuccessful` | gate-unsuccessful / 8 | `check_ids`, `outcomes` (string arrays, unsuccessful checks only); optional `checks` (objects with `id`, `name`, `outcome`, `last_output_line`, all strings) |
| `check-not-qualified` | precondition / 4 | `check_ids`, `reasons` (string arrays); optional `checks` (same shape as above) |
| `check-still-running` | conflict / 4 | `check_id` (string), `pid` (integer) |
| `check-incomplete` | conflict / 4 | `check_ids` (string array) |
| `repository-unavailable` | precondition / 4 | `reason` (`changed-during-capture`), `detail` (string) |

The repository-unavailable refusal is retryable and has a null subject.
The other codes in this table are non-retryable and have an issue subject naming the task.
`checks-not-configured` suggests `add checks to [lanes.<lane>], then merge
.fid.toml and git fetch`. `check-still-running` suggests `wait for it to finish,
or stop pid <pid>, then check again`.

The shared required-check evaluator chooses the latest finished result in
journal order for each task, tree and definition digest. A later failure
replaces an earlier pass; a newer unfinished start does not. Other tasks'
results never count. Hand-off and done use this same evaluator with their
respective required sets and policy definitions. For example:

```text
error: test failed on this tree after passing; check it again before hand-off
reason: checks-unsatisfied; checks=test, latest_result_ids=CHK-100002
```

## 5. Typed Failure Codes

The current closed failure-code set is:

```text
already-held
archive-invalid
authority-denied
capability-unavailable
check-incomplete
check-not-qualified
check-still-running
check-unsuccessful
checks-not-configured
checks-unsatisfied
comparison-unavailable
dependency-cycle
duplicate-entity
hierarchy-invalid
hold-not-current
idempotency-conflict
import-target-conflict
internal-error
invalid-argument
issue-not-found
journal-replay-stopped
label-not-found
lane-not-set
link-not-found
lock-unavailable
missing-sequence
not-waiting
operation-unavailable
policy-unavailable
project-already-initialized
project-not-found
projection-divergence
projection-failed
repository-unavailable
result-limit-exceeded
state-conflict
test-paths-not-configured
transition-not-permitted
tree-dirty
unsupported-kind
unsupported-relation
worktree-busy
```

Kernel-only failure codes are withdrawn with their last command producer in
RESET 1.5c2. `cli.RegisteredCodes` includes `idempotency-conflict`, covered
by the registered-code process pairs. It retains category `conflict`, exit 4,
`retryable: false`, a null subject and the closed details `operation_scope`,
`idempotency_key`, `stored_request_digest`, `supplied_request_digest` and
`differing_fields`.

Replay, rebuild and catch-up distinguish journal pre-scan failures from
projection failures. Lines that do not parse or fail the pre-scan keep
`journal-replay-stopped`. An error while projecting a well-formed Event,
including a current or legacy prior/precondition conflict, returns
`projection-failed`: category `integrity`, exit 6, `retryable: false`,
null subject, and exactly `{journal_file, line, event_id}`. The file is the
absolute journal path, the line is its physical one-based line (including
blank lines), and the Event ID is non-null. The underlying projection error
is preserved as the diagnostic cause. This addition keeps `fid-cli.v2`.
Human output follows the shared failure format, for example:

```text
error: projection failed
reason: projection-failed; event_id=EVT-20260605-000002, journal_file=/tmp/project/.git/fid/journal/2026-06-05.jsonl, line=4
```

RESET 1.5a2 adds these closed conflict codes, exit 4, all
`retryable: false`, with subject type `issue` naming the task:

| Code | Exact detail keys |
|---|---|
| `hold-not-current` | `hold_id`, `reason` (`not-found`, `ended`, `expired`, `actor-mismatch`, `worktree-mismatch`) |
| `worktree-busy` | `task_id`, `worktree` |
| `already-held` | `hold_id` |
| `not-waiting` (1.5a3) | `task_id` |

`not-waiting` text is `error: FID-77aa01 isn't waiting for an answer`,
then `reason: not-waiting; task_id=FID-77aa01`. It shares the conflict
category, exit 4, non-retryable status and task subject above.

An unknown hold cannot name its task, so its subject's ID is null. A
`hold-not-current` human failure adds `next: fid next`. The old session's
heartbeat and park after takeover refuse with reason `ended`. None of
these refusals appends an Event.

RESET 1.5a4 adds `lane-not-set`: precondition, exit 4, not retryable,
subject type `issue` naming the task, exact detail key `task_id` (string).
Its repair command is `fid issue update <task> --lane
<routine|standard|assured> --actor <actor>`, as shown with `fid start` above.

RESET 1.5a1 adds the following closed code (Mark, 14 November 2026):

| Code | Category / exit | Subject | Exact detail keys |
|---|---|---|---|
| `policy-unavailable` | precondition / 4 | null | `problem` (string), `ref` (string or null), `commit` (string or null) |

It is not retryable. It replaces the previous `invalid-argument` mapping
for both an origin without a known default branch and invalid or
unreadable `.fid.toml` on origin. `problem` describes what failed;
`ref` and `commit` identify the source read when known (for example
`origin/main` and its commit), otherwise null. Human failures use the
renderer’s `error:` and `reason:` lines, followed by `next:` with
`git remote set-head origin <branch>` for an unknown default, or
`fix .fid.toml on the default branch, merge it and git fetch` for an
invalid or unreadable policy file. Status reports this as a warning
instead of refusing.

If running `git remote` itself fails, the same code has
`problem: "couldn't list git remotes: <error>"`, null `ref` and `commit`,
and the human `next:` action is `check the repository: git remote -v`.
Status shows the same policy-unavailable warning and repair action. This
case was decided by the orchestrator under Mark's delegation for the 1.5a
series on 14 November 2026.

## 6. Removed Commands

The following kernel terms are **retired under ADR-0014**, including their
old schemas and lifecycles. They are not alternative names for current records.

| Retired term | Current contract |
|---|---|
| Concern | No Concern entity or Issue Concern fields. Use review findings and discovered Issues. |
| Activation / Kit Activation | Policy snapshot from trusted local origin policy; no kit/backend activation protocol. |
| Envelope / Work Envelope / Envelope Revision | Removed execution contract chain. Work uses tasks, holds and hand-offs. **Response Envelope** in section 2 remains the JSON transport wrapper. |
| Gate / Gate Definition / Gate Definition Registration | Named policy checks replace registered execution entities. Ordinary completion “gates” below mean evidence requirements, not kernel Gate records. |
| Obligation | No durable Obligation entity. The shared completion evaluator reads receipts directly. |
| Attention Item | No Attention entity. `status` derives NEEDS YOU items from current facts. |
| `fid ready` | Removed command; `fid next` selects work with dependencies, and `fid status` shows the board. |

The supported baseline contains no:

```text
fid dev ...
fid policy ...
fid role ...
fid escalation ...
fid triage ...
fid tl ...
fid qa-plan ...
fid contract ...
fid template ...
fid board
fid search
fid merge --journal
fid event revert
```

RESET 1.5c2 also removes these entire command families:

```text
activation attention capabilities claim concern decision deviation envelope
evidence finding gate human-outcome ready receipt requirement resume review
run stats stop workflow
```

Except for `review` (the lean record/list/post contract) and
`finding` (close, answer and defer), each is an unknown root command (`operation-unavailable`,
exit 2), with the known path `fid` as its operation and sorted current
alternatives. The retired review schema, Event and tables stay refused;
review delivery is implemented in RESET 2.1c. There is no `fid admin`. Issue Concern
fields, the `issue list --has-concerns` filter, requirement/decision reference
callers and execution-chain transition guards are removed. `fid next`
replaces `ready`. `sql` and `journal inspect` remain diagnostics.

## 7. Purpose-Built Human Rendering

`fid status` and `fid show` (section 3) render text and JSON from one
result, using fid's display package. `status` and `show` alone use the
terminal pager described above.

### Human output house style

Mark decided this shared contract on **2026-12-18** for the CLI house-style
epic FID-03f1aa, adopting the
[output audit's proposed house style](../audits/cli-output.md#proposed-house-style)
with the decisions below. The per-command sections describe how each
command uses this style.

Human presentation preserves JSON, exit codes, output streams, gate results,
evidence selection and ordering, and action authority. It must retain the
evidence a command shows. Escape controls before layout and colour, including
in user titles, paths, reasons and child output, using section 8's escaping
rules. Use the shared `internal/display` helpers and semantic roles.

#### Boxes, receipts and headings

- **Boxes.** Views combining several sections use a rounded box: `status`,
  `show`, `next`, `review list`, `epic report`, and the decision previews of `approve`,
  `waive` and `epic approve`. Simple lists use aligned rows without a frame.
- **Receipts.** A successful write has one summary line,
  `✓ <Verb> <ID> · <useful result>`, with a capitalised past-tense verb and
  the success role. Multiple objects get one receipt each. Include what the
  caller needs: a validation's ID and claim, a new task's ID, a review's
  verdict or a hand-off's PR. Keep changed fields, before/after values and
  exact recorded values as indented detail lines when needed, including
  exact token integers and full recorded references. Receipts are unboxed
  and have no routine next command.
- **Headings.** Use the header role for the view title, uppercase section
  headings and the label role for row labels. Sections and body text have
  two-space indentation; continuations align under their own text. Separate
  sections with blank lines. Put today's local `YYYY-MM-DD` in the border
  when useful; `show` keeps the ID and kind in its border.

#### IDs, values, times, roles and symbols

- **IDs and values.** Identifiers use the ID role wherever they appear.
  Never cut an ID, fingerprint, command argument or structured path. Human
  states use `display.StateText`: `to do`, `in progress`, `in review`.
  Lanes read `Routine`, `Standard`, `Assured`. Separate facts with `·` and
  changed states or objects with `→`. Quote user titles embedded in receipts.
- **Times.** Use `display.Clock`: local `HH:MM` today and
  `YYYY-MM-DD HH:MM` on other days. Keep a date and its time together when
  wrapping. View dates use `YYYY-MM-DD`. Keep relative backup ages and the
  merged detail's explicit full date/time in their existing useful forms.
- **Roles.** Header is bold, ID cyan, error red, warning yellow, success
  green, muted dim and label magenta; normal text is uncoloured. Use semantic
  roles rather than literal ANSI. Label names use the semantic label role;
  a label's stored colour stays data and does not override that role.
- **Symbols.** `✓` means succeeded or completed; `✗` means refusal, error
  or a cancelled state; `⚠` warning; `●` started; `○` unstarted or empty;
  `◆` epic; `→` next action. Cancelled-state rows are muted; successful
  cancellation receipts use success, and refusals use error. Keep words
  alongside marks so colour alone never carries meaning.

#### Refusals, warnings and next steps

- **Refusals.** Use an unboxed block on stderr, in the error role on a
  terminal, with an indented reason and an indented action when known:

  ```text
  ✗ error: <summary>
    reason: <code>; <evidence>
    → <action>
  ```

  Keep typed reason codes visible. Preserve the existing message and reason
  budgets from section 8 before wrapping; wrapping adds no further cut.
  The silent missing-positional failures of `sql` and `journal inspect`
  become visible refusals, keeping their exit status.
- **Warnings.** Use unboxed `⚠ <summary>` in the warning role, with an
  optional indented `→ <action>`. Use the same shape for a warning inside
  a box. Preserve its current stream, including stderr for journal-change
  warnings. Pending delivery remains a warning on a successful canonical
  write.
- **Next steps.** Give each independent action one first-line `→`, indented
  under its item; continuations align with the command text. Use public CLI
  spellings and concrete IDs when available. Explain alternatives in prose
  and show each command separately, so alternatives do not become one
  copyable shell command.
- **Cancelled confirmations.** A declined prompt prints muted
  `○ … cancelled; nothing recorded` on stderr, exits 0 and records nothing.

#### Width, wrapping, colour and paging

- **Width.** Each destination uses its own terminal: stdout for stdout
  output, stderr for refusals, warnings and previews written there. Reuse
  FID-cb1a65's resolved width and **53-column floor**, with no upper cap.
  A nonterminal destination or unknown size uses the **72-column** default.
  Command adapters resolve width and pass it to renderers.
- **Wrapping.** Prose wraps at spaces with `display.Wrap`. Keep structured
  paths whole, including spaces, by supplying literal spans. Commands use
  `display.WrapCommand`, keeping flags with their values and ending each
  broken line with ` \` so it remains a shell continuation. Issue titles
  wrap in full at words with `display.WrapTitle`, breaking overlong words
  at rune boundaries and keeping escapes whole. Titles in list and reference
  rows continue under their first character. Long indivisible prose words,
  paths and title escapes may exceed the width. Never silently cut
  evidence; retain the existing bounded refusal construction above.
  Dead-lock recovery guidance is a typed literal span: keep its embedded
  quoted shell command intact, including substitutions for unsafe path bytes.
- **Nonterminal and `NO_COLOR`.** Emit no ANSI when the destination is not
  a terminal or `NO_COLOR` is nonempty. An empty `NO_COLOR` keeps automatic
  terminal colour. Keep Unicode symbols, borders and useful text in pipes;
  `NO_COLOR` removes colour only. There is no pager off terminal.
- **Pager.** Long reads taller than the terminal page, including lists and
  `review list`, as `status` and `show` do. Use `$PAGER` when set and `less`
  otherwise; an empty `$PAGER` or `cat` disables paging. Set `LESS=FRX` only
  when `LESS` is unset, and print directly if the pager is unavailable.
  Receipts and check progress stay unpaged. Confirmation previews never
  page, keeping the typed-ID prompt visible.

Display width currently counts one column per rune, excluding ANSI, rather
than Unicode grapheme or terminal-cell width. FID-e48398 owns wide-character
support; this style adds no width dependency.

#### Help, empty lists and data output

- **Help.** One-line command and flag descriptions are imperative, sentence
  case and have no final full stop. Long help uses full sentences and
  punctuation. Actions, inputs and examples use actual command spellings.
  Preserve the settled root help groups and Cobra layout.
- **Empty lists.** An empty successful human list prints one muted `○`
  line naming what is empty, such as `○ No labels` or
  `○ No matching issues`. Add an action only when one is useful.
- **Data exceptions.** `sql` and `journal inspect` keep raw JSON for this
  series; their refusals adopt the style above. Completion scripts, input
  templates (`--example`) and `--version` keep their existing form, without
  decorative receipts, wrapping or paging.

## 8. Input, grammar and failure rendering

The retained command tree, descriptors and failure registry define the
current CLI surface. Earlier Phase 21–24 kernel leaf contracts are withdrawn
by ADR-0014. The remaining shared input and transport rules follow.

Task 9a delivers grammar failures before workspace resolution on every live
leaf except the Human-only `journal inspect` and `sql` diagnostics. Each is
`invalid-argument`, category `invalid-input`, not retryable, exit 2, subject
null, with the leaf's operation ID and these exact details:

| Class | `argument` | `value` | `allowed` | Message source |
|---|---|---|---|---|
| Unknown flag | full spelling (`--bogus` or `-x`) | full spelling | sorted local long flags, excluding `--help`, `--json`, `--project`; `[]` at root/groups | pflag's detecting text |
| Missing required flag | `--<name>` | null | `["--<name>"]` | `--<name> is required` |
| Malformed flag value, missing value, or value outside its domain | `--<name>` | full supplied value, or null when missing | declared domain | pflag's detecting text; domain checks use `invalid argument "<value>" for "--<name>" flag` |
| Wrong positional count | `arguments` | first extra argument, or null when missing | positional spellings from `Use`, or `["no arguments"]` | Cobra's argument-count text; a no-argument leaf uses `<path without fid> accepts no arguments` |

Flag domains are declared by leaf and spelling in `cmd/fid/flag_domains.go`
and `cmd/fid/flag_domain_text.go`
from the newest Phase 21–24 contract row. Both parsing and the malformed-value
corpus use that declaration. Enumerations are sorted bytewise, integer ranges
use `"<lo>..<hi>"`, patterns retain the contract spelling (including
`<type>:<id>`), and other domains use the pflag type name. Free text missing a
value therefore has `allowed:["string"]`. Range checks retain pflag's integer
syntax; the string `--expected-revision` retains its decimal-only constraint.
The declarations cover limits, priorities, sequence, ordinal, version,
expected revision, all leaf booleans including `--example`, and closed string
values for issue, link and activity filters.
Inherited title, AC text, description, colour and label bounds retain Phase
20’s byte limits and trimming. Opaque IDs and workflow states use the printable Unicode scalar domain;
Actor flags use typed identities.
`issue update --labels=` retains its explicit empty-list clearing behavior.
Cross-flag relationships keep their existing domain checks. Idempotency keys
and standalone Actor flags retain their accepted text constraints. Input
shapes and domain-package validation remain governed by their slice contracts.

An unknown word at the root or any group returns `operation-unavailable`,
category `invalid-input`, not retryable, exit 2, subject null, and
`{argument:"command",value:<full word>,allowed:<sorted help subcommands>}`.
Its envelope operation is the known dotted path (`fid`, `artifact`, `issue.ac`),
and its message source is `unknown command "<word>" for "<CommandPath>"`
without suggestions. The root alternatives include `help` and `completion`;
those generated commands have no operation ID. A group without a word keeps
its Human help on stdout and exit 0. An extra word on a leaf is a positional
failure.

All these message sources pass through the shared `internal/cli` construction:
escape LF/CR/TAB as `\n`, `\r`, `\t`, and other control (Cc) and format
(Cf) characters as `\uXXXX` or `\UXXXXXXXX` above U+FFFF, preserving existing
Go `%q` escapes, then count Unicode scalars.
Up to 512 scalars remains intact; longer text retains the first 511 plus `…`,
dropping any escape crossing the cut whole, without padding. Count before JSON
serialization and without the Human label or terminator. This precedence can
shorten the specified source text; details always preserve the full spelling
or value. Human stderr uses `✗ error: <final JSON message>` and an indented
`reason: <code>` with key details, followed by an indented `→` action only
when the shared failure hint table supplies one. Grammar failures retain
exit 2. The reason's `reason: ` label and escaped detail count toward 200
scalars; a longer reason retains 200 plus `…`, dropping an escape crossing
the cut whole. The mark, indentation, ANSI and wrapping do not count toward
these existing budgets. Layout uses stderr's own width and colour settings,
without another cut. Grammar `invalid-argument`
failures on `--input` leaves include the help/template hint; unknown commands
and failures on leaves without `--input` omit it.

Human refusals never name dotted operation identifiers such as
`task.takeover`. For `authority-denied`, the reason line includes only
`actor_id`; `operation`, `required_actions` and `required_capabilities`
remain in the JSON details. Generic `invalid-argument` hints use the CLI
command in human text (for example, `accepted fid issue create input`),
preserving the operation-based hint in JSON. The leak guard derives operation
names from the live command tree and checks text goldens and human refusal
journeys.

```text
✗ error: unknown flag: --bogus
  reason: invalid-argument; argument=--bogus,
          allowed=--actor|--example|--idempotency-key|--input
  → see fid artifact verify --help; template: fid artifact verify
    --example
```

Generic fallback messages use the escaped, bounded domain cause.

A root flag that a stable leaf does not accept fails before workspace access
with `invalid-argument`, exit 2 (DEC-286). For `export import --project`, both
`details.argument` and `details.value` are `--project`; `allowed` contains
`--idempotency-key` and `--repository`, the sorted local long flags excluding
help and root flags. Human stderr is exactly:

```text
✗ error: --project is not available for export import
  reason: invalid-argument; argument=--project,
          allowed=--idempotency-key|--repository
```

This leaf has no `--input`, so it prints no action. The same refusal applies
outside a project and for a nonexistent project path. The `sql` and
`journal inspect` diagnostics use the same human refusal style for root flags,
while retaining their original exit 7 and rejecting the flags before workspace
access, including when `--json` was supplied.

Flag combinations and disagreements between accepted rows and live flag sets
retain their existing behavior (CF-047); task 9a records them in its completion
report. The live tree is the corpus scope. Family request fallbacks remain
available only for their existing non-grammar causes.

`artifact verify` and `review record` use descriptor-generated help, `--example` and closed
structural validation. Help lists field paths, types and required status;
examples use documented field order and two-space indentation. `--example`
works outside a project and refuses combinations in this order: `--json`,
`--project`, `--input`, `--actor`, `--idempotency-key`, then positional
arguments. Unknown or duplicate input fields and missing, null or wrongly
typed `artifact_id` give `invalid-argument` with the exact field path.

*Last updated: 2026-11-22 (RESET 2.1b: accepted work and rework allowances)*

### Session usage (RESET 2.6)

```text
fid usage record --hold <id> --actor <actor> --tool codex|claude --tool-output <file> [--tool-version <text>] --idempotency-key <key>
```

Operation `usage.record` reads an agent stdout file and records one immutable
session receipt. `--tool` selects the parser; `--tool-output` is the raw
stdout file. It has no `--input`, request descriptor or `--example` (Mark,
2026-11-27, PDN-702e34). `--hold` accepts either ID returned by `next --claim`,
build or review. The actor must match that historical session; it may have
ended or lapsed. fid derives the task, model, build/fix/review role and review
stream. The caller cannot assert them. A keyed retry returns the first
receipt; a new key with the same digest for the same session refuses with
`duplicate-entity`. Invalid formats, malformed JSON, missing usage or missing
required counts refuse with `invalid-argument`, without an Event. An unknown
session is `hold-not-current`; a different actor is `authority-denied`.
The success JSON's `usage` object is declared in `LOOP_CONTRACT.md`.

Text: `✓ Recorded 15752 tokens for FID-9f13aa (build)`. The stdout receipt
keeps the exact integer, including zero and large totals; it does not use
the overview's abbreviated counts. It uses the success role and the task
ID's ID role, escapes controls before layout and colour, and wraps at
stdout's resolved width (floor 53, fallback 72) with two-space continuations
and whole IDs. It never pages. Pipes and non-empty `NO_COLOR` suppress colour.

Codex format is `codex exec --json` JSONL. Every completed turn counts.
Claude accepts `claude -p --output-format json`, or stream-json with
`--verbose`, and prefers `modelUsage` over aggregate `usage`. The headline
total includes uncached input, cache reads, cache writes and output.
Reasoning is retained as part of output and never counted twice. The input's
sha256, reported categories and models, normalised counts and parser revision
are kept so another total can be derived later. Claude's stream version has
precedence over `--tool-version`; otherwise that flag is recorded as the
caller's report. Unknown versions remain empty, with a known parser revision.

`fid show <task>` includes a Usage row when records exist: total tokens,
session count, totals by build/fix/review stream and by model. Text token
counts below 1,000 are written as integers; larger counts use decimal SI
prefixes (`k`, `M`, `G`, `T`, `P`, `E`) with three significant figures,
rounding half up: `45184343` reads `45.2M`, `791204` reads `791k`, and
`1000` reads `1.00k`. Rounding can advance the prefix (`999500` reads
`1.00M`). A role whose stream has the same name appears once in text:
`judge`, rather than `judge.judge`. Model names keep their full spelling.
JSON's optional `usage: {total, sessions, by_role, by_model}`, absent with
no usage, retains exact integer counts and existing role keys. Role keys
are `build`, `fix`, `review.primary`, `review.separate`, `judge.judge`; model keys
come from Claude when reported, otherwise from the session's hold. A missing
historical model has the empty key and text says "unknown model". This row
also appears on finished tasks. `fid sql` can query `usage_sessions` for
categories and per-model details. `usage report` compares completed tasks
as described below. There is no budget gate.
The CLI contract stays `fid-cli.v2`, since the additions are additive.

### Token usage report (FID-ca9367)

```text
fid [--project <path>] [--json] usage report [--epic <id>] [--since <date>] [--until <date>]
```

Operation `usage.report` is read-only and offline. Like other reads it refreshes
the derived projection when necessary, without appending an Event. It selects
Issues of kind `task` whose current status is `done`, with a completion receipt
and at least one usage record. A zero-token session still counts. It selects by
the completion receipt's `at` timestamp, converted to UTC; usage-record dates,
merge dates and the task's last-update date do not select the task. Both date
bounds are inclusive UTC days in `YYYY-MM-DD` form. Invalid dates, reversed
bounds and positional arguments refuse with `invalid-argument` (exit 2).
`--epic` filters by the task's current parent; an unmatched epic gives an empty
report. Omitted bounds are unbounded. It makes no policy or GitHub request.

The success envelope has `event: null` and these result fields:

- `filters: {epic, since, until}` echoes the filters, with empty strings for
  omitted values.
- `tasks[]` is ordered by completion time, then ID. Each item contains `id`,
  `lane`, `completed_at` (UTC), `sessions`, `fresh`, `cache_read`, `total`, and
  `by_role`, `by_model` and `by_tool`. Each split is a map whose values contain
  `sessions`, `fresh`, `cache_read` and `total`.
- `summary: {all, by_lane}` compares tasks overall and per observed lane.
  Each comparison contains `tasks`, `median_fresh` and `median_total`.

Fresh tokens are **uncached input plus output**, as decided on 2026-12-16,
item 5. Cache reads are reported separately. Total tokens keep the recorded
definition: uncached input, output, cache reads and cache writes. Reasoning is
already part of output and is never added again. All recorded sessions count,
including fixes, interrupted sessions and judge work; recording a session
after completion does not change which date selects the task.

Role keys retain the existing `show` vocabulary: `build`, `fix`,
`review.primary`, `review.separate`, `judge.judge`. Models use reported
per-model counts, with the parser's hold-model fallback. A multi-model session
contributes one session to each model it used, so model session counts can
sum to more than the task's session count. Tool keys are the recorded format,
`codex` or `claude`. A missing historical model or lane keeps the empty key;
text labels it `unknown model` or `unknown lane`.

Token counts are exact integers. Medians sort **task totals**, average the two
middle values for even samples and preserve exact integer or half-token JSON
numbers even above 2^53. An empty report has `tasks: []`, `by_lane: {}` and
`all: {tasks: 0, median_fresh: null, median_total: null}`. A task whose summed
tokens overflow signed 64-bit counts refuses instead of wrapping.

Text lists the same tasks, splits and lane medians with exact counts, escaping
controls before wrapping to stdout's resolved width. It never pages. This
report counts no person's ledger calls. Its per-task `automatic` flag identifies
recorded automatic merges as described below.

### Recording automatic merge attempts and clearing their stop (FID-2c4cfb)

```sh
fid merge record <task> --handoff <handoff-id> --head <sha> --actor agent:<loop> --attempt <unique-key>
fid merge finish <intent-id> --outcome <merged|refused|unknown> --actor agent:<loop> [--merge-commit <sha>]
fid merge clear --actor human:<person> --reason "<why automatic merges may resume>"
```

All three commands support `--project` and `--json`. `merge record` records
a new attempt immediately before the loop sends an exact-head merge request.
It requires current `merge_readiness.ready: true` for the specified latest
hand-off and head, rechecked under the ledger lock. The loop still checks
GitHub and the default tip immediately before attempting the merge. JSON
operation `merge.record` returns `id`, `task_id`, `handoff_id`, `head`,
`actor`, `at`, `source_ref`, `default_commit`, `policy`, `binding` and
`attempt_key`. A different attempt key gets a new ID. An identical retry
returns the original intent even if readiness has changed. Keys contain
1–128 ASCII letters, digits, underscores or hyphens.

`merge finish` records an ending from the intent's agent. A successful
merge needs the actual merge commit from GitHub. A definitive refusal
records `refused` and an ambiguous or lost reply records `unknown`. An
intent without an ending is also unknown. An unknown ending may later
gain one definitive ending. Exact retries of either ending return the
original receipt. Contradictory definitive endings refuse. JSON operation
`merge.finish` returns `id`, `intent_id`, `outcome`, `merge_commit`,
`actor` and `at`. The merge commit is empty for refused and unknown.
These commands never contact GitHub. Neither takes an idempotency key.

A new observed merge initially records its attribution from the preceding
attempts. Only a confirmed successful attempt matching the hand-off, head
and merge commit counts as automatic. An unresolved matching attempt
makes it unclear. Otherwise it is manual. Reobserving the merge returns
the same observation ID with the current attribution and appends no
duplicate. Later outcome evidence refines the views without changing the
original observation. Historical observations replay with their original
classification. New observations never supply a person's MERGE decision,
and without an explicit approval or HOLD the judge stays sealed.

MERGED entries in `status`, the in-review `merge` and completed
`completion.merge_observation` in `show`, and the completed tasks in
`usage report` expose `attribution: automatic|manual|unclear`. Text labels the
three cases. The existing `automatic` flag is true for automatic merges.
An automatically attributed merge observation or completed merge view
also names `intent_id` to identify the loop's actor.

Failed CI recorded on an automatic or unclear merge's merge commit stops automatic
merges project-wide. While stopped, every applicable `merge_readiness` includes
`automatic-merges-stopped` as its first missing condition, and `merge record`
refuses. `status` adds a NEEDS YOU item with kind `automatic-merges-stopped`,
no task subject, a summary naming the failed CI result and the full next action
`fid merge clear --actor human:mark --reason "<why automatic merges may resume>"`.
`merge clear` requires a person and a nonblank reason. JSON operation
`merge.clear` returns `id`, `stop_id`, `actor`, `reason` and `at`. Agents are
refused with `authority-denied`; a blank reason is `invalid-argument`.
Clearing with no active stop refuses. Clearing is recorded, covers all stops
through the current one, and does not erase any CI result or merge attribution.
A later newly recorded red result stops merges again. Success does not clear
it. No merge command accepts a command retry key. Invalid hand-off/head or
readiness is `invalid-argument`; ordinary ledger/repository failures retain
their existing codes.

`usage report` reads attribution from the completion's named observation
and any subsequent outcome for its attempt. Token totals and medians still
include all completed tasks with usage. These are additive `fid-cli.v2`
fields.


### Stops in a pre-approved run (FID-1bb7e4)

The first judge HOLD on a run task returns the task to its builder in the
judge's Event. `next` returns the judge's reason under `judge_rework` and
`review list` retains the visible call. The second HOLD on the same task in
the same run stops work, even if the loop restarted or the plan was confirmed
again. An ordinary shadow judge round retains its existing behaviour.

A task that changes a protected path stops the run. The first version also
returns a task that changes a file defining a check, using `check_path_rework`
with the restricted path and the returned hand-off. A second such hand-off
stops the run. The frozen check policy and both branch policies supply the
restrictions.

The loop's `merge epic-verify` checks the default branch's push CI before
selecting work. `merge epic-update` checks the source before creating update
work, and `merge epic-record` repeats this check before recording either a
task or clean update merge attempt. A completed non-green observation stops
the run until a person records `fid merge clear --actor human:<name> --reason <why>`. A green
rerun or changed tip cannot clear a recorded failure. Missing, pending or
malformed observations cannot become failed-CI receipts. A retry still needs
green CI before sending any merge. A positively identified unaccounted commit,
merge or retargeted PR is recorded as a history stop. The history scan and
each exact PR read apply the same rule to validated PR facts. Concurrent CI
and history stops are retained independently, and clearing CI leaves the
history stop in force. Run-owned repair tasks use the same stop rules, with
protected-path checks applied to their recorded edits and conflict paths.
A confirmed update conflict on a restricted path or an approved plan
document records a stop with the inspected tips, automatic merge tree and
conflict paths. A repair hand-off editing an approved plan document also
stops the run. Both stops require a person's withdrawal.
A person's withdrawal ends the run's permission, including while a stop is
open.

`fid status` includes the run's stop and the action needed to resolve it in
`needs_you` and in the optional `epic_run.stop` object. Questions can be
answered with the existing answer command and caps raised with `rework allow`.
A plan edit still requires the plan confirmation. A second judge HOLD or
unaccounted history requires a person's resolution and withdrawal of the run.
