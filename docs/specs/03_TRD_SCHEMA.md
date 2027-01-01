# TARGET LOGICAL SCHEMA AND INVARIANTS - fid

> **Superseded in part by the reset (2026-12-09).**
> [ADR-0013](../adr/0013-reset-fid-to-a-ledger-with-receipts.md) replaces the
> kit/backend ownership and policy model.
> [ADR-0014](../adr/0014-build-the-golden-path-on-a-lean-core.md) retired the
> kernel types, tables, invariants and Event families in the older numbered
> sections: Activations, Envelopes, Obligations, Claims/Runs, Gates, Evidence
> Records, Stops/Attention, Concerns and their budgets and recovery. Those
> historical slice DDLs do not define today's retained schema. The supported
> migration baseline below remains applicable; current lean records follow
> `RESET.md`, the reset decisions and CLI/loop specs. The superseded body
> awaits a post-trial rewrite.

This document replaces the speculative pre-ADR-0011 DDL. It is the accepted
logical schema for roadmap planning and conformance. Physical SQLite DDL and
canonical Event payloads are added here slice by slice before product code may
depend on them. RESET 3.2b consolidates the development migrations into the
first supported baseline described below. Older numbered slices in this
spec describe development history; the baseline takes precedence for the
shipped physical schema.

## Supported migration baseline (RESET 3.2b)

Migration `0046_baseline` replaces migrations 1–45. It creates exactly the
schema, triggers, indexes and fixed workflow seed rows produced by that
chain. `internal/db/testdata/migration45.golden.json` records the old chain's
normalized `sqlite_master`, every seed row and connection pragmas. The
baseline retains the frozen V1 telemetry tables; their removal is separate
work.

At the squash, the migration/export version was **46** and the projection
cache version was **27**. On next use, an older cache version is replaced by a
fresh baseline projection replayed from its canonical journal. Existing
projections are never migrated in place across the squash. The down migration
drops the entire derived schema, including its data; it cannot undo journal
history. A rollback to the previous binary rebuilds its own projection from
the journal, provided no unsupported later Events have been written.

New schema changes add migrations **above 46**; they do not rewrite this
baseline. Starting with the permanent ledger at v0.2.0 (RESET 3.2c), every
later fid must continue reading every journal written since that ledger
began. The journal is canonical; SQLite remains a disposable projection.

The current migration and archive projection schema version is **52**, and
the current projection cache version is **35**. Archive manifest v2 at a
supported projection version from 19 through the running version is
admitted. Archives at version 45 or earlier use the trusted baseline for
semantic validation; later archives use their installed
migration profile. Import and restore rebuild the projection from the
archive's journal with the running fid. An archive from a newer projection
or unknown manifest schema is refused with `archive-from-newer-fid` and
upgrade guidance. The kernel Event refusal remains in force.

## Lean check output receipts (FID-b6f06a)

Lean checks store immutable `check_results.result_json` observations, including
`output_excerpt`, `output_digest`, `output_bytes` and `output_truncated`.
Their fields and `checkrecord.ExcerptLimit` (16 KiB) are unchanged.

- Output within 16 KiB is retained whole, subject to valid UTF-8 normalization.
- Longer output retains the first 2 KiB, a marker line
  `... <N> bytes omitted, output sha256:<hex> ...`, and the end of the output.
  The marker's digest is exactly `output_digest`. The last 14 KiB budget
  includes the marker, so the whole excerpt stays within 16 KiB.
  `N` counts original bytes absent from the excerpt; normalization can reduce
  the retained text further to fit the byte budget.
- Tail capture continues through process exit, including output beyond
  `checkrecord.OutputLimit` (10 MiB). `output_digest` still hashes the first
  10 MiB, `output_bytes` counts all observed bytes, and `output_truncated`
  still means the output exceeded that digest cap. It does not mean merely
  that the excerpt omitted bytes.

The reader identifies the inserted marker by its exact digest-bearing text,
without relying on its byte offset: normalization can shorten the head.
Marker-shaped child lines with other digests remain child output. Beyond
`OutputLimit`, the digest covers only captured bytes, so a deliberately
constructed child line could match the inserted marker.

`fid --json check` adds `last_output_line` to each success summary, derived
from the receipt's last non-blank retained line (`""` when none). It skips
trailing blank lines and the inserted omission marker, removes a CR in a CRLF
ending and preserves other line content. If the retained tail is blank, it
uses the last non-blank line in the retained head. For `check-unsuccessful`
and `check-not-qualified`, the failure's `error.details.checks` lists every
completed check with `id`, `name`, `outcome` and `last_output_line`. Failure
envelopes still have no `result`.
The CLI derives these fields on both initial execution and same-key retry;
the persisted request summaries and receipt fields do not change. No migration
or contract version bump is needed (`fid-cli.v2`). Receipts without a
digest-bearing marker, including every receipt written before this change,
are read as plain excerpts. See [the loop contract](LOOP_CONTRACT.md).

## 1. Shared Rules

- Entity IDs use stable opaque strings. fid may generate readable prefixes,
  but consumers never derive semantics from them.
- All timestamps are UTC RFC 3339 values in JSON and normalized UTC values in
  SQLite.
- Mutable projections carry an integer revision for optimistic concurrency.
- Immutable records have no update operation; correction appends a superseding
  or disposition record.
- JSON payload columns are permitted only for versioned bounded structures
  whose complete schema is defined by the public contract.
- Foreign keys and required uniqueness constraints are enabled on every
  connection. Triggers are corruption backstops, not the primary policy layer.
- Secrets, unbounded logs, raw environment snapshots, project prose, and source
  file contents are forbidden from normal projection rows.

## 2. Common Value Types

### 2.1 Actor reference

Required fields: opaque Actor ID, Actor type, producer, provenance reference,
and optional session/provider reference. Capabilities and authority are not a
global role record; applicable grants belong to an Envelope Revision or active
registration/activation.

### 2.2 Repository identity

Required fields: configured repository/root identity, worktree identity,
base/head/tree object IDs where applicable, dirty boolean, deterministic dirty
digest when dirty, and capture source. Missing Git objects serialize as null,
never a branch-name substitute.

### 2.3 Source reference

Required fields: source type, project-relative path or stable external ID,
optional section, repository identity/digest, and display label. It references
project truth without copying its prose.

### 2.4 Budget

Required fields: name, unit, maximum, consumed value or null, warning threshold,
scope, and exhaustion action. Initial units cover attempts, failures, time,
input/output tokens, cost, tool failures, diff size, and interventions.

### 2.5 Obligation

Required fields: ID, type, subject, source reference, applicability, required
lane/profile where supplied by kit policy, accepted evidence/trust sources,
producer/validator independence, Artifact policy, freshness target, guarded
action, and derived status. Status is one of `satisfied`, `unsatisfied`,
`stale`, `blocked`, or `inapplicable`.

## 3. Projection Table Catalog

The catalog names the target tables and minimum columns. Exact SQL types,
indexes, checks, and migration numbers are accepted with the owning slice.

### 3.1 Projection control

| Table | Minimum identity and content | Rules |
|---|---|---|
| `projection_files` | local applied-file size, nanosecond mtime, applied-byte count, SHA-256 digest, recording time | Migration 47; updated with checkpoint transactions, rebuilt from journal bytes. |
| `projection_event_ids` | applied Event ID, canonical hash, raw line hash, physical line, file, occurred date | Migration 48; indexed file tail; identity and checkpoint receipts. |
| `projection_aggregates` | aggregate type/ID and last sequence | Migration 48; next sequence is last + 1, or 1 for a new aggregate. |
| `projection_dates` | dated Event ID date and last sequence | Migration 48; next dated ID is last + 1, or 1 for a new date. |
| `projection_issue_edits` | Issue ID, Event ID, nullable edit timestamp | Migration 51; classifications derived from journal Effects. A null timestamp marks current activity whose Event made no qualifying edit. |
| `projection_validation` | local singleton VCS revision and modified flag | Migration 47; identifies the fid build that fully validated history. |
| `projection_meta` | singleton schema version, last Event ID/hash, applied count | Updated in the same transaction as Effects and admission state. |
| `idempotency_results` | operation scope, key, request digest, request field digests JSON, result entity/Event, created time | Same key/digest returns original result; different digest conflicts. Field digests are immutable after insertion. |
| `system_capabilities` | capability ID/version, schema range, availability, limits, trust sources | Derived from running binary and active migration state. |

### 3.2 Issue tracker

| Table | Minimum identity and content | Rules |
|---|---|---|
| `issues` | ID, kind, title, optional summary, description/reference, parent, priority, sequence, workflow/state, revision, created/updated/closed time | Parent hierarchy and workflow state must be valid. |
| `issue_dependencies` | Issue, prerequisite Issue, created Event | No self-link or directed cycle. |
| `epic_scheduling` | Epic ID, mode | One row per Epic; mode is sequential or prioritized. |
| `acceptance_criteria` | ID, Issue, ordinal, text, created Event | Unique ordinal per Issue. No verification role columns. |
| `labels` | name, colour, description | Stable project label identity. |
| `issue_labels` | Issue, label | Composite primary key. |
| `links` | from type/ID, relation, to type/ID, created Event | Both endpoints are Issues. The closed relation registry excludes `implements` and `implemented_by`; dedicated lifecycle fields are not duplicated. |
| `requirement_refs` | stable requirement ID, source reference/digest, status | Project files remain canonical. |
| `requirement_issue_links` | requirement ID, Issue ID, relation | Traceability only; relation is exactly `implements`, `verifies`, or `relates-to`. |

### 3.3 Issue workflow registry

| Table | Minimum identity and content | Rules |
|---|---|---|
| `workflows` | ID, slug, name, version, active flag, created Event | Immutable version identity; lifecycle revision semantics must be decided before mutable authoring is added. |
| `workflow_states` | workflow/version, state, category, ordinal | Unique state and ordinal per workflow version. |
| `workflow_transitions` | workflow/version, from state, to state | Both endpoints must exist in the same version. |
| `workflow_transition_requires` | transition, generic precondition code, versioned parameters | No kit role names or risk-policy evaluation. |
| `workflow_assignments` | scope type/value, workflow/version, created Event | Kind assignment precedes project assignment; one active assignment per scope. |

### 3.4 Work Envelopes

| Table | Minimum identity and content | Rules |
|---|---|---|
| `work_envelopes` | Envelope ID, current revision, status, created time | Stable identity only; material contract is revisioned. |
| `envelope_revisions` | Envelope/revision, prior revision, outcome, non-goals, risk result, repository scope, status, created/approved Actor/time | Immutable; active revision unique per Envelope. |
| `envelope_sources` | Envelope/revision, source reference | References only. |
| `envelope_issue_selection` | Envelope/revision, Issue, primary flag, disposition for removed unfinished work | Exactly one primary; selected Issues already exist. |
| `envelope_authority_grants` | Envelope/revision, Actor/capability selector, action or Decision class, scope | Absence is not allow. No fid-global roles. |
| `envelope_protected_decisions` | Envelope/revision, Decision reference, class, status, required authority, affected scope | Unsatisfied required Decision blocks. |
| `envelope_obligations` | Envelope/revision plus Obligation value | Immutable contract; satisfaction is derived from Evidence/Outcomes. |
| `envelope_budgets` | Envelope/revision plus Budget value | Consumption survives recovery and revision according to policy. |
| `envelope_stop_conditions` | Envelope/revision, typed condition and required resolver authority | Immutable contract. |

### 3.5 Claims, Runs, Stops, and Attention

| Table | Minimum identity and content | Rules |
|---|---|---|
| `claims` | ID, subject, Issue, Envelope/revision, Actor, optional Obligation, worktree/scope, mode, version, acquired/expires/released time and reason | One active mutating Claim per Issue; stale version cannot renew or authorize. |
| `runs` | ID, Issue, Envelope/revision, Claim, Actor, optional Obligation, repository start/terminal identity, status, predecessor, started/ended time | Immutable identity; interrupted continuation uses a new linked Run. |
| `run_recoveries` | prior/new Run and Claim, termination provenance, repository observation, reconciliation/adoption outcome, authority, reason | One atomic recovery fact; no destructive Git action. |
| `run_telemetry` | ID, Run, metric, observed value/null, unit, source, observed time, terminal flag | Append-only observed samples. |
| `stops` | ID, subject, code, versioned details, created Actor/time, resolution condition, resolved Event | Distinct semantics remain distinct facts. |
| `attention_items` | ID, semantic deduplication key, subject, class, details, status, raised time, resolution Outcome/fact | Equivalent open requests deduplicate; history remains. |

### 3.6 Registered gates and evidence

| Table | Minimum identity and content | Rules |
|---|---|---|
| `gate_registrations` | registration ID/version/status, definition ID/version/digest, binding digest, project/overlay/repository/scope binding, authorization provenance, structured execution policy, created Event | Immutable; content/binding change creates a new version. |
| `execution_attempts` | execution ID, registration, subject, Run, start repository identity, resolved policy digest, producer, started time | Appended before spawn. |
| `execution_receipts` | Receipt ID, execution ID, trust source, terminal status, exit/signal, timing, terminal repository identity, toolchain, sanitized excerpt/hash/size flags, canonical rejected-Artifact metadata | Immutable; one per execution. |
| `evidence_records` | Evidence ID, Obligation, evidence type/ref, producer, trust source, target identity, validity, created time | Append-only; no caller-authored pass flag. |
| `referenced_artifacts` | opaque/content ID, digest, media/type, retention class, availability, location policy, created/expiry time | Loss changes availability, not Evidence identity. |
| `evidence_artifact_links` | Evidence ID, Artifact ID, required-material flag | Composite primary key. |

### 3.7 Review and judgment

| Table | Minimum identity and content | Rules |
|---|---|---|
| `review_records` | Review ID, Run, Envelope/revision, exact repository identity, profile, coverage, verdict, evidence refs, created time | Immutable; Findings may be empty. |
| `review_findings` | Finding ID, Review, subject/scope, severity, summary, blocking flag | Created only with a Review Record. |
| `finding_dispositions` | Finding, Actor, addressed/resolved/inapplicable action, Claim or qualifying later Review, reason, time and Event | Addressed is nonterminal and requires a mutating Claim; only a later qualifying independent Review records resolved or inapplicable, with a mandatory reason for inapplicable. At most one terminal disposition; no Human Outcome substitutes for the Review (DEC-242). |
| `concerns` | ID, subject, raising Actor, scope, severity, summary, status, references, created time; disposition action, Issue/superseded Concern/superseded Finding reference, reason, disposing Actor, time and Event | Generic subject; not completion-linked. One irreversible `carried-forward`, `rejected`, or `superseded` disposition; the reference columns are mutually constrained by action. |
| `deviations` | ID, subject, expected contract/control, observed departure, authority, disposition, references, created time | Append-only decision-relevant fact. |
| `decision_refs` | ID, class, source reference/digest, authority, outcome, scope, created time | No decision body. |
| `human_outcomes` | ID, Actor/provenance, class, subject, result, scope, references, created time | Only active-activation provenance can exercise protected authority. |

### 3.8 Kit Activation

| Table | Minimum identity and content | Rules |
|---|---|---|
| `kit_activations` | ID, old/new kit and backend identities, phase, point-of-no-return state, authoritative direction, created/updated time | One nonterminal activation blocks normal workflow. |
| `activation_components` | activation, component, old/new identity, expected revision, state, evidence/error | Every required component must agree before active. |

## 4. Critical Invariants

- Every selected Issue exists; one selection is primary.
- Progress is queried from selected Issue state and is never persisted as an
  Envelope or membership status.
- Completion atomically re-evaluates active revision, every selected Issue, and
  every applicable Obligation.
- New Envelope revision activation requires no active mutation against its
  predecessor.
- Actor authorization uses declared identity/capabilities and approved grants;
  missing or forged authority rejects.
- One active mutation Claim per Issue; parallel Claims require distinct
  worktrees and non-overlapping declared scopes.
- Run recovery never resets consumed budgets, Issues, Envelope state,
  Obligations, Concerns, or evidence policy.
- Target changes stale repository-bound Receipts and Review Records according
  to Obligation policy.
- A Builder cannot resolve its own Finding.
- A Human Outcome cannot satisfy deterministic execution.
- An Execution Attempt without a terminal Receipt cannot pass.
- Receipt invocation and policy identity exactly match the resolved immutable
  registration.
- Evidence absence, record validity, and Artifact availability remain distinct.
- Activation disagreement blocks normal work.

## 5. Canonical Event Families

Each accepted family needs a versioned JSON payload fixture and live/rebuild
parity test before implementation:

| Aggregate | Event families |
|---|---|
| Issue | created, updated, transitioned, dependency/label/link/AC changed, workflow assigned |
| Envelope | created, approved, activated, revised, blocked, completed, cancelled |
| Claim/Run | claimed, renewed, released, started, telemetry recorded, terminalized, recovered |
| Stop/Attention | raised, deduplicated, resolved |
| Gate/Evidence | registered, superseded, execution started, Receipt recorded, attestation ingested, Evidence linked, Artifact availability changed |
| Review/Judgment | Review recorded, Finding addressed/resolved, Concern recorded/disposed, Deviation recorded, Decision Reference recorded, Human Outcome recorded |
| Activation | prepared, component recorded, committed, aborted, finalized, recovery direction selected/completed |

Every Event carries aggregate sequence, idempotency, Actor/producer,
correlation/causation, time, and repository identity when relevant. Sequence
gaps or conflicts are maintenance failures.

## 6. Removed Pre-Dogfood Schema

The supported baseline shall not contain the old `roles`, `gate_runs`,
role-specific `task_completions`, `triage_events`, `escalations`, QA Plan,
Validation Contract/assertion, template, retrospective, saved-view, cycle, or
Markdown-export tables. Generic replacements above retain only behavior earned
by the ADR-0011 durability test.

The current development migrations remain executable only until their owning
replacement slices land. No compatibility migration or old-Event upgrader is
required. Before first dogfood, a clean init migration and full Event fixture
set replace the development chain.

## 7. Physical DDL Gate

For each D3 vertical slice, the task pack must amend this document with:

- exact `CREATE TABLE`/index/trigger DDL for newly implemented tables;
- exact down/reset behavior for the development baseline;
- JSON Schema or equivalent fixture contract for every new Event payload;
- live/rebuild/export/import parity assertions; and
- deletion mapping for displaced pre-dogfood tables and tests.

Until that amendment is accepted, implementation depending on that table or
Event family is blocked rather than inferred from this logical catalog.

## 8. Accepted Slice DDL

Entries in this section are accepted only with the Human-approved owning slice
contract and task pack.

### 8.1 Phase 20 - clean standalone Issue journey

Migrations `0011_p20_remove_issue_fields` and `0012_p20_issue_revision`
realign the `issues` projection with section 3.2. Full slice contract, including
JSON results and the removal inventory, is in
`../docs/phases/phase-20/contracts.md`.

`0011` up (logical shape; a table-rebuild implementation in the `0008` style is
permitted because the dependent CHECK constraint is removed with its column):

```sql
ALTER TABLE issues DROP COLUMN in_inbox;
ALTER TABLE issues DROP COLUMN est_tokens;
ALTER TABLE issues DROP COLUMN due_date;
```

Its down migration restores `in_inbox BOOLEAN DEFAULT 0`, `est_tokens INTEGER`,
and `due_date DATE` with the original
`kind != 'epic' OR est_tokens IS NULL` check.

`0012` up/down:

```sql
-- up
ALTER TABLE issues ADD COLUMN revision INTEGER NOT NULL DEFAULT 1;
-- down
ALTER TABLE issues DROP COLUMN revision;
```

Rules:

- The caller never supplies the resulting `revision`. Issue revision covers the
  complete aggregate. `issue.created` stores revision 1; `issue.updated`,
  `issue.transitioned`, `issue.ac-added`, `issue.label.added`,
  `issue.label.removed`, `link.added`, `link.removed`, `dev.started`,
  `dev.finished`, and `dev.blocked` advance each affected Issue exactly once.
  Link Events advance one or two Issue endpoints as applicable. The legacy dev
  families retain this invariant only until their Phase 21 deletion.
- Every update-like revision Effect has `op:"update"`, `table:"issues"`,
  `pk:{id}`, `values:{revision: prior+1}`, `prior:{revision: prior}`, and
  `preconditions:{revision: prior}`. Empty optional Effect maps are omitted,
  never `null`. The existing absolute-assignment projector therefore rebuilds
  deterministically without a new Effect operation.
- The `issues_enriched` view is recreated without the removed columns.
- No new table or Event family is introduced. The eleven existing families above
  lose the retired effect keys and carry the exact revision Effects defined in
  the Phase 20 contract section 7. Golden fixtures cover every family, including
  Issue/Issue and Issue/requirement link cases.
- Development journals containing the removed keys are not migrated. A
  projection applier meeting an unknown column key fails loudly. Repository
  fixtures are regenerated with the migration, and live/rebuild parity is proven
  against the regenerated fixtures.
- Deletion mapping for displaced surfaces is in the phase contract, section 5.

*Last updated: 2026-08-09 (Phase 20 accepted slice DDL amendment)*

### 8.2 Phase 21 - one-Issue operational walking skeleton

DEC-153 accepts this slice subject to Human approval of the complete planning
pack. The normative semantic/Event contract is
`../docs/phases/phase-21/contracts.md`; the exact wire contract is
`../docs/phases/phase-21/public-interface.md`; and the live removal authority
is `../docs/phases/phase-21/v1-convergence-inventory.md`. Migrations are deliberately split:
`0013_p21_operational_kernel` adds the generic replacement under the temporary
name `work_claims`; `0014_p21_retire_v1_authority_execution` runs only after
replacement conformance, drops the V1 collision, and renames it to `claims`.

`0013` up is exactly:

```sql
CREATE TABLE system_capabilities (
  capability_id TEXT PRIMARY KEY,
  schema_min INTEGER NOT NULL CHECK (schema_min > 0),
  schema_max INTEGER NOT NULL CHECK (schema_max >= schema_min),
  available INTEGER NOT NULL CHECK (available IN (0, 1)),
  limits_json TEXT NOT NULL CHECK (json_valid(limits_json)),
  trust_source TEXT NOT NULL CHECK (trust_source IN (
    'active-kit-activation','fid-executed','fid-git-observation','fid-journal',
    'phase-22-unavailable','phase-23-unavailable','phase-25-unavailable'
  ))
);

CREATE TABLE idempotency_results (
  operation_scope TEXT NOT NULL,
  idempotency_key TEXT NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 128),
  request_digest TEXT NOT NULL,
  result_entity_id TEXT NOT NULL,
  result_event_id TEXT NOT NULL,
  aggregate_sequence INTEGER NOT NULL CHECK (aggregate_sequence > 0),
  result_json TEXT NOT NULL CHECK (json_valid(result_json)),
  created_at DATETIME NOT NULL,
  PRIMARY KEY (operation_scope, idempotency_key)
);

CREATE TABLE kit_activations (
  id TEXT PRIMARY KEY,
  prior_activation_id TEXT REFERENCES kit_activations(id),
  kit_identity TEXT NOT NULL,
  backend_identity TEXT NOT NULL,
  phase INTEGER NOT NULL CHECK (phase > 0),
  status TEXT NOT NULL CHECK (status IN ('prepared','staged','committed','finalized','aborted')),
  point_of_no_return INTEGER NOT NULL DEFAULT 0 CHECK (point_of_no_return IN (0, 1)),
  direction TEXT NOT NULL CHECK (direction = 'activate'),
  created_at DATETIME NOT NULL,
  updated_at DATETIME NOT NULL
);
CREATE UNIQUE INDEX kit_activations_one_nonterminal
  ON kit_activations((1)) WHERE status IN ('prepared','staged','committed');
CREATE UNIQUE INDEX kit_activations_one_active
  ON kit_activations((1)) WHERE status = 'finalized';

CREATE TABLE activation_components (
  activation_id TEXT NOT NULL REFERENCES kit_activations(id),
  component_type TEXT NOT NULL CHECK (component_type IN ('authority-profile','gate-definitions')),
  component_id TEXT NOT NULL,
  component_version INTEGER NOT NULL CHECK (component_version > 0),
  content_digest TEXT NOT NULL,
  expected_prior_digest TEXT,
  status TEXT NOT NULL CHECK (status IN ('staged','committed','finalized','aborted')),
  evidence_json TEXT NOT NULL CHECK (json_valid(evidence_json)),
  error_code TEXT,
  PRIMARY KEY (activation_id, component_type, component_id, component_version)
);

CREATE TABLE activation_actor_profiles (
  activation_id TEXT NOT NULL REFERENCES kit_activations(id),
  actor_id TEXT NOT NULL,
  actor_type TEXT NOT NULL CHECK (actor_type IN ('agent','human','service')),
  producer TEXT NOT NULL,
  provenance_ref TEXT NOT NULL,
  session_ref TEXT,
  capabilities_json TEXT NOT NULL CHECK (json_valid(capabilities_json)),
  PRIMARY KEY (activation_id, actor_id)
);

CREATE TABLE activation_gate_definitions (
  activation_id TEXT NOT NULL REFERENCES kit_activations(id),
  definition_id TEXT NOT NULL,
  definition_version INTEGER NOT NULL CHECK (definition_version > 0),
  definition_digest TEXT NOT NULL,
  definition_json TEXT NOT NULL CHECK (json_valid(definition_json)),
  PRIMARY KEY (activation_id, definition_id, definition_version),
  UNIQUE (activation_id, definition_digest)
);

CREATE TABLE gate_registrations (
  id TEXT NOT NULL,
  version INTEGER NOT NULL CHECK (version > 0),
  activation_id TEXT NOT NULL,
  definition_id TEXT NOT NULL,
  definition_version INTEGER NOT NULL,
  definition_digest TEXT NOT NULL,
  binding_digest TEXT NOT NULL,
  project_id TEXT NOT NULL,
  worktree_id TEXT NOT NULL,
  scope_json TEXT NOT NULL CHECK (json_valid(scope_json)),
  policy_json TEXT NOT NULL CHECK (json_valid(policy_json)),
  authorization_provenance TEXT NOT NULL,
  created_event_id TEXT NOT NULL,
  created_at DATETIME NOT NULL,
  PRIMARY KEY (id, version),
  UNIQUE (definition_digest, binding_digest),
  FOREIGN KEY (activation_id, definition_id, definition_version)
    REFERENCES activation_gate_definitions(activation_id, definition_id, definition_version)
);

CREATE TABLE work_envelopes (
  id TEXT PRIMARY KEY,
  current_revision INTEGER NOT NULL CHECK (current_revision = 1),
  status TEXT NOT NULL CHECK (status IN ('draft','active','completed')),
  created_at DATETIME NOT NULL
);

CREATE TABLE envelope_revisions (
  envelope_id TEXT NOT NULL REFERENCES work_envelopes(id),
  revision INTEGER NOT NULL CHECK (revision = 1),
  prior_revision INTEGER CHECK (prior_revision IS NULL),
  outcome TEXT NOT NULL,
  non_goals_json TEXT NOT NULL CHECK (json_valid(non_goals_json)),
  risk_result_json TEXT NOT NULL CHECK (json_valid(risk_result_json)),
  repository_scope_json TEXT NOT NULL CHECK (json_valid(repository_scope_json)),
  status TEXT NOT NULL CHECK (status IN ('draft','active','completed')),
  created_actor_id TEXT NOT NULL,
  approved_actor_id TEXT,
  created_at DATETIME NOT NULL,
  activated_at DATETIME,
  completed_at DATETIME,
  PRIMARY KEY (envelope_id, revision)
);

CREATE TABLE envelope_sources (
  envelope_id TEXT NOT NULL,
  revision INTEGER NOT NULL,
  ordinal INTEGER NOT NULL CHECK (ordinal >= 0),
  source_json TEXT NOT NULL CHECK (json_valid(source_json)),
  PRIMARY KEY (envelope_id, revision, ordinal),
  FOREIGN KEY (envelope_id, revision) REFERENCES envelope_revisions(envelope_id, revision)
);

CREATE TABLE envelope_issue_selection (
  envelope_id TEXT NOT NULL,
  revision INTEGER NOT NULL,
  issue_id TEXT NOT NULL REFERENCES issues(id),
  primary_issue INTEGER NOT NULL CHECK (primary_issue = 1),
  PRIMARY KEY (envelope_id, revision, issue_id),
  UNIQUE (envelope_id, revision, primary_issue),
  FOREIGN KEY (envelope_id, revision) REFERENCES envelope_revisions(envelope_id, revision)
);

CREATE TABLE envelope_authority_grants (
  envelope_id TEXT NOT NULL,
  revision INTEGER NOT NULL,
  ordinal INTEGER NOT NULL CHECK (ordinal >= 0),
  actor_selector_json TEXT NOT NULL CHECK (json_valid(actor_selector_json)),
  actions_json TEXT NOT NULL CHECK (json_valid(actions_json)),
  scope_json TEXT NOT NULL CHECK (json_valid(scope_json)),
  PRIMARY KEY (envelope_id, revision, ordinal),
  FOREIGN KEY (envelope_id, revision) REFERENCES envelope_revisions(envelope_id, revision)
);

CREATE TABLE envelope_obligations (
  id TEXT PRIMARY KEY,
  envelope_id TEXT NOT NULL,
  revision INTEGER NOT NULL,
  obligation_type TEXT NOT NULL CHECK (obligation_type = 'gate-evidence'),
  registration_id TEXT NOT NULL,
  registration_version INTEGER NOT NULL,
  obligation_json TEXT NOT NULL CHECK (json_valid(obligation_json)),
  UNIQUE (envelope_id, revision, id),
  FOREIGN KEY (envelope_id, revision) REFERENCES envelope_revisions(envelope_id, revision),
  FOREIGN KEY (registration_id, registration_version) REFERENCES gate_registrations(id, version)
);

CREATE TABLE envelope_budgets (
  envelope_id TEXT NOT NULL,
  revision INTEGER NOT NULL,
  name TEXT NOT NULL,
  budget_json TEXT NOT NULL CHECK (json_valid(budget_json)),
  PRIMARY KEY (envelope_id, revision, name),
  FOREIGN KEY (envelope_id, revision) REFERENCES envelope_revisions(envelope_id, revision)
);

CREATE TABLE work_claims (
  id TEXT PRIMARY KEY,
  issue_id TEXT NOT NULL REFERENCES issues(id),
  envelope_id TEXT NOT NULL,
  envelope_revision INTEGER NOT NULL,
  actor_id TEXT NOT NULL,
  worktree_id TEXT NOT NULL,
  scope_json TEXT NOT NULL CHECK (json_valid(scope_json)),
  mode TEXT NOT NULL CHECK (mode = 'mutation'),
  version INTEGER NOT NULL CHECK (version > 0),
  status TEXT NOT NULL CHECK (status IN ('active','released','expired')),
  acquired_at DATETIME NOT NULL,
  expires_at DATETIME NOT NULL,
  released_at DATETIME,
  release_reason TEXT CHECK (release_reason IS NULL OR release_reason IN (
    'completed','failed','operator-released'
  )),
  FOREIGN KEY (envelope_id, envelope_revision) REFERENCES envelope_revisions(envelope_id, revision)
);
CREATE UNIQUE INDEX work_claims_one_active_mutation
  ON work_claims(issue_id) WHERE status = 'active';

CREATE TABLE runs (
  id TEXT PRIMARY KEY,
  issue_id TEXT NOT NULL REFERENCES issues(id),
  envelope_id TEXT NOT NULL,
  envelope_revision INTEGER NOT NULL,
  claim_id TEXT NOT NULL REFERENCES work_claims(id),
  claim_version INTEGER NOT NULL,
  actor_id TEXT NOT NULL,
  start_repository_json TEXT NOT NULL CHECK (json_valid(start_repository_json)),
  terminal_repository_json TEXT CHECK (terminal_repository_json IS NULL OR json_valid(terminal_repository_json)),
  status TEXT NOT NULL CHECK (status IN ('active','succeeded','failed','abandoned')),
  started_at DATETIME NOT NULL,
  ended_at DATETIME,
  FOREIGN KEY (envelope_id, envelope_revision) REFERENCES envelope_revisions(envelope_id, revision)
);
CREATE UNIQUE INDEX runs_one_active_per_claim
  ON runs(claim_id) WHERE status = 'active';

CREATE TABLE run_budget_bindings (
  run_id TEXT NOT NULL REFERENCES runs(id),
  name TEXT NOT NULL,
  budget_json TEXT NOT NULL CHECK (json_valid(budget_json)),
  PRIMARY KEY (run_id, name)
);

CREATE TABLE execution_attempts (
  id TEXT PRIMARY KEY,
  registration_id TEXT NOT NULL,
  registration_version INTEGER NOT NULL,
  obligation_id TEXT NOT NULL REFERENCES envelope_obligations(id),
  run_id TEXT NOT NULL REFERENCES runs(id),
  actor_id TEXT NOT NULL,
  start_repository_json TEXT NOT NULL CHECK (json_valid(start_repository_json)),
  resolved_policy_digest TEXT NOT NULL,
  producer TEXT NOT NULL CHECK (producer = 'fid'),
  started_at DATETIME NOT NULL,
  FOREIGN KEY (registration_id, registration_version) REFERENCES gate_registrations(id, version)
);

CREATE TABLE referenced_artifacts (
  id TEXT PRIMARY KEY,
  digest TEXT NOT NULL UNIQUE,
  media_type TEXT NOT NULL,
  size_bytes INTEGER NOT NULL CHECK (size_bytes >= 0),
  retention_class TEXT NOT NULL CHECK (retention_class = 'evidence'),
  availability TEXT NOT NULL CHECK (availability IN ('available','missing')),
  location_policy TEXT NOT NULL CHECK (location_policy = 'content-addressed'),
  created_at DATETIME NOT NULL,
  expires_at DATETIME
);

CREATE TABLE execution_receipts (
  id TEXT PRIMARY KEY,
  attempt_id TEXT NOT NULL UNIQUE REFERENCES execution_attempts(id),
  trust_source TEXT NOT NULL CHECK (trust_source = 'fid-executed'),
  terminal_status TEXT NOT NULL CHECK (terminal_status IN ('succeeded','failed','timed-out','signaled','spawn-failed')),
  exit_code INTEGER,
  signal TEXT,
  timed_out INTEGER NOT NULL CHECK (timed_out IN (0, 1)),
  started_at DATETIME NOT NULL,
  ended_at DATETIME NOT NULL,
  terminal_repository_json TEXT NOT NULL CHECK (json_valid(terminal_repository_json)),
  toolchain_json TEXT NOT NULL CHECK (json_valid(toolchain_json)),
  output_excerpt TEXT NOT NULL,
  output_digest TEXT NOT NULL,
  output_bytes INTEGER NOT NULL CHECK (output_bytes >= 0),
  output_truncated INTEGER NOT NULL CHECK (output_truncated IN (0, 1)),
  redaction_applied INTEGER NOT NULL CHECK (redaction_applied IN (0, 1)),
  rejected_artifacts_json TEXT NOT NULL
    CHECK (json_valid(rejected_artifacts_json) AND json_type(rejected_artifacts_json) = 'array'),
  CHECK ((terminal_status = 'spawn-failed' AND exit_code IS NULL AND signal IS NULL AND timed_out = 0)
      OR (terminal_status = 'timed-out' AND timed_out = 1)
      OR (terminal_status = 'signaled' AND exit_code IS NULL AND signal IS NOT NULL AND timed_out = 0)
      OR (terminal_status IN ('succeeded','failed') AND exit_code IS NOT NULL AND signal IS NULL AND timed_out = 0))
);

CREATE TABLE receipt_artifacts (
  receipt_id TEXT NOT NULL REFERENCES execution_receipts(id),
  artifact_id TEXT NOT NULL REFERENCES referenced_artifacts(id),
  declared_path TEXT NOT NULL,
  PRIMARY KEY (receipt_id, artifact_id)
);

CREATE TABLE evidence_records (
  id TEXT PRIMARY KEY,
  obligation_id TEXT NOT NULL REFERENCES envelope_obligations(id),
  receipt_id TEXT NOT NULL REFERENCES execution_receipts(id),
  evidence_type TEXT NOT NULL CHECK (evidence_type = 'receipt'),
  producer TEXT NOT NULL CHECK (producer = 'fid'),
  trust_source TEXT NOT NULL CHECK (trust_source = 'fid-executed'),
  target_repository_json TEXT NOT NULL CHECK (json_valid(target_repository_json)),
  validity TEXT NOT NULL CHECK (validity IN ('valid','invalid')),
  created_at DATETIME NOT NULL,
  UNIQUE (obligation_id, receipt_id)
);

CREATE TABLE evidence_artifact_links (
  evidence_id TEXT NOT NULL REFERENCES evidence_records(id),
  artifact_id TEXT NOT NULL REFERENCES referenced_artifacts(id),
  required_material INTEGER NOT NULL CHECK (required_material IN (0, 1)),
  PRIMARY KEY (evidence_id, artifact_id)
);
```

`0013` down is exactly the following reverse-order destructive development
rollback. It is valid only after `0014` has first been rolled down:

```sql
DROP TABLE evidence_artifact_links;
DROP TABLE evidence_records;
DROP TABLE receipt_artifacts;
DROP TABLE execution_receipts;
DROP TABLE referenced_artifacts;
DROP TABLE execution_attempts;
DROP TABLE run_budget_bindings;
DROP INDEX runs_one_active_per_claim;
DROP TABLE runs;
DROP INDEX work_claims_one_active_mutation;
DROP TABLE work_claims;
DROP TABLE envelope_budgets;
DROP TABLE envelope_obligations;
DROP TABLE envelope_authority_grants;
DROP TABLE envelope_issue_selection;
DROP TABLE envelope_sources;
DROP TABLE envelope_revisions;
DROP TABLE work_envelopes;
DROP TABLE gate_registrations;
DROP TABLE activation_gate_definitions;
DROP TABLE activation_actor_profiles;
DROP TABLE activation_components;
DROP INDEX kit_activations_one_active;
DROP INDEX kit_activations_one_nonterminal;
DROP TABLE kit_activations;
DROP TABLE idempotency_results;
DROP TABLE system_capabilities;
```

`0014` up is exactly:

```sql
DROP TABLE roles;
DROP TABLE claims;
DROP TABLE gate_runs;

DROP INDEX work_claims_one_active_mutation;
ALTER TABLE work_claims RENAME TO claims;
CREATE UNIQUE INDEX claims_one_active_mutation
  ON claims(issue_id) WHERE status = 'active';

DELETE FROM workflow_transition_requires
WHERE rule IN ('all_acs_verified', 'has_completion_report', 'concerns_addressed')
  AND workflow_id IN (
    SELECT id
    FROM workflows
    WHERE applies_to IN ('epic', 'task', 'subtask')
  );
```

`0014` down is an empty-state development rollback, not data reconstruction:

```sql
DROP INDEX claims_one_active_mutation;
ALTER TABLE claims RENAME TO work_claims;
CREATE UNIQUE INDEX work_claims_one_active_mutation
  ON work_claims(issue_id) WHERE status = 'active';

CREATE TABLE roles (
  name        TEXT PRIMARY KEY,
  description TEXT,
  is_human    BOOLEAN DEFAULT 0,
  active      BOOLEAN DEFAULT 1,
  created_at  DATETIME
);

CREATE TABLE claims (
  ref_type    TEXT NOT NULL,
  ref_id      TEXT NOT NULL,
  claimed_by  TEXT NOT NULL,
  claimed_at  DATETIME NOT NULL,
  ttl_seconds INTEGER NOT NULL DEFAULT 1800,
  note        TEXT,
  PRIMARY KEY (ref_type, ref_id)
);

CREATE TABLE gate_runs (
  id               TEXT PRIMARY KEY,
  issue_id         TEXT NOT NULL REFERENCES issues(id),
  attempt_number   INTEGER NOT NULL,
  agent_run_id     TEXT REFERENCES agent_runs(id),
  recorded_by_role TEXT NOT NULL,
  command          TEXT NOT NULL,
  exit_code        INTEGER NOT NULL,
  output_excerpt   TEXT,
  ran_at           DATETIME NOT NULL,
  CHECK (attempt_number > 0)
);
```

Event schema v2 and its canonical fixtures are in the phase contract section
14. The final `project.initialized` fixture has the `fid-bootstrap` service
Actor, project aggregate sequence 1, null repository/idempotency, and zero
domain Effects. It never inserts a role or policy row. Each other listed
family gets one success fixture plus its independent conflict/absence fixture.
Live apply and rebuild must produce byte-identical canonical reads. Phase 21
export create/validate covers v2; import parity is explicitly excluded.
Migration `0014` does not drop `task_completions`, `agent_runs`,
`ac_verifications`, or `concerns`; the convergence inventory freezes them
without writers or protected-semantic readers and names Phase 23/25 ownership.

### 8.3 Phase 22 - accepted failure-and-recovery amendment

Status: delivered and accepted under DEC-188/220. The exact SQL and closed
Event fixture contract are incorporated here from
`../docs/phases/phase-22/schema.md`. Its sections 1-3 define the precise 0013
development-baseline replacements and 0015 up/down SQL; section 4 defines
replacement-bound 0016 escalation removal/reset; sections 5-6 define Event
Effects, references, rejection, and live/rebuild/import proof obligations.

The associated JSON values and mutation semantics are
`../docs/phases/phase-22/public-interface.md` and `contracts.md`. Their explicit
replacements are the delivered Phase 22 baseline, and shipped SQL must match
this incorporated source. Section 8.2 retains historical Phase 21 SQL; these
pre-adoption replacements do not authorize an old-data migration. DEC-195
adds the accepted cancelled Receipt member and composite CHECK clause to 0013;
DEC-216 specifies complete typed current-family idempotency snapshots, including
pending Attempts, terminal Receipts and committed denials.

DEC-184's QA refinement makes run_recoveries.observation_id non-null and gives
attention_items.code the same seven-code CHECK as stops.code. Disposition Event
references are distinct from their underlying qualifying fact references.
DEC-187 keeps recovery-export binding in the kit coordinator's activation
record; no such column is implied in fid activation_recoveries.

### 8.4 Phase 23 - review and judgment baseline

Status: accepted under DEC-222 and delivered incrementally by the Phase 23 task
pack. The exact development-baseline replacements to migrations 0013 and 0015,
the full migration 0017 up/down DDL, the evidence-artifact-link-preserving
rebuild order, and the nine Event family Effect rules are incorporated by
reference from `../docs/phases/phase-23/schema.md` sections 1-3 and 6-7.
Those sections are the physical DDL authority for this slice; shipped migration
SQL and the incorporated DDL must agree exactly. The baseline remains
pre-adoption: clean initialization and rebuild are required, with no old-data
converter implied.

Migration 0018 (V1 judgment removal) is incorporated from sections 4-5 of the
same file. Its down migration restores the schema-17 state exactly (DEC-264);
no migration from 0001 to 0017 is edited. Journals written by an earlier
Phase 23 development binary are not supported: where a stored result no longer
matches the current closed shape, rebuild stops with `journal-replay-stopped`
and leaves the source journal unchanged (DEC-270, ADR-0011).

### 8.5 Phase 24 - idempotency field digest storage

Migration 0019 adds one column to `idempotency_results`, after the schema-18
baseline (DEC-275):

```sql
ALTER TABLE idempotency_results ADD COLUMN request_field_digests_json TEXT NOT NULL CHECK (json_valid(request_field_digests_json));
```

The column holds a canonical JSON object mapping public input names to SHA-256
digests. Every idempotency insert Effect carries it. The receipt-recorded
update guards the stored value and never changes it (DEC-278). Migration 0019
down drops only this column and restores schema 18 byte for byte. The active
projection and export manifest schema are 19; projection meta format remains 5.
Earlier journals that lack the field are unsupported and fail closed (DEC-270).

### 8.6 Reset 1.4a - holds

Migration 0020 adds the lean core's hold (ADR-0014; CLI spec, `fid next`):

```sql
CREATE TABLE holds (
  id TEXT PRIMARY KEY,
  task_id TEXT NOT NULL REFERENCES issues(id),
  worktree_id TEXT NOT NULL,
  worktree_root TEXT NOT NULL,
  actor TEXT NOT NULL,
  since TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  replaces_hold_id TEXT UNIQUE REFERENCES holds(id),
  ended_at TEXT,
  end_reason TEXT CHECK (end_reason IN ('replaced', 'task-completed', 'task-cancelled')),
  CHECK ((ended_at IS NULL) = (end_reason IS NULL)),
  CHECK (expires_at > since)
);
CREATE UNIQUE INDEX holds_one_open_per_task ON holds(task_id) WHERE ended_at IS NULL;
CREATE UNIQUE INDEX holds_one_open_per_worktree ON holds(worktree_id) WHERE ended_at IS NULL;
```

A hold is open until it ends; whether it has lapsed is read from the clock
against `expires_at`, so the partial indexes allow one open hold per task and
per worktree, lapsed or not. Times are UTC RFC 3339, to the second; `actor`
is the whole `agent:<id>` or `human:<id>`; `worktree_id` is the SHA-256 of
`worktree_root`. One Event family writes holds:

| Event | Aggregate | Effects, in order |
|---|---|---|
| `hold.taken` (command `next.claim`) | `hold`, the new hold | `holds` updates ending earlier holds (`ended_at`, `end_reason: replaced`, guarded by `ended_at` null), then the new hold's insert |
| `issue.transitioned` | `issue` | gains an optional `holds` update, after the Issue's, ending its open hold as `task-cancelled` (completion belongs to `task.finished`) |

No other family may write a hold. The journal checks `hold.taken`'s Effects in
stage order, and the export catalog refuses it in an archive of a schema
before 20. At migration 0020, the projection and export manifest schema
are 20; section 8.7 records the later lifecycle extensions.
Migration 0020 down drops the table and its indexes.

### 8.7 Reset 1.5a2–1.5a3 - hold lifecycle and questions

Migration 0022 extends holds with `last_heartbeat_at`, `park_reason` and
`kept`, and adds immutable `person_decisions`. Migration 0023 extends the
hold end reasons with `waiting`, and adds `questions`. The active projection
and export manifest schema are now 23. The partial unique hold indexes
cover `ended_at IS NULL OR kept = 1`: waiting work always keeps a
reservation, including unstarted work. An answered reservation remains
until a linked successor hold resumes it.

Questions have `id` (`QST-`), `task_id` and `hold_id` foreign keys, `text`,
`asker`, `asked_at`, nullable `resolved_at` and `resolution` (`answered` or
`cancelled`), and a nullable unique `decision_id` foreign key. A partial
unique index permits one unresolved question per task. Only resolution
fields can be updated; the original question stays immutable. Insertion
order follows the journal, including questions asked in the same second.

A person's decision has `id` (`PDN-`), `kind` (`takeover`, `cancel`,
`answer`), `actor`, `subject_type`, `subject_id`, `reason`, `binding_id`
and `decided_at`. Answer binds to the question ID and has the task as its
subject. Other kinds bind to the subject. All require a person and
nonempty text. Replay validates the binding in the same transaction as the
question resolution; it is no longer a foreign key only to issues.

| Event / command | Aggregate | Effects, in order |
|---|---|---|
| `hold.heartbeat` / `hold.heartbeat` | hold | renew the exact current hold's heartbeat and expiry |
| `hold.parked` / `hold.park` | hold | end the exact hold as interrupted, keeping started work; retry result |
| `hold.waiting` / `hold.park` | hold | end the exact hold as waiting and keep it; insert question; retry result |
| `task.answered` / `task.answer` | task | insert answer decision; resolve question; optional retry result |
| `task.taken-over` / `task.takeover` | task | release previous holds or reservations; insert takeover decision; insert linked hold; optional retry result |
| `issue.transitioned` / `issue.transition` (cancellation) | issue | update issue; release its hold/reservation; resolve open question if any; insert cancel decision; activity; optional retry result |

Both catalogs register these families and stage order. Schema 23 is the
first export profile admitting waiting and answers. The shared replay and
import validator checks the current session, attribution, times, immutable
question text, decision subject and question binding, and one resolution.
No answer changes the task's workflow state or hold. Takeover preserves
an open question; cancellation resolves it and keeps its history.

Migration 0023 down removes the derived question/answer projection and
maps waiting holds to interrupted holds with their question as the reason;
it preserves earlier hold and decision history. The canonical journal
still contains the new Events. To run a previous fid, restore the
pre-upgrade backup with that version; a projection downgrade alone does
not make its journal compatible.

### Reset 1.5d1 - closed lean Event and archive catalogs

ADR-0014 and the delegated decisions Q2/Q5 supersede the kernel Event catalog
above. All Activation, Envelope, Claim, Run, Attempt, Receipt, Evidence,
Stop, Attention, old Review/Finding, Concern, Deviation, Human Outcome,
requirement/decision-reference and configurable-workflow Events are unsupported.
Effects on their tables are unsupported even when relabeled as a retained
family. Their physical tables were dropped by 1.5d2; fixed seeded Issue states
remain readable and their authoring Events are unsupported.

Journal replay and catch-up refuse newly admitted unsupported history before
changing projection state. Applied history is trusted under ADR-0015 until
changed-file detection, a checkpoint mismatch or full validation. The failure is `journal-replay-stopped` (integrity,
exit 6), with `journal_file`, `line`, `event_id`, `reason: "schema-unsupported"`
and `event_type`. Other pre-scan failures retain their existing three fields.
Errors projecting a well-formed Event, including prior/precondition conflicts,
use `projection-failed` (integrity, exit 6, not retryable), with the Event's
non-null `event_id`, absolute `journal_file` and physical one-based `line`.
Generic version-1 Issue history is not rejected solely for its wire version.

Archives keep manifest v2 and require the active projection schema. Manifest
v1 is refused by validation and import with `archive-invalid` and its
`schema-unsupported` check. A removed Event or table Effect gets that same
check, naming its family and archive journal member. Refusals publish nothing.
The source inventory must be exactly `[]`, and the capability profile retains
only `export.portable.v1`. Artifacts, file bodies, cached results, references,
ordered Effects and all generic integrity checks keep their existing guards.
`artifact.availability-observed` requires Event-v2, retains the nine-field
Artifact metadata and only updates availability; no kernel side effects are
admitted.

### Reset 1.5d2 - physical kernel removal

Migration 0027 drops 42 tables: the Activation, Envelope, Claim, Run,
execution, Evidence, Stop, Attention, old review/judgment and requirement/
decision-reference tables, plus `system_capabilities` and
`workflow_assignments`. Table-owned indexes, triggers and foreign keys go
with them. Historical migration pairs remain until the 3.2 baseline squash.
The active migration/export schema is 27; projection meta version 9 forces
older derived caches to rebuild from the supported journal.

`issues_enriched` now selects the Issue columns and `triage_status`, with
its indexed latest-triage lookup. Concern columns and joins are removed.
The activity insert guard accepts only existing Issue references. Shared
`referenced_artifacts` and `idempotency_results` stay, along with every
lean table, the four fixed-state lookup tables and their Issue foreign keys.
Frozen V1 `agent_runs` and `triage_events` stay under Q3.

The down migration restores schema-26 definitions exactly, with empty
retired tables; it cannot recover deleted rows. Restoring old data requires
a pre-upgrade backup and its matching fid version. It does not make removed
journal families supported by the current binary.

Maintenance retains hierarchy, dependent-kind, sequence, Issue link/activity,
foreign-key, fixed-state, Event sequence, retry binding, Artifact and frozen
state checks. Kernel recovery/execution checks, configurable assignment
checks and kernel warnings are removed. Info has only `issue_count` and
`recent_activity_7d`; `claim_count_live` is removed. `warnings` stays an array,
and generic `--warn-as-error` and collection limits stay. The dead
`maintenance.abandoned_attempt_grace_seconds` and `executor_limits` config
keys remain under Q4, without affecting these checks.

*Last updated: 2026-11-15 (RESET 1.5d2 physical schema and maintenance cut)*

### Reset 1.6b - merge observations and CI check results

Migration 28 adds `merge_observations` and `ci_results`; projection cache
version 10 rebuilds an existing caught-up projection. Both are immutable
lean records, carried by Event-v2 in the journal and archive catalogs.
They do not change local check tables or the local check evaluator.

`merge.observed` (command `merge.observe`, aggregate `merge/<id>`)
contains exactly one insert into `merge_observations`. Its columns are
`id`, `task_id` (Issue FK), `handoff_id` (hand-off FK), `merge_commit`,
and `record_json`. `(handoff_id, merge_commit)` is unique. The closed JSON
object has string fields `id`, `task_id`, `handoff_id`, `pr`, `repository`,
`base_branch`, `merge_commit`, `head_sha`, `head_tree`, `merged_at`, and
`observed_at`, plus the positive integer PR `number`. Repository identity
is normalized `owner/name`. The PR URL, number and repository must agree;
the referenced hand-off must belong to the named task and name this PR,
and its recorded tree must equal `head_tree`. The PR head SHA may change
through a clean rebase preserving the tree. All commit/tree SHAs are full
40-character lowercase hex; times are UTC RFC 3339. The caller supplies
1.6a's confirmed merged PR and head-tree facts, checked against the
project's origin/default branch by that adapter.

`ci.result-recorded` (command `ci.record`, aggregate `merge/<merge_id>`)
contains one or more inserts into `ci_results`, as one atomic batch.
Its columns are `id`, `task_id` (Issue FK), `merge_id` (merge-observation
FK), `repository`, positive integer `run_id` and `attempt`, and
`record_json`. `(repository, run_id, attempt, merge_id)` is unique. The
closed JSON object has string fields `id`, `task_id`, `merge_id`,
`repository`, `name`, `path`, `event`, `head_sha`, `status`, `conclusion`,
`url`, and `observed_at`, plus positive integers `run_id`, `attempt`, and
`workflow_id`. The task/repository must match its merge observation, and
`head_sha` must equal that observation's merge commit. The URL names the
same repository and Actions execution ID. Only status `completed` is
stored, with conclusion `success`, `failure`, `neutral`, `cancelled`,
`skipped`, `timed_out`, `action_required`, `stale`, or `startup_failure`.
All completed observations are retained; the later done evaluator selects
which workflows, events and attempts count as green.

Identical re-recording preserves record IDs and observation times without
appending an Event. Changed remote facts under an existing key refuse. Later
merge-attempt outcomes can refine attribution in the read views (see the
automatic merges section below).
Pending CI attempts and failed network/authentication requests produce no
record. A confirmed merge is recorded even without completed CI. These
families carry no command retry-result row: natural keys provide their
idempotence, and injected retry effects are refused. Replay/import validate
all bindings without network access. Legacy events and other families
cannot write these tables, including through SQLite case aliases.

`internal/mergework` supplies writers accepting already-read typed GitHub
facts, a latest-merge reader and a CI-history reader. Readers order by
journal insertion. The lock covers refresh, validation and append; network
requests belong to the caller outside it. No public command is added in
1.6b; `fid done` in 1.6i is the first caller.


### Reset 1.6f - rework reservations

Migration `0032_rework` adds nullable `holds.rework_at`. The ended build
hold retains its original `end_reason = 'review'` and hand-off time. A
`CHANGES` round on `in_review` atomically sets `rework_at`, guarded by the
task’s own kept hand-off hold, and moves the task to `in_progress` with its
next revision. The timestamp must not precede the hand-off. The existing
unique indexes continue to cover kept reservations by task and worktree.

`review.round-recorded` gains optional ordered task-update and hold-update
stages before the retry response. Shared live/replay/import admission
requires exactly those effects for a returning round and none for APPROVE
or an already `in_progress` task. `hold.taken` releases rework only alongside
a new hold on that task, in that worktree, linked by `replaces_hold_id`.
Build models use the existing immutable hold attribution. No new Event
family or dependency is introduced. Both closed catalogs admit these
stages; archive profile 32 and projection cache version 14 cover the change.
The down migration drops `rework_at`; it does not rewrite journal history.


### Lean task completion (RESET 1.6i)

Migration 0034 adds `completions(id, task_id UNIQUE, handoff_id, merge_id,
record_json)` with foreign keys to the task's recorded evidence. Projection
cache version 16 rebuilds existing caught-up projections; the active
migration/export profile is 34. The immutable JSON holds the exact
completion evidence, its observed and selected CI result IDs, round IDs,
approval ID, fingerprint binding, Rollback observation and model disclosure.
The new lean family is `task.finished` / `task.done`, on the task aggregate.
Both catalogs admit exactly the ordered completion insert, task state move,
review reservation release, optional question resolution and optional retry
result. No other family can insert, update or delete a completion. Admission
reuses the pure done evaluator over recorded observations, and checks exact
state/revision, latest hand-off, task/evidence ownership, and reservation.
The complete Event must fit below the journal's 1 MiB line limit.

The rebuilt `questions` table additionally admits `finished-before-answer`.
Only the completion family may write that resolution. It preserves the
original question, has a resolution time and null decision/answer, and lands
atomically with the task's completion and reservation release. Historical
replay/import do not reacquire external or filesystem evidence.


### Epic close decisions (RESET 1.6k)

Migration 0035 extends `person_decisions.kind` with `close-epic`, restricted
by SQL to an epic subject, bound to that epic. It preserves the full decision
rows, approval bindings, questions (including `finished-before-answer`)
and finding closures while rebuilding the referenced table. Projection
cache version 17 forces rebuild; the active migration/export profile is 35.
No workflow registry edge is added: `fid done` alone accepts `todo → done`
for an epic, as well as `in_progress → done`.

Both Event-v2 catalogs register `epic.closed` / `task.done` on the epic
aggregate. Admission checks exactly one complete `close-epic` decision
insert, one move of that same epic with status/revision guards and a
revision bump, and only the requested optional retry-result insert.
The decision must match the human Event actor, epic subject/binding,
nonblank reason and Event time. At that journal point the epic must be
open with no open direct task; `done` and `cancelled` are finished. Replay
and import use this same predicate without networking or external evidence.
An epic state move to done through any other Event, a close decision in
another family, or mutation of a close decision is refused, including legacy
Events and SQL identifier case aliases. Keyed results bind to the epic and
contain its immutable decision and resulting revision. No new table is
added. V8 retains a closed epic and decision, a nonempty epic needing a
person, and an epic with an open task, all built through public commands.


### Reset 1.9c — Issue row admission

Every journal path shares the Issue families' row identities, column domains
and stage cardinality. Subsidiary Issue rows name the Event's Issue; label
creation names its label aggregate; a link writes exactly the declared key
and its inverse, then one revision row for each endpoint. Activity names the
same subject and its own Event. An Issue update has one scalar row and one
revision row; a revision row carries only the guarded prior plus one. A label
operation and an updated column occur at most once per Event.

Issue identity, kind, workflow, parent and creation facts are immutable,
including in Event-v1 history; Issue deletion and recreation are refused.
Duplicate object keys are refused throughout the serialized Event before
shared admission and decoding. Objects decoded into structs also refuse
aliases under `encoding/json`'s Unicode simple folding; map keys match
exactly, including in structured Effect values. Typed embedded records use
the same distinction between their struct fields and map entries. Every
non-null `*_json` column is scanned in `pk`, `values`, `prior` and
`preconditions`, including unused insert maps, before family admission or
producer-side prior capture, and when decoding stored Events. The complete
Event scan precedes canonicalization. Admission and import's JSON-text schema
check reach the same validator, which calls `encoding/json.Unmarshal` after
the key scan for syntax, nesting depth and the decoded-number domain (including
refusal of non-finite numbers). Unknown nested response
members retain their untyped map semantics. Import also checks its historical
schema profile, canonical archive lines and existence
of historical Event references, which have no index in the live projection.
A finished task or a closed epic cannot be cancelled: undoing merged work is
a new task following the original PR's `## Rollback` section (Mark,
2026-11-22).

### Reset 2.1d - approved default conflicts

Migration `0038_default_conflicts` adds immutable `default_conflicts`:
`id` (PK, `DFC-<six-hex>`), `task_id` (Issue FK), `hold_id` (hold FK),
`record_json` (typed conflict evidence plus observed fingerprint). A
`task.default-conflict` Event-v2 inserts exactly one receipt, updates that
same task from `in_review` to `in_progress`, and sets its own kept
hand-off hold's `rework_at` atomically. Shared admission validates the
latest hand-off/head, completed review gates, exact state/reservation
Effects and evidence shape without local git. No review round is created.
The following `hold.taken` preserves the existing linked-rework semantics.
The down migration drops the receipt table; journal history is unchanged.

### Reset 2.6 — session usage

Migration `0043_usage_sessions` adds `usage_sessions`, one immutable row per
recorded agent session output. Cache version 24 rebuilds older projections;
the active migration/export profile is 43. Its down path drops the table and
its task index, leaving canonical journal history unchanged.

| Column | Meaning |
|---|---|
| `id` | PK, `USG-<six-hex>` |
| `task_id` | Issue FK |
| `hold_id` | Build hold or review reservation ID; shared admission checks the appropriate table, including ended sessions |
| `actor`, `model` | Immutable session attribution |
| `role`, `stream` | Derived from session history: build, fix, or review; review stream primary/separate, otherwise empty |
| `format`, `parser_revision` | `codex`/`claude` and frozen rules (`codex/1`, `claude/1`) |
| `input_digest` | sha256 of the exact agent stdout file; `(hold_id,input_digest)` is unique |
| `tool_version`, `version_source` | Output's version if present; otherwise caller's optional version. Source is output/caller, or both fields empty when unavailable |
| `uncached_input`, `cache_read`, `cache_write`, `output`, `reasoning`, `total` | Nonnegative signed 64-bit token counts; reasoning is part of output, excluded from the sum; total is input + cache read + cache write + output |
| `record_json` | Complete typed receipt, including counts by model and retained original usage objects |
| `recorded_at` | Event time, UTC RFC 3339 |

`usage.recorded` / `usage.record`, aggregate `usage/<id>` sequence 1,
contains exactly one complete session insert and one keyed retry-result
insert. Shared admission binds the actor, task, hold model and derived role
to the historical session, and re-derives counts from the retained reports
with the recorded parser revision. A fix descends from a returned hand-off
hold; interrupted fixes retain this ancestry on resume. No live-hold or
current-worktree requirement applies: a waiting park ends its hold before
recording. Other families, updates, legacy Events, identifier aliases,
extra effects and mismatched retries refuse. Replay, rebuild and archive
validation use those same rules offline. Export/import preserve the receipt.

Codex sums every `turn.completed.usage`, ignoring other event types. Its
uncached input is `input_tokens - cached_input_tokens`; cache writes are a
separate category. Claude uses `modelUsage` when present, otherwise `usage`
attributed to the hold model; its input already excludes cache reads/writes.
Reported usage objects retain all their supplied numbers. Both parsers refuse
missing required counts, malformed JSON, absent usage, invalid count domains
and overflow. Tool-version capture does not replace parser revisioning.

Examples for `fid sql`:

```sql
SELECT task_id, role, stream, model, total FROM usage_sessions ORDER BY rowid;
SELECT task_id, SUM(total) AS tokens, COUNT(*) AS sessions
FROM usage_sessions GROUP BY task_id;
SELECT id, json_extract(record_json, '$.models') AS models FROM usage_sessions;
```

`token_budget` is parsed and validated but not enforced. The enforcement
task FID-fb8271 was cancelled on 2026-12-25. Cross-task reporting is available
through `fid usage report` (FID-ca9367, CLI spec). Capture began with tasks
run after 2.6 merged, with no backfill.


### FID-195870 — moving a task between epics (2026-12-05)

`issue.moved` is an Event-v2 family on the task's `issue` aggregate, command
`issue.move`, admitting people and policy-listed orchestrators. Its ordered
Effects are exactly one scalar `issues` update (`parent_id`, `sequence`,
`updated_at`, each guarded by its prior), one guarded revision increment,
one `activity_log/activity` row and an optional bound idempotency insert.
Only this family may update an Issue's parent or sequence; the other
identity and creation columns remain immutable in every family, including
Event-v1. The task's revision increases once; neither epic's sequence
positions nor its stored approval binding changes. The approval's currency
under the full-plan rule is described below. No new SQL table is needed.

The `issue-moved` activity belongs to the Event and task, and records the
full typed actor and timestamp. Its details are `{task_id, from_epic,
to_epic, sequence, actor, reason}`. The optional retry result carries these
same facts and `replayed: false`; admission binds it to the Event. The
sequence is null in a prioritised target. Subtask and dependency references
continue naming the original task, preserving their identity.

Live append, catch-up, rebuild and import share the rules for open tasks,
open distinct epics, valid free sequences and actor authority. For agents,
authority is read from the latest canonical policy snapshot's
`orchestrators` list and the acceptance, creator, hold and epic approval
records. Historical snapshots without that optional list grant no agent
move authority and retain their original canonical bytes and digests.
Policy rules version 4 adds this authority; the configured list is sorted
and deduplicated in effective policy. Moving does not accept work. Since
FID-64c269, a person's move can stale the source and target epic approvals
by changing their task membership.

### FID-468230 — delegated answers

Policy rules version 5 grants a named `[actors] orchestrators` agent the
authority to answer an open task question. Migration 0052 and projection
cache version 35 extend the existing `person_decisions` projection to
admit an `agent:` actor for kind `answer`, with a required
`binding_json` object `{"policy_snapshot": <sequence>}`. The existing
`binding_id` remains the question ID. Human decisions retain their
existing form, including historical human answers.

The `task.answered` Event keeps its existing ordered Effects. For a
delegated answer, the writer first ensures a canonical policy snapshot
under the same write lock, and both Event actor and decision actor name
the same agent. Replay and archive admission require the answer's policy
sequence to name the latest snapshot at the point of the Event, from
`origin/<default>`, with rules version at least 5 and the agent listed
in its orchestrators. Question identity, resolution, attribution and
immutability checks still apply. Historical snapshots and decisions keep
their original values. The new answer form first fits export profile 52.

### Automatic merge attribution and project stop (FID-a3634b)

Migration 0049 added immutable `automatic_merge_intents` and
`automatic_merge_clears` and derived `automatic_merge_stops`. Migration
0054 and projection cache version 37 add `automatic_merge_outcomes` and
allow multiple attempts for one hand-off/head. Historical records are
retained.

`merge.automatic-recorded` (command `merge.record`, aggregate
`merge-intent/<id>`, sequence 1) requires an agent actor and exactly one
insert into `automatic_merge_intents(id, task_id, handoff_id, head, record_json)`.
The closed record contains `id`, `task_id`, `handoff_id`, `head`, `actor`,
`at`, `source_ref`, `default_commit`, `policy` and `binding`. New records
also contain the unique `attempt_key`. Historical intents without a key
retain their unique hand-off/head constraint. If present, `attempt_key` must
use that exact key and be a valid nonempty string. All new attempts recheck
readiness for the latest hand-off and exact head. Replay and import evaluate
the recorded policy, review, judge, lane and stop evidence without Git or
network access. A retry with the same attempt key returns its original
receipt after comparing actor, task, hand-off and head.

`merge.automatic-finished` (command `merge.finish`, aggregate
`merge-outcome/<id>`, sequence 1) inserts one row into
`automatic_merge_outcomes(id, intent_id, outcome, merge_commit, actor, at)`.
The intent must exist and have an attempt key and the same agent actor.
The actor and time match the event, and the ending must follow the intent.
An outcome of `merged` requires a 40-digit lowercase hexadecimal merge
commit. `refused` and `unknown` require an empty merge commit.
The unique `(intent_id, outcome)` key supports exact retries. An unknown
outcome can be followed by a definitive one. Definitive outcomes are final.

New `merge.observed` events have an explicit `attribution` field in
`record_json`. A matching successful attempt must name the observation's
hand-off, head and merge commit to supply `automatic: true` and `intent_id`.
A matching incomplete or unknown attempt supplies `unclear` when there is
no matching confirmed success. Otherwise the attribution is `manual`.
Admission verifies these values against preceding evidence. Reads resolve
the attribution against subsequent endings too, leaving the recorded
observation and its ID unchanged. Historical events without the attribution
field retain the former intent-based attribution and former person-call
projection. A present `attribution` must use that exact key and one of the
three nonempty string values. New observations derive no `merge_calls` row.
Approval and HOLD still do. A new attempt cannot be recorded after a merge
observation.

A completed CI result on an automatic or unclear merge's merge commit with event `push` and conclusion
`failure`, `neutral`, `cancelled`, `timed_out`, `action_required`, `stale` or
`startup_failure` derives an `automatic_merge_stops(ci_id, merge_id)` row in
that CI event's transaction, using attribution at that point in journal order. Both columns reference their source records.
Pending attempts, other events, and `success` and `skipped` do not stop merges.
This uses the existing default-branch CI evaluator's definition of not green.
No caller-supplied effect may write this derived table. Stop order is journal
insertion order, independent of timestamps, and success never clears a stop.

`merge.automatic-cleared` (command `merge.clear`, aggregate `merge-clear/<id>`,
sequence 1) requires a human actor and exactly one insert into
`automatic_merge_clears(id, stop_id, actor, reason, at)`. `stop_id` uniquely
references the latest active stop, `reason` is nonblank, and actor and time
must match the event. This covers all stops through that stop in journal
order. A later new failed result stops merges again; reobserving an already
recorded result cannot undo a clear. Clearing without an active stop refuses.
These families use no idempotency result row. Legacy events, other families
and case aliases cannot write the new tables. Rebuild and backup/restore
preserve intents, attribution, stops and clears.

Evaluation uses the observation's original classification for historical
merges. For new ones it checks matching attempts' latest outcomes for the
actual merge commit. Person-call evaluation continues to use `merge_calls`,
which excludes new observations. Usage reports bind attribution through the
completion's named merge. Later outcome evidence never silently clears a
stop recorded on an unclear merge.

## Issue summaries (FID-96779d)

Migration `0050_issue_summary` adds nullable `issues.summary TEXT` for epics,
tasks and subtasks. At that migration, the archive projection schema version
was 50, and projection cache version 31 rebuilt older projections from the
journal on first use. The down migration drops only the derived column.

An `issue.created` Event includes the summary in its issue row and stored
creation result when the creator supplies one. With no summary it omits the
field as earlier Events did. Replay checks the creation result summary
against its issue row. An `issue.updated` Event records a change in its
ordinary guarded scalar update. A clear writes SQL `NULL`. Stored update
and transition results include the resulting summary when set. Admission
checks those snapshots against the issue at that Event and checks any
update receipt's summary change against the prior and resulting values.
Keyed retries validate the stored summary text and return the original
snapshot. Replay accepts older issue rows with the column absent and rejects
summary writes in Event-v1. Export, import, backup and restore carry the
journal's issue Events.
A binary from before migration 50 refuses a journal that contains a summary.

## Issue edit dates (FID-df80cb)

Migration `0051_projection_issue_edits` adds the derived table
`projection_issue_edits(issue_id, event_id, occurred_at)`, with a composite
primary key on `(issue_id, event_id)` and an Issue foreign key. It also adds
`idx_issue_edit_activity` on `activity_log.ref_id` for dated issue-update and
criterion-addition activity. The archive projection schema advanced to 51.
Projection cache version 34 includes the final edit-date
classification rules and rebuilds older projections from the journal.

Qualifying edits are actual changes to `title`, `summary`, `lane` or
`spec_md_path` in `issue.updated` Events, or additions of acceptance
criteria. The projection derives the timestamp from the Event's UTC time
with full precision, in the same transaction as its Effects. A row with
SQL `NULL` in `occurred_at` means the current Event's activity was classified
from its Effects and made no qualifying edit. That row prevents activity
details from being mistaken for historical evidence of an edit.

Older Events can establish an edit through their field or criterion Effects
or through dated activity identifying an edit. For historical activity
without a matching classification, the reader also considers activity
timestamps and recognised edit details. `edited_at` in issue detail is the
latest qualifying recorded instant, or null when no dated edit is known.
The table is rebuilt from the journal and excluded from the table catalog
for archive semantic validation. The down migration drops the table and
index, leaving journal history intact.

### FID-64c269 — approval of an epic's plan (2026-12-26)

The `approve-epic` decision's `binding_json` retains its digest and
validation generation and adds the full plan snapshot. The digest covers
the deterministic JSON snapshot. The `binding_id` equals that digest.
The snapshot includes the epic scheduling and blockers, each task and
subtask's identity and parent, planned lane, sequence, scheduling priority,
criteria and declared blocking links, and the validation list. The writer
and journal admission compute the snapshot from the projection and compare
it with the decision. Older approval Events retain their original
validation-only binding for replay. Open epics with those approvals are
stale.

Migration 0053 and projection cache version 36 add three derived tables.
`projection_planned_lanes` preserves the prior planned lane on the first
automatic raise at hand-off. An explicit lane edit replaces that planned
lane. `epic_blocker_exceptions` first records the issue creation Event
and current full approval ID when an agent files a task or subtask in that
epic. Its plan JSON, open target ID and qualifying link Event ID are
then set once at the first qualifying link under that same approval.
This records filing after approval independently of timestamps and moves.
The exception grants the single recorded addition and link for that plan.
`projection_legacy_blocker_continuations` records the task, historical
approval and first qualifying Event when a started agent-created blocker
has an open target in the same epic under the old validation-only approval
rule.
The qualifying Event can be the start, a later blocking link, or a move
bringing the blocker and target into the same epic. It preserves
continuation across later moves, link removal and approval changes.
The tables are rebuilt from the journal. Caller-supplied Effects cannot
write them. Prior closed epics and their historic validation-only close
bindings retain their original admission rules. New snapshot approvals,
starts and closures are evaluated from the replayed plan and recorded
exceptions without Git. After an epic's first full snapshot approval,
admission refuses validation-only approvals and `epic.closed` Events,
requiring `epic.validated-close` with current evidence.


### FID-19e1f9 — CI-failure returns

Migration `0057_ci_rework` adds the immutable `ci_rework_returns` table
with `id` (PK), `task_id`, `handoff_id` and `hold_id` (FKs) and
`record_json`. The record carries the exact hand-off/head, required check
name, workflow run ID, attempt, URL, recording actor/time, effective policy and its
default-branch source. The table permits one return per hand-off and one record per
task/head/check/run/attempt. The Event-v2 family `task.ci-failed` inserts
the receipt, moves its task from `in_review` to `in_progress`, and sets
`rework_at` on the kept hand-off hold atomically. Admission verifies the
identity, policy requirement, task state, reservation, absence of a live
review and merge state, uniqueness and exact Effects for live writes,
replay and archive import. The down migration drops the receipt table.
The journal remains canonical.

### FID-2286dd — Epic task target order

Migration `0059_epic_work_order` and projection cache version 42 add the
derived `projection_epic_work_order` table. Its integer sequence orders
builder hold inserts and run withdrawals as the journal applies them.
Triggers populate it in the same projection transaction as the source
records, including during replay and dry runs. A cache rebuild supplies
the historical order. Archive validation of schemas 56 through 58 also
derives the order during replay, retaining the archive's Event profile.
The journal's record formats are unchanged.

Every claim, start, check and hand-off for a run must bind its exact target.
This introduced `version: 1` inside `epic.pre-approve`'s `record_json`.

### FID-5f0d11 — Epic task comparison

New pre-approvals carry `version: 2`, since earlier rehearsals could bind a
run hand-off to an incorrect default-branch comparison. Replay and archive
validation refuse unversioned and version 1 pre-approvals before admitting
any of their work receipts. Run hand-offs use the existing base, head and
changed paths with the epic target as their comparison branch. Ordinary
`task.default-conflict` events (including `default-behind`) cannot return run
work to its builder. There is no new Event family or projection migration.
Ordinary ledgers and current rehearsal records retain their recovery guarantees.

### FID-11da41 — Single task acceptance currency

Migration `0060_task_acceptance_changes` and projection cache version 43
add `projection_acceptance_changes(decision_id, criterion_id, criterion_text)`.
Its composite primary key identifies a changed criterion for each
individual acceptance decision. The decision has a foreign key to
`person_decisions`; the criterion ID and text remain available if the
criterion is removed. Triggers record criterion inserts, changes to text
or ordinal and deletes against the latest single acceptance in the same
projection transaction. Future retirement fields must also participate
in this change tracking. The table is derived in journal application order,
independent of the times or issue revisions on the Events. Rebuild
reconstructs it for historical decisions, retaining all original records.
The archive schema advances to 60. Earlier archive profiles keep their
single-decision admission rule.

The existing `work.accepted` family can append a further task-bound
decision when an unstarted agent-created issue has a changed criterion
since the latest individual decision. Journal admission validates that
lapse, and derives currency from the new decision's position in the
journal. Started issues retain individual acceptance, including when
replaying historically permitted starts. A current full epic plan approval
covers changed criteria without appending another individual decision.
Only `fid accept` or a person's epic approval can supply the new decision.
The projection's derived table accepts no caller-supplied Effects.

### FID-2dec57 — Task merges into a pre-approved epic

Migration `0061_epic_task_merges` and projection cache version 44 install
`epic_task_merge_attempts` and `epic_task_merge_observations`, and the
`in_epic` task workflow state in category `started`. The attempt has `id`
(PK), `epic_run_id`, `task_id`, `handoff_id` (FKs), and `record_json`, with
one attempt per run and task. Its record binds the pre-approval's ID, the
agent, exact PR, target, head, base, tree, policy, check and review receipts,
CI attempt and method. The attribution is `epic-pre-approval`.
The observation has `id` (PK), a unique `attempt_id` (FK) and `record_json`
with the independently observed GitHub merge commit, tree, ordered parents,
PR identity, state, actual base branch, head, target tip, actor and times.
A closed unmerged PR has no merge commit, tree, parents or merge time.

`epic.task-merge-attempted` inserts the attempt before a merge send.
`epic.task-merge-observed` inserts the observation. If its facts match the
attempt and its hand-off retains the review reservation, the same Event
moves the task to `in_epic` and releases that reservation. Admission checks
both families and their exact Effects on append, replay and archive import.
The attempt also protects the task and its epic from cancellation, the task
from a parent change or review return, and the kept review reservation
from release or replacement until a confirmed unmerged closure or landing.
The archive schema advances to 61. The down migration removes the new tables
and state before records exist. After writes of these families, fix forward
from the canonical journal.


### FID-43beae — Whole-epic review evidence

The head-only format introduced here is superseded by the full landing
binding in FID-d718d6 below.

Migration `0062_epic_landing_reviews` and projection cache version 45 install
`epic_landing_reviews` and `epic_landing_review_answers`. The review table
has `id` (PK), `epic_run_id` (FK), `approval_id`, `head`, `kind` and
`record_json`. Each run, approval, head and kind is unique. The four kinds
are primary, separate, rollback and judge. The immutable record retains
the epic, run, approval, exact head, recording attribution and review
input or rollback text.

`epic.landing-review-recorded` inserts one review receipt. Admission binds
its columns and attribution to the Event, checks the currently recorded run
approval and requires the reviewer's independence from task work and other
whole-epic review sessions. A separate review requires an approved primary.
A judge requires both approvals and rollback for the same binding.
Journal admission uses the recorded plan and session history, without
requiring historical Git objects. The live writer additionally requires
a rehearsal build and the current locally observed epic branch head.

`epic.landing-review-answered` inserts one disclosure receipt, keyed by
`judge_id` (PK/FK), with `record_json` retaining the person's first
decision, reason, actor, time and exact judge binding. It accepts a person
actor and one of accept, send-back and refuse. The later landing-decision
writer owns this receipt; it supplies no landing permission by itself.
A read view reveals only the judge whose receipt has such an answer.
Both families undergo the same validation on append, replay and archive
import. The archive schema advances to 62. Before any new records exist,
the down migration removes both tables. After these records are written,
fix forward from the journal.

### FID-d718d6 — Whole-epic decision page

Migration `0066_epic_landing_review_binding` and projection cache version 49
retain the existing tables and event families. Review receipt uniqueness
covers the run, approval, head, default tip, tested tree and kind. The
`landing` field binds the full comparison. The primary receipt retains
`assessment`, with commit notes, later validation confirmations and reasons,
check effect and reason, and rollback text.

A CI receipt in `epic_landing_evidence` now also retains
`review_requirements`: the recorded default policy snapshot sequence and
digest, and the changed paths as Git bytes. Its admission checks that the
policy was recorded and the configured GitHub checks agree. Each review
and rollback receipt names its `evidence`: the current CI ID, counting
required check IDs by name, and counting before-landing check validation
IDs by validation. Journal admission recomputes the required checks and
profiles from the CI receipt's frozen policy and paths and verifies the
exact IDs against the ledger at that event. A later pass cannot qualify an
earlier review. It also checks the accounted merge and proposal commits,
approved later validation IDs, reviewer independence and receipt ordering.
Live admission checks Artifact availability and verifies the policy, paths
and full committed range against Git. The sealed view retains only the
judge's identity and bindings.

Archive schema 66 supports these receipt shapes. Earlier rehearsal CI
receipts without `review_requirements`, head-only reviews without `landing`,
and reviews without frozen `evidence` are refused with a reason on append,
replay and archive import. The down migration restores the former uniqueness
rule before new records exist. Stop the loops and accept matching scripts
and executable before writing these records. After an incompatible write,
fix forward from the journal.

### FID-1bb7e4 — Stops during a pre-approved run

Migration `0064_epic_run_stops` and projection cache version 47 install three
immutable tables. The archive schema is 64. `epic.run-stopped` records a
validated red default-branch push CI observation or a positively identified
history violation, with the run, approval, repository, both observed branch
tips, reason, actor and time. A restricted update conflict uses the same
family with the inspected automatic merge tree, conflict path bytes and
observed path restrictions. Admission checks the restriction against the
recorded approval and conflict evidence. `epic.run-stop-cleared` records a
person's reason clearing the active red-CI stop. History and restricted
update stops remain in force until withdrawal. A later red observation can
stop the run again. Pending CI and unavailable observations confer no merge
permission and create no failed-CI receipt.

`task.epic-check-returned` records the first check-definition return for one
task in one run. It names the hand-off and the restrictions observed on both
branches. The return changes the task and keeps its builder's reservation in
the same Event. A second restricted hand-off stops the run.

The first judge HOLD on a task in a run uses `review.round-recorded` to move
that task back to `in_progress` and return its own kept reservation atomically.
The next HOLD on that task in the same run records the judge's opinion without
returning the reservation. The run stop is derived from the two immutable
rounds, even after re-approval. Ordinary judge rounds retain their existing
state and comparison rules.

Pre-approval records now carry `version: 3`. Earlier rehearsal records may
have recorded a first judge HOLD without returning the task, so they are
refused with the earlier-build diagnostic. Rebuild, export, import and restore
validate the current records without needing the historical Git objects or
GitHub access. Install the new schema and executable before writing these
records. After an incompatible write, fix forward.

### FID-8134c0 — Exact-head landing checks, CI and validations

Migration `0065_epic_landing_evidence` and projection cache version 48
install `epic_landing_evidence`, with `id` (PK), `epic_run_id` (FK)
and immutable `record_json`. The event `epic.landing-evidence-recorded`
inserts a single check or CI receipt and any associated retained Artifact
rows. The receipt binds the run, current approval, epic head, default tip
and tested tree. A check records its definition, start and end observations
and output. A CI receipt records the draft's PR, required checks, current
successful workflow attempt, six job IDs, tested commit and tree artifact,
and green default CI. Admission verifies attribution, exact accounted epic
head and tree, task completion within the run, and the result and retained
Artifact references. It needs no historical Git objects.

The existing `epic.validation.pass` and `epic.validation.verify` events and
`epic_validation_results` rows gain an optional `landing` binding in the
recorded result, person-decision binding and keyed response. Admission
requires the same current run, accounted head and tree, and validates
only before-landing revisions. A check batch contains every before-landing
check validation and no later validation. Ordinary records omit the binding
and preserve their previous grammar. These passes require explicit
carry-over by the subsequent landing-completion event to count for ordinary
epic closure.

Archive schema 65 is required for the new family and landing validation
bindings. Before such records are written, stop the loops, accept a matching
executable and scripts and replay a ledger copy. The down migration drops
the new table before any such writes exist. After incompatible records are
written, fix forward from the canonical journal.
