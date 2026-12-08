# Test-suite audit: where the time goes

Task `FID-6efb81` · Routine · 2026-12-09 (NZDT; measurements on 2026-12-08 UTC)

The expensive work is repeated execution of real ledgers, git and command
processes, especially the command corpus and journal admission matrices.
The evidence supports retaining the receipts and recovery boundaries and
making their setup cheaper. It supports proposing two overlapping grammar
matrices for consolidation, subject to Mark's approval. No code, test,
fixture, dependency, timeout, check selection or policy changes are made here.

An additional problem is how time is measured: `ci_tests.py` records only a
top-level test's reported `Elapsed`. That excludes time waiting for parallel
subtests. Some of the largest groups consequently look almost free. This
affects CI balancing; local `make test` does not use the shard weights.

**Evidence and limits.** The source inspected and used for all new runs is
`9180f5cd98a0349b498a83230bf8cdc027949914` (also recorded in the CSVs).
The worktree matched
`origin/main` at the start. Read alongside
[ADR-0013](../adr/0013-reset-fid-to-a-ledger-with-receipts.md),
[ADR-0014](../adr/0014-build-the-golden-path-on-a-lean-core.md),
[ADR-0015](../adr/0015-check-projection-freshness-from-its-checkpoint.md),
[RESET.md](../../RESET.md) and the
[decisions for 1.9d](2026-10-31-reset-decisions.md#decided-2026-11-23).
The retained quality plan's test-layer distinctions remain useful; its V1
workflow and kernel scenarios are superseded by those reset decisions.

Four kinds of evidence were read or collected in this session:

- The committed [durations.json](../../.github/scripts/durations.json), last
  changed in `3a4b5676` on 2026-11-23: 499 entries of at least 0.5 seconds,
  totalling 2,309.3 reported test-seconds. This is historical ranking data,
  not the duration of a current full run.
- Retained CI JSON logs and manifests under
  `/home/mark/projects/fid/.cache/ci-shards/45567010886/`, for
  [run 45567010886](https://github.com/mbell-nzl/fid/actions/runs/45567010886),
  PR #118, 2026-11-25. The manifests identify tested merge
  `d1b12b2852e001ac57c889663bcbb6afd229140f`. All 1,273 selected top-level
  targets are accounted for in the test CSV. These logs were already on
  disk; no new CI run or download was performed.
- Retained local `fid check` results from 2026-12-06 and 2026-12-08 under
  the loop's run directories, described below. Reading a retained result
  does not establish that today's tree passes it.
- Nineteen named tests, run afresh in five sequential batches with
  `-count=1 -json -run`, on Go `go1.26.2 linux/amd64`, six visible CPUs,
  with isolated `XDG_CONFIG_HOME` and the existing Go build cache. Tests
  use guarded temporary repositories and block or stub external services.
  No full suite was run directly for this audit.

The [test measurements](2026-12-09-test-suite-audit-tests.csv) contain 1,292
rows: the 1,273 historical targets plus the 19 new results. The
[package measurements](2026-12-09-test-suite-audit-packages.csv) contain 442
rows, retaining individual CI shards, local cached results and failures.
Empty seconds mean unavailable, cached or no test files, rather than zero
execution time. Both files identify source, revision and outcome.

These are observations from different trees, machines and loads, not a
controlled before/after benchmark. They establish where to investigate;
they do not establish the speedup caused by any particular earlier change.

**What `make test` measures.** [Makefile](../../Makefile) invokes
[`ci_tests.py test`](../../.github/scripts/ci_tests.py). That first runs the
Go source classifier, then runs the race package group and the ordinary
package group sequentially, each through `go test -timeout 20m`. Go can run
packages concurrently within a group, and tests and subtests use
`t.Parallel()`. Package times and parent/child test times overlap; adding
them does not give elapsed time or CPU time.

The classifier currently finds 69 packages, with race enabled only for
`internal/checkrun`. A separate classification probe took 0.853 seconds.
There is no evidence here that broad race instrumentation explains the
current cost. `make test` neither uses coverage nor forces `-count=1`.
CI's four shards use atomic coverage, fresh execution and a different
scheduling plan. The integration build tag is absent from ordinary tests:
the integration suite is a separate cost, not part of `make test`.

Retained local results show the scale of the problem:

| Local check | Whole check wall seconds | `cmd/fid` seconds | Journal seconds | Export seconds | Loop seconds | Outcome |
|---|---:|---:|---:|---:|---:|---|
| 2026-12-06, `fde594be`, first attempt | 713.187 | 330.299 | 121.628 | 63.460 | 115.857 | Failed: `TestResetValidationChecksLoadFromDefaultBranchWithoutChangingLaneChecks`; final line `FAIL` |
| 2026-12-06, `ebbe4009`, second attempt | 507.529 | 352.992 | cached | 56.613 | cached | Passed |
| 2026-12-08, `42df46d9`, `CHK-541667` | Not retained in this snapshot | 449.597 | 168.922 | 91.035 | 206.572 | Passed |

The first two rows come from run
`2a4664367354412e97c36b3fda406d67/check-{1,2}.records.json`; elapsed time is
`finished_at - started_at`. The third comes from
`914a9b7a814d4912814d7657d72528da/check-records.json`, which keeps results
without starts. The historical failure is not a failure observed on today's
tree, and its fix is not part of this task.

The successful 507.529-second check spent at least 352.992 seconds inside
the command package. Its remaining 154.537 seconds include the other
sequential group, compilation, package scheduling and runner overhead;
the snapshots do not separate those components. Calling that remainder
"compile time" would overclaim. Integration package times in these retained
checks were about 239–241 seconds, separately. No fresh whole-suite
ten-minute wall time is claimed from the focused runs below.

Historical CI package costs give another view:

| Package | Sum across four shards, seconds | Longest shard's package seconds | Retained local seconds (`CHK-541667`) |
|---|---:|---:|---:|
| `cmd/fid` | 1,093.414 | 475.744 | 449.597 |
| `internal/journal` | 943.342 | 624.687 | 168.922 |
| `internal/export` | 393.127 | 260.908 | 91.035 |
| `internal/issues` | 109.591 | 44.317 | 17.703 |
| `internal/links` | 29.200 | 10.739 | 5.881 |
| `internal/labels` | 27.953 | 17.327 | 2.996 |
| `internal/db` | 27.105 | 9.738 | 0.994 |
| `internal/checkrun` | 26.027 | 13.173 | 15.929 |
| `internal/bootstrap` | 14.012 | 9.249 | 2.131 |
| `internal/maintenance` | 7.545 | 4.295 | 1.028 |

The CSV includes the remaining packages. CI sums repeat package startup and
fixture setup and can include waiting for parallel descendants. They are
neither an unsharded prediction nor CPU measurements. The cached CI job
metadata reports shard job times of 730, 196, 351 and 286 seconds: assigning
roughly equal reported test-seconds did not produce equal wall times.

**Fresh test measurements.** `reported` below is the top-level completion
event's `Elapsed`. `span` is the time from that test's `cont` event to its
completion event, including descendant waits and scheduling. Neither is
exclusive CPU time. Subtests count all descendant `run` events, including
intermediate groups where present.

| Package / top-level test | Reported seconds | Span seconds | Subtests |
|---|---:|---:|---:|
| `internal/journal` / `TestEmbeddedJSONValidators` | 8.35 | 8.349 | 6704 |
| `internal/journal` / `TestForgedStateMovesRefusedOnEveryJournalPath` | 0.00 | 15.586 | 261 |
| `internal/journal` / `TestMalformedCancellationHoldEnd` | 4.40 | 4.397 | 14 |
| `internal/journal` / `TestOwnedStateMovesAcceptedOnEveryJournalPath` | 0.00 | 2.749 | 68 |
| `internal/journal` / `TestRowIdentityOnEveryJournalPath` | 0.06 | 43.144 | 855 |
| `cmd/fid` / `TestBackupPacksItsCacheAfterOneHundredBackups` | 52.89 | 52.909 | 0 |
| `cmd/fid` / `TestGrammarBuiltBinaryCorpus` | 60.95 | 60.946 | 1218 |
| `cmd/fid` / `TestHoldLifecycleRefusalGolden` | 7.66 | 8.893 | 16 |
| `cmd/fid` / `TestStartRefusalGolden` | 7.64 | 7.637 | 16 |
| `cmd/fid` / `TestV3TwoWorktreesNeverHoldTheSameTask` | 12.74 | 12.741 | 0 |
| `cmd/fid` / `TestV8BackupWipeRestoreYieldsIdenticalState` | 0.00 | 35.879 | 2 |
| `cmd/fid` / `TestAdoptedExampleProcessExclusivity` | 1.23 | 1.234 | 14 |
| `cmd/fid` / `TestP24WholeTreeDescriptorProcessCorpus` | 0.87 | 2.916 | 128 |
| `internal/export` / `TestCheckResultFieldDigestGuardAndMalformedInsertFailClosedThroughCLI` | 2.52 | 2.519 | 5 |
| `internal/export` / `TestImportProcessExitAtPublicationBoundaries` | 0.61 | 0.644 | 5 |
| `internal/export` / `TestImportRejectsChangedDigestAndInstalledHistory` | 0.70 | 1.744 | 5 |
| `internal/journal` / `TestCurrentEventFamiliesRejectMalformedEffectsLiveAndReplay` | 3.66 | 3.667 | 54 |
| `internal/journal` / `TestEmbeddedJSONDifferential` | 8.21 | 9.783 | 265 |
| `internal/journal` / `TestRebuildWorkspaceIsDeterministicAtSingleProjectScale` | 9.78 | 9.781 | 0 |

The five batch wall times, including `go test` startup and compilation, were
69.369 seconds (command), 10.335 (journal), 3.057 (export), 3.630
(descriptor) and 43.616 (admission). Their cumulative child user-plus-system
CPU times were respectively 141.240, 18.501, 4.087, 5.348 and 79.944 seconds,
measured with `RUSAGE_CHILDREN`. Parallel work explains CPU time exceeding
wall time; these numbers do not attribute CPU to individual fixtures.

The parent-time omission is material. In the historical CI logs,
`TestRowIdentityOnEveryJournalPath` reports 0.1 seconds while spanning
571.175 seconds; forged state moves report 0 while spanning 133.600, and
V8 reports 0 while spanning 158.832. The current samples reproduce the
same measurement problem. `collect_durations` ignores subtests and writes
only parent `Elapsed`; its default 0.5-second filter then discards these
parents, and new or absent names weigh 0.1 seconds. A future timing fix
needs to account for descendants and pauses without double-counting them.
Even corrected test spans will need package/job wall-time validation,
because those spans still overlap and depend on the surrounding load.

**Why these groups cost time, and whether they earn it.** Judgements below
are recommendations against ADR-0013's golden path, not permission to
delete tests. An old phase number in a filename is not evidence of dead
behaviour.

| Group and evidence | Behaviour protected | Judgement and concrete next step |
|---|---|---|
| Built-binary grammar: `TestGrammarBuiltBinaryCorpus`, 60.946-second span, 1,218 subtests | Stable text/JSON refusals, exit codes, every live command's flags and arguments, no filesystem changes, in and outside a project; agents depend on this contract | **Keep** the public process boundary. `grammarRunRows` executes each observed row in both output modes, implying 2,436 fid launches in this run, plus one build. Process volume is a larger target than saving that single build. Measure launch and argument-processing cost before changing selection. |
| `TestGrammarWholeTreeClasses` and `TestGrammarWholeTreeFlagDomains`; historical reported times 16.68 and 6.8 seconds in the retained CI run | Same generated class/domain rows, both output modes, project/outside-project contexts, refusal details and unchanged-tree assertions in-process | **Merge / proposed cut**, for Mark: the binary corpus appends both row generators and uses the same `grammarCheck` assertions. Prove row/assertion parity, preserve an in-process dispatch smoke test, then consider retiring the duplicate full in-process matrices. Savings are not measured here and cannot be added to predict wall-time savings. |
| Descriptor/example process corpora: current spans 2.916 and 1.234 seconds | Typed input fields, unknown/nested input validation, help/examples and refusal before touching a project | **Keep**. These exercise input schemas and exclusivity, unlike Cobra flag grammar. Do not merge them into a mere flag inventory. Reuse a built binary where safe; preserve its genuine executable provenance. |
| Start and hold refusal goldens: current spans 7.637 and 8.893 seconds; 16 cases each | Only a live actor's hold may start/write; people alone take over or lower lanes; refusal text, JSON and no-write behaviour remain usable | **Make cheaper**, retaining every case and both formats. `newStatusFixtureAt` creates a repository, runs init, rewrites genesis, rebuilds, adds policy and commits origin policy for each case. Clone an immutable base per case; keep intentional state mutations private. Early grammar-only cases may use an empty directory only after proving the same refusal precedes discovery. |
| Lifecycle, waiting, rework, reconcile and completion command tests; historical examples: lifecycle golden 38.61s, takeover 26.82s, reconcile mixed outcomes 16.80s | Resume the right work, reject stale actors, preserve findings/approvals, record merged green work once; V1/V4/V5/V6 and kill criteria | **Keep**, with shared immutable setup as the first optimization. Domain evaluators cannot replace the adapter, recorded-history and display assertions. Reconcile retry and takeover cases protect different facts even when their setup looks alike. |
| V3 shared-ledger claims: `TestV3TwoWorktreesNeverHoldTheSameTask`, 12.741-second span | Separate processes in three worktrees must never double-hold a task, break dependency order or open two holds within a sequential epic | **Keep** the real git worktrees, concurrent claim rounds and journal audit. An in-memory selector cannot prove atomic admission across processes; share only immutable prerequisite facts. |
| Check execution: `internal/checkrun`, 15.929s in the retained local run, the only race package | A check starts before execution, records output/artifacts against the right tree, and cannot count a dirty or changed result | **Keep** the process, tree-binding and race assertions. Suite child-mode guards already bypass parent fixture allocation. Do not trade away these receipt boundaries to save startup time. |
| Journal row identity: 43.144-second span and 855 subtests; forged moves: 15.586 seconds and 261 subtests | An event cannot move the wrong issue, forge a completed task or bypass owning commands; refusal changes no journal/projection state and recovery still works on each admission path | **Keep** the selection contract already approved in 1.9d. It already uses full admission plus schema/table/reason representatives. State-move distinctions include family, subject, from/to state and legacy status; they cannot safely inherit row identity's equivalence classes. Make setup cheaper before proposing fewer paths. |
| Embedded JSON: validators 8.349-second span, 6,704 subtests; differential paths 9.783 seconds | Ambiguous/oversized nested JSON refused consistently by shared validators, journal paths and import; target remains unchanged and later valid writes/imports recover | **Keep** both layers. The first is exhaustive and mostly repository-free; the second has 16 representatives and real recovery. They are complementary. The 488.9s committed weight is stale; current code already batches prefixes and bounds four import workers. Do not propose the 1.9d split again as new work. |
| Current-event family validation (3.667s) and malformed cancellation (4.397s) | Exact ownership/cardinality and each distinct malformed rule fail closed on live and replay paths, atomically | **Keep**. Family validation has 18 distinct mutations in the inspected code. Snapshot/reset helpers may reduce repeated database creation, but each negative case and its state-preservation assertion must remain. |
| 1,000-event rebuild determinism: 9.781-second span | Projection loss, repeat replay and full state equality at realistic single-project scale | **Keep**. Scale and determinism are different from a small fixture round trip. Do not shrink the event count to make it green. |
| Export corruption, import retry and abrupt publication crashes: sampled spans 1.744, 2.519 and 0.644 seconds; package historically 91.035s locally | A backup can be installed safely, retries validate the installation, a crash leaves a complete recoverable state, and malformed history never partially installs | **Keep**. The process-exit test is stronger than an injected returned error; V8's success journey does not replace it. `exportSourceFixture.clone` already avoids rebuilding an identical source for each corruption case; keep independent writable targets and real imports. |
| V8 backup/wipe/restore: 35.879-second span, two parallel cases; unzipped-storage test historically 22.90s | Recover on a new machine and in place, retain all lean records/artifacts/read answers, store export members verbatim | **Keep**. Storage layout and restore parity are different assertions. Reuse immutable source facts where isolation allows, while retaining both loss scenarios and journal-driven restoration. |
| 100 changed backups: 52.909-second span; historically 124s | Bounded long-run backup storage, 100 remote commits, packed objects, `fsck`, scratch cleanup; explicitly required by RESET 1.2d | **Keep** all 100. It performs 100 real issue changes, exports and local bare-repository pushes. Stubbing them or reducing the loop would remove its subject. Investigate redundant setup separately; failure-packing probes can batch object creation if they preserve distinct objects and the real failure/retry. |
| Issues/links/labels and database tests; current retained package times 17.703/5.881/2.996/0.994s | Authoring fields, dependencies, ordering, atomic mutations and SQLite constraints used by `next`, reads and replay | **Keep**. Closed-token validation matrices may share a base ledger or test scalar rules directly with boundary representatives. Do not cut rejected-write/no-append assertions or schema triggers because CLI cases also exist. |
| `loops/TestV9LoopSelftest`: 206.572s in the retained local run | The real loop refuses bad contracts/unknown work and respects heartbeat, rework, usage, interruption and cleanup ordering | **Make cheaper**, keeping process representatives. `run_loop` creates and commits a git repo for each scenario and each stub exec imports Python modules again; many settings permutations repeat this setup. Move pure settings permutations to direct validation tests and keep representative subprocess runs per boundary, with explicit scenario parity. The 15-second subprocess timeout flake already belongs to `FID-178cd4`; no timeout is changed here. Python case times are not present in the Go parent result, so which inner cases dominate remains unmeasured. |
| Built-binary integration journeys, keyed corpora, V01 projection parity and concurrent writers | Actual main/exit/environment behaviour, same-key retry/conflict facts, all-table rebuild parity and shared-ledger concurrency | **Keep** the distinct boundaries. Integration `TestMain` already builds once and publishes `FID_INTEGRATION_BINARY`; it does not rebuild per test. `P24` names test current keyed operations; V01 parity still tests retained issues and projection equality. These are not obsolete just because their names predate the reset. No integration-per-test timing claim is made here. |
| V2 human-output leak tests and display goldens | People can understand status, show and recovery without kernel terminology; text/JSON remain useful | **Keep**. RESET explicitly retains V2 after retiring the validation. They are not the measured bottleneck. Consolidate repeated fixture setup rather than pruning output modes or goldens. |

Existing setup reuse matters: the command suite initializes one pristine
workspace and has `cloneReusableWorkspaceFixture`; export has independent
source clones; integration builds one binary per suite; command process
tests can sometimes re-exec the test binary via `FID_RUN_AS_FID`. The
remaining costs are not all "migrations per test" or "a build per command".
Command status fixtures still initialize and rebuild individually, and
`openReplayDB` migrates a fresh database for each admission workspace.
The migration squash and ADR-0015 freshness changes landed after the
committed durations: current migrations are baseline 46 plus 47 and 48.
That is another reason not to treat the old weights as today's profile.

**Follow-up proposals for Mark.** These are proposed task scopes, not tasks
created on the shared ledger. No cut or process change is authorized by this
report.

1. **Measure descendant time before refreshing CI weights.** Preserve
   exhaustive discovery, execution accounting, race classification and
   coverage reconciliation. Record package/job wall time alongside test
   spans and identify parallel waits. The scope touches check-defining
   scripts and is Assured. Refresh weights only from a completed run of the
   current tree. A sharding improvement must not be claimed as a speedup of
   local `make test`.
2. **Consolidate duplicate in-process grammar matrices** (proposed cut).
   Candidate wrappers are exactly `TestGrammarWholeTreeClasses` and
   `TestGrammarWholeTreeFlagDomains`. Before retiring them, prove their
   `(command, arguments, output mode, project context, assertions)` set is
   covered by the retained binary corpus and keep the in-process dispatch
   smoke test. Mark decides whether this is an acceptable cut. Do not cut
   the descriptor corpus, command coverage or binary corpus as a side effect.
3. **Clone status/lifecycle fixture bases without weakening refusal tests.**
   Compare complete snapshots, prove clone isolation and retain every
   negative/positive/recovery assertion. Extend existing helpers rather than
   introducing another parallel fixture framework. Measure the same named
   cases before/after; report package wall time only from the final checks.
4. **Make loop settings tests cheaper**, coordinated with `FID-178cd4` and
   `FID-e2796d`. Obtain inner Python case durations, preserve process and
   ordering representatives, and avoid changing timeouts as a substitute
   for removing redundant setup. `FID-375fbf` already covers Python
   test-adequacy review paths; this audit does not implement that work.

The first proposal fixes evidence; the next two address measured overlap
and setup. Pure-validator/admission sharing beyond 1.9d needs its own
selection contract and evidence. No cut is proposed for V3–V9, crash
recovery, the full-state comparisons or the 100-backup regression.

**Reproducing and interpreting the measurements.** Every fresh batch used
`go test -count=1 -json -run '^(<names joined with |>)$' <package>`:

| Batch | Package | Exact top-level names |
|---|---|---|
| command | `./cmd/fid` | `TestBackupPacksItsCacheAfterOneHundredBackups`, `TestGrammarBuiltBinaryCorpus`, `TestHoldLifecycleRefusalGolden`, `TestStartRefusalGolden`, `TestV8BackupWipeRestoreYieldsIdenticalState`, `TestV3TwoWorktreesNeverHoldTheSameTask` |
| journal | `./internal/journal` | `TestEmbeddedJSONDifferential`, `TestCurrentEventFamiliesRejectMalformedEffectsLiveAndReplay`, `TestRebuildWorkspaceIsDeterministicAtSingleProjectScale` |
| export | `./internal/export` | `TestImportRejectsChangedDigestAndInstalledHistory`, `TestCheckResultFieldDigestGuardAndMalformedInsertFailClosedThroughCLI`, `TestImportProcessExitAtPublicationBoundaries` |
| descriptor | `./cmd/fid` | `TestP24WholeTreeDescriptorProcessCorpus`, `TestAdoptedExampleProcessExclusivity` |
| admission | `./internal/journal` | `TestForgedStateMovesRefusedOnEveryJournalPath`, `TestOwnedStateMovesAcceptedOnEveryJournalPath`, `TestRowIdentityOnEveryJournalPath`, `TestMalformedCancellationHoldEnd`, `TestEmbeddedJSONValidators` |

Each batch exited 0; its last package output line was respectively
`ok github.com/mbell-nzl/fid/cmd/fid 68.653s`,
`ok github.com/mbell-nzl/fid/internal/journal 9.791s`,
`ok github.com/mbell-nzl/fid/internal/export 2.527s`,
`ok github.com/mbell-nzl/fid/cmd/fid 2.984s` and
`ok github.com/mbell-nzl/fid/internal/journal 43.155s` (whitespace normalized).
All 19 selected parents have run and pass events, with no failed descendants.
The CSV inventory was compared with all four retained CI manifests:
`PASS audit evidence: 1273 historical targets accounted for; 19 targeted tests passed`.

Raw fresh JSON logs and measurement scripts are in
`/tmp/fid-suite-audit/` for this session; the CSVs preserve the report's
measurements without committing those large logs or changing CI scripts.
To reconstruct them, keep top-level pass/fail/skip events for reported
seconds, pair each with its `cont` (or `run` when not parallel) timestamp
for span seconds, and count descendant run events. Package rows come from
events without `Test`, or from retained check output; cached results stay
explicit. Do not sum ancestor/descendant spans or infer missing timings.

No behaviour changed, so a new failing behaviour test was not applicable.
Required lane checks run once through the loop's `fid check` after the last
commit; their outcomes and last output lines belong in `LOOP_REPORT` on
that committed tree. This report makes no advance claim about those checks.
