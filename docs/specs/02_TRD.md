# TECHNICAL REQUIREMENTS - fid

> **Superseded in part by the reset (2026-12-09).**
> [ADR-0013](../adr/0013-reset-fid-to-a-ledger-with-receipts.md) replaces the
> kit/backend capability contract, policy ownership, ledger placement and
> pre-dogfood convergence rules. [ADR-0014](../adr/0014-build-the-golden-path-on-a-lean-core.md)
> removes the kernel domains, operations, schemas and authority/recovery
> protocols below: Activations, Envelopes, Obligations, Claims/Runs, Gates,
> Evidence Records, Stops/Attention and Concerns. Historical package names
> and phase contracts are not current implementation requirements. The Go CLI,
> canonical journal and derived SQLite architecture remain; `RESET.md`, the
> reset decisions and current CLI/loop specs govern the lean core. The older
> body awaits a post-trial rewrite.

This document defines fid's aligned target architecture. The current codebase
contains pre-ADR-0011 packages and schema that are removed or replaced through
the implementation roadmap; their presence does not make them forward
contracts.

## 1. Stack

| Area | Decision |
|---|---|
| Language | Go, current project toolchain |
| CLI | `spf13/cobra` and `pflag` |
| Durable log | Append-only UTF-8 JSONL |
| Projection | SQLite through `modernc.org/sqlite` |
| Migration runner | `golang-migrate/migrate` until the pre-dogfood baseline is consolidated |
| Machine serialization | Standard-library JSON |
| Tests | Standard `testing` plus existing `testify` usage |
| Distribution | One local static-style CLI binary; no daemon or server |

The YAML runtime dependency becomes removable when the universal YAML output
and retired configuration inputs leave the code. TOON and universal Markdown
rendering add no target dependency. Purpose-built Human projections should use
the standard library unless a later dependency decision proves a need.

## 2. Architecture

Dependencies point inward:

```text
cmd/fid                       CLI and JSON transport adapters
   |
   +--> Issue tracker domain  Issues, workflows, ACs, labels, links, readiness
   +--> Work domain           Envelopes, Claims, Runs, Stops, Attention
   +--> Evidence domain       Registrations, Attempts, Receipts, Evidence
   +--> Review domain         Reviews, Findings, Concerns, Deviations, Outcomes
   +--> Projection domain     Context, completion, Human brief, telemetry views
   |
   +--> journal port          canonical append and ordered replay
   +--> projection port       SQLite transactions and queries
   +--> executor port         registered local process execution
   +--> repository port       Git/worktree identity and reconciliation facts
```

Rules:

- CLI code parses input, maps typed errors, and renders output; it owns no
  business policy.
- Domain operations return complete atomic effects and do not write SQLite
  directly.
- The journal adapter owns canonical event serialization and append locking.
- The SQLite adapter applies accepted events and owns no policy choices.
- The executor resolves immutable registrations; it never accepts replacement
  argv, cwd, environment, timeout, success, network, credential, write, or
  retention policy from the caller.
- Repository inspection reports facts; kit policy interprets risk and scope.
- The V2 adapter uses documented JSON operations only. It never reads `.git/fid/`,
  journal files, or projection tables.
- The in-memory fake implements the same semantic port only for tests and
  controlled fixtures.
- `cmd/fid/integration` is a test-only real-process adapter: its tagged
  journeys execute the built CLI in isolated workspaces. In-process command,
  SQLite, journal, and projection tests remain in their ordinary owning
  packages so the integration gate does not rerun the default suite.

Phase 21 keeps the recorded package boundaries: Work Envelope, Activation,
and generic Run logic are owned by `internal/workflow`; generic authority
replaces V1 role policy inside `internal/policy`; generic Claim behavior
replaces the V1 implementation inside `internal/claims`; and Gate
Registration, executor, Receipt, Artifact, and Evidence logic are owned by
`internal/evidence`. The slice does not create parallel `internal/envelopes`,
`internal/authority`, `internal/executor`, or `internal/artifacts` packages.
`internal/bootstrap` and the init/rebuild adapters own the role-free
`project.initialized` Event-v2 fixture. The generic evaluator in
`internal/validation` is called by both terminal-success Issue transition and
Envelope completion; neither adapter duplicates its rules.

Phase 23 adds exactly one package and removes exactly one. `internal/review`
owns Review, Finding, Concern, Deviation, Decision Reference, Human Outcome,
and requirement-reference rules. `internal/requirements` is removed with V1
requirement authoring. `internal/links` is restricted to Issue endpoints;
requirement traceability lives only in `requirement_issue_links`. The exact
reconciliation is in `../docs/phases/phase-23/execution-scope.md`.

## 3. Versioned Backend Capabilities

Capability versions evolve independently of the fid product version.

| Capability ID | Semantic boundary |
|---|---|
| `workflow.state.v1` | Issues selected by Work Envelopes, Runs, ordered Events, and current projections |
| `workflow.transitions.v1` | Atomic expected-revision transition evaluation and typed rejection |
| `work.claims.v1` | Claim acquire, renew, release, expiry, supersession, and conflict semantics |
| `kit.activation.v1` | Cross-resource prepare, component, commit, abort, finalize, and recovery state |
| `evidence.gate-definitions.v1` | Immutable Gate Definition Registration, authorization, binding, and resolution |
| `evidence.receipts.v1` | Execution Attempts and immutable terminal Receipts |
| `evidence.freshness.v1` | Obligation absence, record validity, Artifact availability/policy, and target freshness |
| `reviews.coverage.v1` | Immutable Review coverage, verdict, evidence, and zero-or-more Findings |
| `human.outcomes.v1` | Provenanced Human checks, Decisions, approvals, and risk acceptance |
| `attention.v1` | Typed deduplicated Attention lifecycle |
| `telemetry.trajectory.v1` | Run-bound observed economics, retries, failures, and interventions |
| `export.portable.v1` | Versioned backend-neutral validation, export, and import semantics |

Discovery returns product/version, supported backend-port range, each
capability/version/schema range, binary availability, limits, and accepted
trust sources. Missing or incompatible capability returns typed unavailability;
it returns a Stop only after the Stop capability exists.

### 3.1 Phase 21 qualification boundary

Phase 21 fixes the complete availability matrix in its slice contract. An
operation used by the one-Issue walking skeleton does not make its semantic
capability available when recovery, parallelism, import, or another required
behavior is deferred. Availability is derived from binary and migration state,
cannot be caller-declared, and has no partial or experimental value.

Kit-mode Actor identity, capabilities, producer, and provenance resolve only
from the active Kit Activation authority profile. Callers pass an Actor
reference and cannot augment it. Gate Registration similarly resolves a
finalized activated Gate Definition before any Envelope may reference it.

The Phase 21 executor is a standard-library local process adapter, not an OS
containment boundary. It enforces structured argv without a shell, exact
contained cwd, a closed environment allowlist, timeout/output ceilings,
credential-name policy, redaction, and contained Artifact paths. It accepts
only `sandbox:none`, `network:allowed`, and `write:allowed`; registration
rejects stronger unsupported values. There is no automatic process/agent
respawn or Run continuation.

The complete Phase 21 wire surface, including closed input/result/error/live
schemas and process exits, is
`../docs/phases/phase-21/public-interface.md`. The live legacy caller and
reader/writer disposition is
`../docs/phases/phase-21/v1-convergence-inventory.md`.

## 4. Contract Rules

Phase 22's recovery amendment under DEC-180/184..187 is Human-approved in
DEC-188: `../docs/phases/phase-22/contracts.md`, `public-interface.md`, and
`schema.md` in the same directory. The delivered amendment keeps
Run/Stop/Attention/budget/Activation rules in `internal/workflow`, leases in `internal/claims`, observed
execution in `internal/evidence`, and shared guards in `internal/validation`.
Read-only repository observation extends the existing `internal/project`
adapter. It adds no package or dependency. The live package reconciliation and
gate reach are recorded in `../docs/phases/phase-22/execution-scope.md`.

DEC-184/185 define the accepted refinement: public-interface section 2.1
enumerates the 23 activated action names and bootstrap exclusions; contracts sections 3.1/3.2
define canonical dirty/reconciliation digests. Caller-supplied targets use the
same digest grammar; replay/import never translate historical digests into
fresh proof. DEC-187's `kit-contract-mapping.md` records the kit coordinator's
recovery-export binding and derived-terminal-state adapter obligations, with
production conformance deferred to Phase 26 qualification.

The delivered matrix enables Attention, activation recovery, and portable
export/import with complete scoped conformance evidence (DEC-220). Claims
recovery does not by itself qualify `work.claims.v1`: parallel scope semantics
remain Phase 25, so that capability remains unavailable. Phase 22 final
acceptance is recorded in `../docs/phases/phase-22/qa/final-acceptance.md`.

Phase 23 qualifies `reviews.coverage.v1` and `human.outcomes.v1` after the
Review, Finding, Human Outcome, Attention resolution, V1 removal, and portable
recovery proofs in `../docs/phases/phase-23/tasks/task-4-done.md` through
`task-16-done.md`. The final `attention.v1` limit reports
`human_outcome_resolution:true`. Its three changed rows use the exact limits
and trust sources in `../docs/phases/phase-23/contracts.md` section 15.
`work.claims.v1` remains unavailable under Phase 25 ownership and
`telemetry.trajectory.v1` under Phase 26 ownership (phases renumbered by
DEC-272).

- JSON objects include a schema or contract version at the operation envelope
  or record level.
- IDs are opaque stable strings. Consumers do not parse prefixes for behavior.
- Enums serialize as lowercase kebab-case.
- Times are UTC RFC 3339 with sub-second precision where available.
- Unknown required enum values or unsupported major versions reject.
- Mutations accept an idempotency key and expected revision where concurrency
  or retry is possible.
- Successful mutation responses name the canonical entity and Event identity.
- Errors contain stable `code`, `category`, `retryable`, Human message, subject,
  and optional structured details. Human message text is never control flow.
- Full logs, secrets, credentials, and raw environment snapshots are forbidden
  in normal JSON responses and journal payloads.
- Phase 21 mutation retries use a durable operation/project-scoped idempotency
  key and canonical request digest; same key/digest replays the stored result,
  while a changed digest conflicts without an Event.

## 5. Semantic Operation Groups

Exact CLI spelling is accepted with the owning implementation phase; these
semantic operations bind every transport.

### 5.1 Work and projections

- create/get/revise/activate/complete Work Envelope;
- list actionable work with typed non-actionable reasons;
- get context, changed-since, resume, completion/evidence, Attention, and Human
  brief projections;
- evaluate and atomically apply expected-revision transitions.

Work operations first validate active Kit Activation. Activation disagreement
blocks normal workflow and leaves only discovery, inspection, and recovery
operations available.

### 5.2 Claims, Runs, Stops, and recovery

- acquire, renew, release, expire, or authorizedly supersede a Claim;
- start/terminalize a Run and record incremental observed telemetry;
- record/resolve a typed Stop and raise/resolve deduplicated Attention;
- recover interruption by terminalizing the prior Run, reconciling repository
  state, disposing the prior Claim, and creating the linked successor Claim/Run
  atomically.

One Issue permits one active mutation Claim. Parallel mutation requires
distinct Issues, worktrees, and provably disjoint scopes. Lease mismatch,
unknown liveness, unsafe repository state, or active prior-revision mutation
rejects without partial effects.

Run start binds the Run Actor to the active Claim's Actor; releasing or expiring
the Claim retains its durable history. Phase 23 Review independence reads
mutating Claim history and Runs under those Claims. A separate Run-only Actor
is therefore a diagnostic query fixture, not a state the accepted CLI creates
(DEC-239); the binding and retained history are not relaxed for validation.

### 5.3 Registered execution and evidence

- register and resolve immutable Gate Definitions;
- append an Execution Attempt before spawn;
- execute locally with live output and produce one terminal Receipt;
- ingest a qualifying external attested Receipt;
- link Evidence Records and evaluate applicable Obligations.

Receipt acceptance verifies the exact registration and binding resolved at
start. Abandoned Attempts remain visible and never pass. Evidence evaluation
returns absence, validity/freshness, and Artifact availability separately.

### 5.4 Review and judgment

- record a Review Record and Findings;
- record nonterminal addressed assertions and later independent Finding
  resolution or reasoned inapplicability, with terminal dispositions committed
  atomically in their qualifying Review Event;
- record Concerns, Deviations, Decision References, and Human Outcomes;
- raise, list, and resolve Attention through the qualifying outcome/fact.

Project prose remains referenced by path plus repository identity/digest. fid
stores no editable Decision, QA Plan, Validation Contract, handoff, or
completion-report body.

### 5.5 Recovery and activation

- validate, create, and import Portable Recovery Exports;
- prepare, record component state, commit, abort, finalize, inspect, and recover
  Kit Activation.

Activation has one durable point of no return. Before it, recovery restores the
old active set; after an irreversible backend commit, recovery completes the
new set forward.

## 6. Journal And Projection

Each canonical Event contains:

- event and schema identity;
- aggregate type, aggregate ID, and monotonic aggregate sequence;
- occurred/recorded time, Actor, producer, correlation, causation, and
  idempotency key;
- repository identity when observed or affected;
- one typed payload sufficient to apply and rebuild the durable fact; and
- integrity metadata required by export and maintenance.

The writer holds a project-scoped exclusive lock across catch-up, validation,
append, fsync, projection transaction, and projection metadata update. A failed
validation or append has no projection effect. A projection failure after a
durable append leaves a detectable catch-up condition; the next operation
replays before accepting a new write.

Projection tables may normalize current query state, but canonical history is
never inferred from row update timestamps. Rebuild and live application use
the same event appliers and must produce semantic parity.

Full rebuild owns one SQLite connection and a bounded cache of prepared
Effect-write and projection-metadata statements for that rebuild only. It
retains one transaction and checkpoint update per Event, all validation and
foreign-key checks, and the existing rebuild-only durability settings.
Statements and the connection are released on success or failure before the
staged projection can replace the installed database. Live writes and catch-up
retain their existing transaction path (Phase 23 DEC-238).

### Checkpoint freshness and admission state (ADR-0015, FID-627185)

After the applied-file check below, a command reads only the line ending at
`projection_meta.journal_file` and `journal_offset`. Migration 48 records a
raw SHA-256 line receipt bound to that Event's ID and canonical hash, so this
comparison neither decodes nor validates an applied Event (including older,
noncanonical JSON). Live appends record the physical line's receipt, including
any unterminated whitespace tail that precedes the appended JSON on that line.
A changed or missing checkpoint rebuilds with full
validation. A newly inserted file before the checkpoint also rebuilds.
An unterminated EOF checkpoint matches only while it remains at EOF;
growth of that physical line, including a newly appended newline, rebuilds
so validation, line receipts and physical line numbers match full replay.
When the checkpoint matches, only subsequent lines are decoded, validated
and projected. Pending whitespace-only lines must also fit replay's stored
line budget before freshness reports clean. Valid blank tails apply no Event.

Migration 48 also adds local admission indexes: `projection_event_ids`
records every applied ID, its canonical Event hash, raw line receipt,
physical line, file and occurred date; `projection_aggregates` records each
Event-v2 aggregate's last sequence; `projection_dates` records each dated
Event ID date's last sequence. Catch-up looks up only the keys used by new
Events, with an overlay for earlier pending Events. It shares replay's
shape validation, repeated-ID, dated-ID order and aggregate sequence rules,
messages and physical line numbers. It preflights pending lines before
applying any, as full replay does. These indexes advance in the same
transaction as Effects, file records and the checkpoint. Rebuild recreates
them from journal bytes. Projection cache version 29 requires older
installed projections to rebuild rather than trust incomplete indexes.

Writers retain the exclusive lock across freshness, command validation,
append/fsync and projection, but none of these steps scans applied Events.
Aggregate and dated Event ID allocation use the same admission indexes;
numbered imported pieces' last applied dates come from their receipts.
Raw journal APIs without a usable projection checkpoint retain their scan
fallback.
Changed-file digest verification (including racy timestamps), validation by
a different fid build, and full validation on rebuild, import, restore,
export and explicit maintenance remain unchanged. File digests may still
read applied bytes; they do not decode or admit applied Events.
`check:fresh-reads`, required by no lane, verifies a normal `status` and a
write after a same-size applied edit with restored mtime, followed by
`maintenance check` reporting the damaged line.

### Explicit journal integrity verification (ADR-0015, FID-f402cc)

`fid maintenance check` validates the entire journal before touching its
installed SQLite projection. It shares replay's physical line reader,
stored-line budget, Event decoding, canonicalization and hashing, admission
validators, Event ID tracking, dated-ID ordering and aggregate sequence
checks. Accepted Events are applied with replay's projector to a private
in-memory database initialized with the shipped migrations, so rules that
read prior state and Effect preconditions are checked too. A rejected Event
rolls back in that database and advances no identity or sequence tracker.
Neither canonical history nor the installed projection is written during
validation; unchanged size and modification time never bypass the scan.

Validation continues after each rejected line and reports its absolute file
and physical line as a `journal` error finding. Later findings explain that
they follow an earlier failure and that rejected Events are absent. At 100
journal findings validation stops, with the hundredth finding including the
stop notice. An invalid journal skips projection refresh and all structural
checks, leaves `info` counts at zero, and reports a warning that those checks
were skipped. A valid journal proceeds through ordinary projection catch-up
and the existing maintenance checks. The CLI's result shape, severity limits
and warning promotion remain unchanged. `check:journal-verify` is a named
validation check, required by no lane, for this behavior.

### Applied journal files and replay validation (ADR-0015, FID-db5e83)

`projection_meta` retains its checkpoint shape. Migration 47 adds local,
derived bookkeeping: `projection_files` stores each applied file's name,
size, nanosecond modification time, applied-byte count, SHA-256 digest of
those bytes, and nanosecond recording time. Completed files cover the whole
file, including blank bytes; the checkpoint file covers the prefix ending
at its checkpoint offset. Rebuild, replay and catch-up derive these records
from the bytes they read. Each projected append updates the file record in
the same transaction as the Event and checkpoint; advancing into a later file
also records the preceding files' completed bytes. Export carries journal
bytes rather than this local metadata, and import derives new records.

Before inspecting its checkpoint, fid stats every recorded file. Equal size
and modification time are trusted only if the modification time precedes the recording time by more than two
seconds, conservatively covering coarse filesystem timestamps. Otherwise fid
hashes the applied prefix again. An equal digest refreshes the stat record
without rebuilding; a grown checkpoint with an equal prefix catches up.
Completed files are hashed in full, so added bytes there trigger a fully
validated rebuild even when the previously applied prefix still matches.
Stat refreshes use the journal write lock. A fresh reader tries it without
waiting; if another command holds it, the reader defers only the stat write
until an uncontended invocation. Hash verification still runs, and a changed
history takes the ordinary locked rebuild path.
A different digest, a missing file or a file shorter than its applied prefix
causes a fully validated rebuild. Command output warns with each changed
file's absolute path: text on stderr, JSON in the envelope's `warnings[]`.
Malformed edited history refuses and leaves the installed projection intact.
Backup refreshes the projection before creating its export, just as
`export create` does. The journal lock covers only that refresh; backup's
transport commands run outside it. A failed refresh follows backup's existing
export-failure path and publishes no archive.
An intentional same-size edit with a restored, older trusted modification
time remains outside stat detection, as ADR-0015 specifies.

`projection_validation` records the VCS revision and modified flag of the fid
build that last validated the whole journal. A different build replays into
a disposable projection to check all admission rules, including stateful
rules, then records itself without replacing an otherwise fresh projection.
A build with no VCS revision validates once per process and installed
projection file; it cannot trust an empty build record from another process.

Initialization verifies staged rebuilds logically: it discovers all tables
from `sqlite_master`, compares schemas and every row in primary-key order
(with all-column ordering for legacy tables without a key), and excludes
only `projection_files.recorded_at_ns` and the two build-identity columns
from equality. Recording times must fall within initialization and the build
record must exist and match this fid. All canonical fields, applied-byte
counts, digests and file stats remain subject to equality (PDN-18667b).
The verifier and parity/refusal test snapshots use the same comparison
helper. Tests validate the three local columns separately and continue
comparing journal files byte for byte (PDN-3ec458).
Each compared value retains its SQLite storage class and lossless contents:
NULL, integer, real, text and BLOB remain distinct. Text and BLOB bytes are
preserved exactly, including invalid UTF-8, and real values retain all binary
precision. Declared timestamp types do not normalize the stored text before
comparison.

## 7. Concurrency And Idempotency

- Aggregate sequence and expected revision detect stale writers.
- Idempotency keys are scoped to operation/project and bind a request digest;
  replaying the same key and digest returns the original result, while a
  different digest conflicts.
- One logical mutation appends one atomic Event transaction or no Event.
- Claim and active-revision uniqueness is enforced by domain validation and
  projection constraints as corruption backstops.
- A Receipt has a unique Execution Attempt; a Review is immutable; an Evidence
  Record never overwrites prior proof.

## 8. Security And Trust

- The CLI is not a remote security boundary. Kit-mode protected authority is
  established by active-version provenance and explicit grants, not a role
  string.
- Standalone Issue inventory commands cannot create protected Human Outcomes or
  trusted Receipts.
- Gate registration binds project, overlay, repository/worktree, approved
  scope, definition digest, and authorization provenance.
- Execution uses structured argv without a shell by default, explicit working
  directory, bounded timeout, environment allowlist, output limits, and the
  registered sandbox/network/write/credential policy.
- Control characters and secrets are removed or escaped before persistence and
  Human rendering. Redaction happens before excerpts and hashes are exposed.
- Artifact paths are content-addressed or stable opaque references and cannot
  escape configured roots.
- Direct SQL remains an unstable maintainer diagnostic and is never a machine
  integration or public schema contract.

## 9. Performance Targets

| Operation | Target |
|---|---|
| Common Issue/actionable query at 10k Issues | p95 under 500 ms on reference hardware |
| Single journal append plus projection | p95 under 100 ms excluding gate execution |
| 100k-Event full rebuild | under 30 s on reference hardware |
| Capability discovery | under 100 ms |
| Receipt/evidence evaluation for one Envelope | under 500 ms at representative Obligation volume |

Targets include deterministic benchmark fixtures and may not be weakened to
accommodate a regression. A performance tier remains evidence-gated under
ADR-0011.

For Phase 21, the 100k-Event reference instance is Linux/amd64 on an AMD Ryzen
7 5700G with six exposed logical CPUs and 8,133,236 kB recorded memory, using
Go 1.26.2. Evidence also records the exact kernel, `GOOS`/`GOARCH`, toolchain,
logical CPU count, CPU model, and memory visible to the process. Acceptance is
three consecutive fresh one-iteration benchmark processes on that instance;
every sample must self-assert parity and complete below 30 seconds. Best-of or
median tolerance is not accepted. The general benchmark gate retains the same
per-sample failure assertion. An unavailable reference instance is `BLOCKED`,
and a slow sample requires causal optimization rather than threshold change.

## 10. Pre-Dogfood Convergence Rules

- Replacement contracts and tests land before displaced V1 code is deleted in
  each buildable slice.
- No compatibility adapter, old-journal upgrader, reported-gate importer, or
  universal format shim is added.
- The current migration chain is development history, not a product promise.
  The final convergence slice creates one clean supported baseline and proves
  init, rebuild, export/import, and conformance from that baseline.
- No implementation task may rely on a logical entity until its accepted
  physical DDL and Event payload are recorded in `03_TRD_SCHEMA.md` for that
  slice.

*Last updated: 2026-10-03 (Phase 23 wrap; package boundary and qualified capabilities)*
