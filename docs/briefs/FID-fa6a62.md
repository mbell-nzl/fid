# Brief: FID-fa6a62, the builder's fid check counts (Standard)

Approved by Mark, 2026-12-05. fid task FID-fa6a62, the first of two in epic
FID-d17fa9 (parallel worktrees). It has no RESET row, so commits use the
footer `Refs: RESET FID-fa6a62`. fid's loop builds and reviews it. Where
this brief and the repo disagree, park with the question instead of
guessing.

## Why

Every loop task runs its full suites twice:

1. The builder runs them in its own session, because `loops/prompts/builder.md`
   says "Run the repository's required checks" and every brief's checks
   section lists the suites.
2. Then `loops/loop.py` runs `fid check` (the `fid(cwd, "check", ...)` call
   before the push), which runs the same suites again.

Measured from the ledger and the loop's run directories on 2026-12-05.
Since 2026-11-28 the loop's 14 `fid check` runs took 3.5 hours in total:
`make test` took 650–760 s (once 1,875 s), the integration suite 158–190 s,
and the rest under a minute. Before almost every one, the builder had run
the same suites (`make test` 550–830 s, integration 105–178 s). 13 of the
14 passed first time. Go's test cache doesn't help: Codex's sandbox uses
its own `GOCACHE` (`.codex/config.toml`), and the integration suite runs
with `-count=1`.

The one failure (CHK-791783, 3.1a, 2026-11-28) was `cmd/fid` passing Go's
default ten-minute test timeout on the loop's colder cache. `ff6fac1d`
fixed that by giving local `make test` CI's 20-minute timeout. CI still
runs every merge on a cold cache, so a warm cache in the builder's sandbox
is acceptable (criterion 2).

Read first: `loops/` (loop, README, prompts, selftest),
`docs/specs/LOOP_CONTRACT.md`, `internal/show/check_state.go` and
`internal/checkread/evaluate.go`, and the loop journeys in
`cmd/fid/integration/` (`first_loop*_test.go`, `loop_*_test.go`).

## Approved design

- **The builder runs the full checks once, through fid.** In
  `loops/prompts/builder.md`, replace "Run the repository's required checks
  and record their last output lines." with instructions that:
  - while working, run targeted tests only: named tests with `go test -run`,
    or a small package. Never a whole `internal/journal`, `cmd/fid` or
    `internal/export` package (about 90% of CI test time), and no full
    suites (`make test`, `make lint`, the integration suite and the like);
  - after the last commit, run
    `"$LOOP_FID" --json check --hold "$LOOP_HOLD" --actor "$LOOP_ACTOR" --idempotency-key "$LOOP_SESSION-check-<n>"`,
    with `<n>` counting attempts from 1. A failure means fix, commit and run
    it again;
  - report each check's name, outcome and last output line from fid's
    result;
  - if the checks fail for a reason outside the task (a flaky test, the
    environment), exit nonzero and say why in the report, so the loop parks
    the interruption.

  This covers rework and resume too, since they use the same prompt.
- **The loop reuses a pass.** Before its `fid check`, the loop reads
  `fid show <task>`. When every check with `required: true` has
  `satisfied: true`, it skips `fid check` and prints one line naming the
  reuse. Otherwise it runs `fid check` as today. `satisfied` comes from the
  evaluator that hand-off and done use (`checkread.Evaluation.Satisfied`:
  the latest result counts and passed), so a pass from before a later
  commit doesn't count. Hand-off still refuses without the receipts, so a
  wrong skip stops the loop loudly instead of slipping through.
- **The contract.** Declare `checks[].name`, `checks[].required` and
  `checks[].satisfied` under `issue.show` in `LOOP_CONTRACT.md`, with the
  goldens. Additive, so the version stays `fid-cli.v2`.
- **The real-ledger boundary for builders.** Builders may now run two fid
  commands on the live ledger: the waiting park, as before, and this
  `fid check` with their own hold. Update the builder prompt's wording to
  say so.
- **AGENTS.md, step 5.** Add one sentence: when you hold a fid task, run the
  full checks once through `fid check` after your last commit, and use
  targeted tests while working.
- **The brief template.** `docs/briefs/README.md` gains one line: a brief's
  checks section asks for targeted tests while working and the required
  checks once through `fid check`, as the builder prompt describes. It
  doesn't list the suites for the builder to run.
- **Out of scope:**
  - the one-at-a-time limit (FID-7f7dec, next in this epic);
  - reuse inside `fid check` itself;
  - the reviewer and judge prompts, which already don't rerun suites.

## Required work and evidence

1. TDD, failing tests first. Loop journeys or selftests with the stub
   agent and the real fid cover:
   - a builder that runs `fid check` and passes: the loop doesn't run
     `fid check` again, prints the reuse line and hands off;
   - a builder that commits after its passing check: the loop runs
     `fid check`;
   - a builder that runs no check: the loop runs `fid check`, as today;
   - the builder prompt carrying the new instructions.
2. A small mutation check: one temporary mutation per rule (skip when not
   satisfied, skip when a required check is missing, no skip after a later
   commit), each caught by a test. Put the table in the report.
3. The decisions record: a short "Decided 2026-12-05 (FID-fa6a62)" entry
   naming the change and the measurement above.

## Real-ledger boundary

Every fid worktree shares Mark's live ledger under the git common directory.
Never run the installed fid, a freshly built fid or the loop with real fid in
fid's checkout, except the waiting park your prompt describes. Tests use
temporary repositories. A manual probe builds fid to a temporary path and
uses a temporary repository and a temporary `XDG_CONFIG_HOME`. Never run the
real gh, codex or claude in tests or probes, and push nowhere.

## Checks and completion report

This task's own build still uses today's flow, because the change lands
with it. Use targeted tests while working. After the last code change, run
each once, one at a time: `make fmt-check`, `make lint`, `make test`,
`make build`, `make check-loop-selftest` and
`go test -count=1 -tags integration ./cmd/fid/integration/...`. A command
that didn't finish didn't pass.

The report (at `LOOP_REPORT`) covers what changed and why, the Standard
lane, failing-first evidence, the mutation table, each command with its last
output line, decisions and deviations, and anything left over. Commit with
Conventional Commits and the footer above, without a co-author line, and
leave the worktree clean.
