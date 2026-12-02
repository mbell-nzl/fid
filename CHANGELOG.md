# Changelog

All notable changes to fid are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.2.0] - 2026-12-02

fid is now a local-first work ledger with receipts for agent-written code.
The [reset](docs/adr/0013-reset-fid-to-a-ledger-with-receipts.md) replaces the
V1 workflow with a lean core that records evidence, independent reviews and
approvals, and refuses completion until the task's lane requirements are met.

### Added

- [`fid status` and `fid show`](docs/specs/06_DESIGN_PLAN_CLI.md#project-and-ledger) show work, decisions needed, recent merges, backup health and completion receipts.
- [`fid next` and holds](docs/specs/06_DESIGN_PLAN_CLI.md#issue-tracker) reserve work atomically across worktrees, with heartbeats, interruption, resume and a person's takeover.
- [`fid check`](docs/specs/06_DESIGN_PLAN_CLI.md#checks-reset-15a515a6) runs the lane's required checks and retains results and Artifacts bound to the checked tree.
- Independent [reviews and findings](docs/specs/06_DESIGN_PLAN_CLI.md#review-rounds-reset-16d), a [shadow merge judge](docs/specs/06_DESIGN_PLAN_CLI.md#shadow-merge-judge-and-person-hold-reset-25b), and [person approvals](docs/specs/06_DESIGN_PLAN_CLI.md#approval-reset-16g) bind to the change's fingerprint.
- [`fid done`](docs/specs/06_DESIGN_PLAN_CLI.md#completion-and-reconciliation-reset-16i16k) requires the lane's evidence, a confirmed PR merge and green CI on the merge commit.
- [Epic approval and validations](docs/specs/06_DESIGN_PLAN_CLI.md#epic-approval-and-validations-reset-31a) record the person's approved plan and check, review or human validation results, with recipes for human checks.
- [`fid backup` and `fid restore`](docs/specs/06_DESIGN_PLAN_CLI.md#project-and-ledger) keep git-backed backups and restore from the journal, checking member digests; each kept Artifact is capped at 50 MiB.
- [`fid usage record`](docs/specs/06_DESIGN_PLAN_CLI.md#session-usage-reset-26) captures Codex and Claude session tokens, with task totals in `fid show`.
- The [default loop](loops/README.md) builds, resumes and reworks tasks and runs review and judge sessions through the versioned [`fid-cli.v2` contract](docs/specs/LOOP_CONTRACT.md), with heartbeat, interruption handling and backup after each task.

### Changed

- The journal uses Event-v2 records for actor provenance, aggregate sequencing,
  idempotency and repository context; SQLite remains a derived projection.
- The ledger lives under `$(git rev-parse --git-common-dir)/fid/`, shared by
  every worktree and kept out of the source repository's tracked files.
- Project policy comes from `.fid.toml` on the locally available
  `origin/<default branch>`, with built-in defaults; fid never fetches it.
- Migration `0046_baseline` replaces the 45 development migrations. Older
  projections rebuild from their journals; future migrations build on this
  baseline, and every later fid must keep reading journals written since it.

### Removed

- The V1 kernel and workflow commands, including `fid ready` and the whole of
  `fid workflow`, following [ADR-0014's clean cut](docs/adr/0014-build-the-golden-path-on-a-lean-core.md).
- The V1 phase and workflow docs, archived in RESET task 0.5. v0.1.0 ledgers
  are not read, and there is no converter.

### Compatibility

- From v0.2.0, backups must restore with every later fid by rebuilding the
  projection from the canonical journal.
- Archives from a newer fid are refused; upgrade fid to restore them. The V1
  clean cut remains in force.

## [0.1.0] - 2026-07-18

First release of fid — the Core Issue Layer. Delivered across Phases 0–17 and
closed for early dogfood (DEC-057). The journal is the source of truth and is
committed to git; the SQLite database is a derived, gitignored projection with
no daemon. Static binary ~12.3 MiB (target < 30 MB).

### Added

**Persistence foundation**
- `.fid/` workspace layout with canonical `config.toml` and `pricing.toml`; the
  `fid.sqlite` projection is gitignored.
- SQLite schema via `golang-migrate`, with validation triggers as an
  application-layer backstop and required pragmas (`foreign_keys`,
  `recursive_triggers`).
- Append-only JSONL journal (`event_schema` v1) with a checkout-scoped
  write/projection lock; one logical write is one event and the journal append
  is the commit point.
- Journal replayer with versioned upgraders, corruption detection (malformed
  trailing lines reported, not skipped), logical-conflict precondition errors,
  and startup catch-up when the DB is behind or missing.
- `fid init` (seeds the 7 default roles via `project.initialized`, `--prefix`),
  `fid rebuild` (deterministic sub-second replay into a fresh DB).
- Entity ID generation (`<PREFIX>-<hash>`) with progressive length scaling and
  collision retry.
- Output format engine — JSON (default), TOON, Markdown, YAML — via `--format`
  on read commands.

**Issue lifecycle**
- `fid issue create` / `get` / `list` / `update` / `transition`, with kind
  hierarchy (epic / task / subtask), owner/priority/sequence/label/estimate
  fields, `--section` on-demand markdown, and the enriched read model
  (`issues_enriched`).
- Epic metadata with sequential / prioritised scheduling.
- Hard-coded default workflows (epic / task / subtask) and named transition
  rules (`all_acs_verified`, `has_completion_report`, `concerns_addressed`,
  `all_child_tasks_done_or_cancelled`) with rich rejection messages.
- `fid ready` — next actionable task for sequential and prioritised epics,
  unattached tasks, and cross-project selection, with empty-result explanations.

**Acceptance criteria, completions, concerns**
- `fid issue ac add` / `verify` / `list` — ordered ACs, append-only multi-role
  verifications with evidence type/ref, latest-status-per-role.
- `fid issue complete` — append-only `task_completions` with attempt numbering,
  prior-attempt supersession, gate-result snapshot, and human-intervention flag.
- `fid concern raise` / `address` / `list`, with derived `concerns_raised` /
  `open_concerns_count` on issue reads.

**Claims, permissions, links, labels**
- `fid issue claim` / `unclaim` and `fid claim list` — atomic acquire with TTL,
  `--renew`, `--force`, `--stale`; claim/transition integration (started-category
  transitions require a live claim; transitions out auto-release); `--by human`
  hold signal.
- In-code permissions matrix enforced on every write via mandatory `--by <role>`;
  unknown/denied role-action combinations rejected before append;
  `fid policy show`.
- `fid requirement sync` (minimal pointer upsert) for issue → requirement links.
- `fid link add` / `remove` / `list` with auto-inverse projection and
  relation/endpoint validation.
- `fid label add` / `list` and `fid issue label add` / `remove`.

**Telemetry, composites, maintenance**
- `fid run record` (snapshot pricing + computed `cost_usd`, unknown-model
  warning) and `fid stats cost` / `tokens` aggregated by role / model / epic;
  `pricing.toml` ships with current provider defaults.
- `fid dev start` / `gate` / `finish` / `block` composite developer commands
  (one logical write = one event).
- `fid sql` (read-only escape hatch) and `fid journal inspect <event_id>`.
- `fid maintenance check` (structural + warning audit, `--warn-as-error`) and
  `fid maintenance vacuum`.
- `fid activity list` — projected timeline with entity / event / date filters.
- Stub-table CLI guards for the v0.2 governance families (`decision`,
  `escalation`, `triage`).

### Notes

- v0.1 exit criteria met: init → rebuild reconstructs the DB (roles included) and
  delete-and-rebuild is non-destructive; the full issue lifecycle
  (create → claim → transition → complete → unclaim) works under workflow and
  permission enforcement; every v0.1 PRD requirement maps to passing tests.
- Schema-only stub tables (`decisions`, `escalations`, `triage_events`) ship
  without a write CLI; their commands land in v0.2.

[Unreleased]: https://github.com/mbell-nzl/fid/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/mbell-nzl/fid/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/mbell-nzl/fid/releases/tag/v0.1.0
