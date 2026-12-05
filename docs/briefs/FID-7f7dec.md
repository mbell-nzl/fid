# Brief: FID-7f7dec, fid check runs a limited number of checks at once (Assured)

Approved by Mark, 2026-12-05. fid task FID-7f7dec, the second of two in
epic FID-d17fa9 (parallel worktrees), after FID-fa6a62. It has no RESET
row, so commits use the footer `Refs: RESET FID-7f7dec`. It is Assured
because the limit lives in `internal/checkrun/**`, an Assured path. fid's
loop builds and reviews it. Where this brief and the repo disagree, park
with the question instead of guessing.

Resume decision `PDN-cbbd52`, answered by the orchestrator (Claude) under
Mark's delegation, clarifies the wait output below: suppress wait lines in
`--json` mode to preserve the existing `fid-cli.v2` transport.

## Why

Mark wants two worktrees working at once at times: one loop working through
well-defined tasks while other work goes on. The ledger already allows it
(RESET V3 and V11 passed at phase 3's close). The limit is test suites.
Two full suites at once slow each other enough to have pushed `cmd/fid`
past Go's ten-minute test timeout (AGENTS.md). So `loops/README.md` says
"Run one loop per machine", because nothing makes suites take turns.

Under the orchestrator's `orch.py`, builders took turns only because their
prompt told them to prefix full suites with `flock` on a shared file.
Mark chose to have fid enforce it (option A, 2026-12-05). The limit must be
configurable, because faster hardware may not want it (criterion 2).
FID-fa6a62 has already made `fid check` the one place full suites run in
the loop.

Read first: `internal/checkrun/` (`check.go`: `Run`, `start`, the
process launch), `internal/operationlock/lock.go`,
`internal/config/user_config.go`,
`docs/specs/04_TRD_CONFIG.md` section 2.2, the CLI spec's `fid check`
and `fid status` sections, `loops/README.md`, and
`cmd/fid/integration/concurrent_loop_test.go` with the `check-concurrency`
target in the Makefile and `.fid.toml`.

## Approved design

- **Check slots per ledger.** Every check run that fid starts takes one of
  N slots for its ledger before it starts, and gives the slot back when its
  process ends. That covers `fid check`, the loop's checks and
  `fid epic validation verify`. N comes from user config (below).
  - Slots are `flock`s beside the ledger, like `operationlock`'s
    (`<common dir>/fid-operations`), one file per slot. The kernel frees
    a slot when its owners exit. A guardian retains the slot if the invoking
    fid dies, kills the check's process group and waits for it to stop before
    releasing the slot.
  - Waiting holds no journal write lock, so other fid commands, writes
    included, carry on meanwhile.
  - Take the slot before the `check.started` record, so `started_at` and
    the check's timeout measure the run, not the wait. Waiting has no
    timeout of its own, since each running check is bounded by its own.
  - Ctrl-C while waiting ends the wait and records nothing.
- **Seeing the wait.**
  - In text mode, a waiting check prints one line to standard error, naming
    what holds each slot: the task, the check, its worktree and since when.
    In `--json` mode it prints no wait line: success is one JSON envelope on
    standard output, and failure is one JSON envelope on standard error,
    preserving `fid-cli.v2`. JSON callers can see the wait through `fid status`.
  - `fid status` shows every check that's waiting and what holds the
    slots. JSON adds this as an optional field, an additive change.
  - Each slot file records its holder, so another process can read it.
- **The setting.** In user config (`$XDG_CONFIG_HOME/fid/config.toml`,
  beside `[backup] target`):
  ```toml
  [checks]
  max_parallel = 3
  ```
  - A positive integer, default 1 when it's missing. To lift the limit,
    set a number above your worktree count. There's no "unlimited" value.
  - Extend the strict user-config reader to accept this table and key and
    an integer value. A malformed value or unknown key makes `fid check`
    refuse with `invalid-argument`, naming the file and the key.
  - The config spec documents it in section 2.2.
- **The loop.** Replace `loops/README.md`'s "Run one loop per machine"
  paragraph. Several loops may run, each in its own build worktree, and
  fid's check slots keep their suites from overlapping. Until FID-24f136,
  a loop's startup reconcile also marks ready the draft PRs of other epics'
  tasks, so give each loop its own `LOOP_EPIC`. Confirm that the builder
  prompt, after FID-fa6a62, runs full suites only through `fid check`.
- **The check for the epic's validation.** Add `[checks.check-slots]` to
  `.fid.toml`, in no lane, running `make check-check-slots`, which runs the
  named test below through `$(NAMED_TEST)`, as `check-concurrency` does. The
  orchestrator adds the epic validation after merge.
- **Out of scope:**
  - a machine-wide limit across ledgers;
  - FID-24f136;
  - the builders' targeted `go test -run` commands, which take no slot.

## Required work and evidence

1. TDD, failing tests first:
   - **The named test, an integration journey.** Two worktrees share one
     ledger, and each runs `fid check` on its own held task. The check
     sleeps and writes its start and end times. With `max_parallel` unset
     the two runs never overlap, and the waiting one shows in `fid status`.
     With `max_parallel = 2` they overlap.
   - A write such as `fid issue create` succeeds while a check waits.
   - A killed slot holder frees its slot.
   - Ctrl-C while waiting records no start.
   - Malformed and unknown user-config values refuse.
   - `started_at` comes after the wait.
2. A mutation sweep, as for Assured work: one temporary mutation per rule
   (slot count, the default of 1, the slot taken before the start record,
   no write lock while waiting, the slot released on exit), each caught by
   a test. Put the table in the report.
3. The decisions record: a short "Decided 2026-12-05 (FID-7f7dec)" entry,
   with Mark's option A and the setting.

## Real-ledger boundary

Every fid worktree shares Mark's live ledger under the git common directory.
Never run the installed fid, a freshly built fid or the loop with real fid in
fid's checkout, except the fid commands your prompt allows. Tests use
temporary repositories. A manual probe builds fid to a temporary path and
uses a temporary repository and a temporary `XDG_CONFIG_HOME`. Never run the
real gh, codex or claude in tests or probes, and push nowhere.

## Checks and completion report

Use targeted tests while working, and run the required checks once through
`fid check` after your last commit, as your prompt describes. If your
prompt doesn't describe that yet (FID-fa6a62 not merged), run each once,
one at a time, after the last change: `make fmt-check`, `make lint`,
`make test`, `make build`, `make check-loop-selftest`, and
`go test -count=1 -tags integration ./cmd/fid/integration/...`. A command
that didn't finish didn't pass.

The report (at `LOOP_REPORT`) covers what changed and why, the Assured lane,
failing-first evidence, the mutation table, each check with its last output
line, decisions and deviations, a `## Rollback` section, and anything left
over. Commit with Conventional Commits and the footer above, without a
co-author line, and leave the worktree clean.
