# Epic: faster tests and CI, with evidence just as strong

Status: Draft, awaiting Mark's approval of FID-ad060c.

## Goal

Get a builder's `make test` and a pull request's CI back to a length that
doesn't hold work up, keep them there, and make sure a pass still means the
tests passed on the code being handed off.

## Why

Mark, 2026-12-23: "fid has had ongoing problems with slow, evergrowing CI
time". Two `test` checks hit their 15-minute limit on 2026-12-22 (UTC), and the
limit is now 25 minutes as a stopgap (FID-252eec).

An investigation on 2026-12-23 measured these causes:

- Go's test cache records every file and environment variable a test looks at,
  then fingerprints them all. `cmd/fid`'s tests leave 7.7 million entries
  (466 MB), 74% of them searches of `PATH` for `git`. One pass over them takes
  2.5 to 3 minutes on one core, and a run makes one to three passes.
- Codex puts a new directory on `PATH` in each session. Go counts `PATH` as an
  input, so about 26 packages rerun whatever changed.
- CI went from 4.7 to 6.0 minutes between 2026-12-17 and 2026-12-22, mostly
  from the loop self-test. It is one Go test, so it can't be split across
  shards, and the shard planner counts it as 0.1 s.
- `make test` can report `loops (cached)` after the loop's Python has changed,
  because Go doesn't see files read by child processes. A receipt on 2026-12-22
  did. CI uses `-count=1`, so CI wasn't affected.

| Measure (median) | Before | Target |
| --- | --- | --- |
| `test` check, Go change | 8.4 min | 7 min or less |
| `test` check, docs-only change | 12.0 min (up to 14.8) | 3 min or less |
| CI, full pull request run, start to finish | 6.0 min | 5 min or less |

"Before" is fid's receipts from 2026-12-17 to 2026-12-22 for runs in a new
session, and CI's runs on 2026-12-22. The targets leave some room above the
investigation's estimates (6 to 6.5, 1 to 2 and about 5 minutes).

A profile of `cmd/fid`'s own tests is under way. It may add tasks before
FID-b4de79 and tighten the Go target. Adding tasks needs Mark's approval again.

## Slices, in order

The tasks run in sequence. Each is one PR, and its report gives the relevant
timing before and after, measured the same way both times. No task removes,
skips or weakens a test.

### FID-247ca1: never reuse a test result after a file its child process reads has changed

Standard. Tests only: `loops/loop_test.go`, `internal/export/export_test.go`,
`cmd/fid/named_check_runner_test.go`, perhaps a helper in `internal/gittest/`.
Must come before FID-00cea2, which makes reuse much more common.

1. After a passing run, changing any file in `loops/` that the loop self-test uses makes `go test ./loops` run `TestV9LoopSelftest` again instead of printing `(cached)`. With nothing changed, the result is still reused.
2. The same holds for `internal/export`'s test that builds `./cmd/fid`, when code that build uses changes, and for the named-check runner test, when `.github/scripts/named_test.py` changes. The PR lists every other test that starts a child process on repository files and says why each is already safe, or fixes it.
3. Adding a new file that one of these child processes reads is covered without anyone having to remember to list it.

### FID-2fae2a: let `cmd/fid`'s tests find `git` first on `PATH`

Standard. Test helper only: `internal/gittest/gh.go` and its callers.
`gittest.BlockGH` already puts its own directory first on `PATH`; a link to the
real `git` there ends each search at the first directory.

1. In a `cmd/fid` test run, looking up `git` succeeds in the first `PATH` directory and runs the same `git` as before, with the same version and behaviour. The real `gh` is still blocked.
2. Tests that put their own fake `git` or `gh` earlier on `PATH` still get their fake.
3. The PR gives the number of entries in `cmd/fid`'s test input log, and the time of a cached and an uncached run, before and after. The number of entries falls by at least half.

### FID-00cea2: keep `PATH` stable for local tests, and check that reused results stay honest

Assured: `.github/scripts/ci_tests.py`, its tests, and `Makefile` define checks.
Blocked by FID-247ca1.

1. `ci_tests.py test` runs `go test` with a `PATH` that drops only per-session agent directories and repeated entries, and keeps the order of the rest. Every command that resolved before resolves to the same file, except those that existed only in a dropped directory.
2. Two runs that differ only in the per-session directory give Go the same `PATH`, so unchanged packages are reused. CI's `run` command still uses `-count=1`.
3. `make check-fresh-test-results` runs a named test, through `named_test.py`, that proves the promise of FID-247ca1 with the stable `PATH` in place: for each kind of child-read file, a changed file reruns its test and an unchanged one is reused. It fails if any of those declarations is removed.

### FID-ebd842: run the loop self-test in parallel parts

Standard: `loops/selftest.py`, `loops/selftest.sh`, `loops/loop_test.go`.
In the investigation, all 75 tests passed in four processes in 52 s, against
204 s of summed test time.

1. `sh loops/selftest.sh` runs its tests in up to four processes, with a setting for fewer. Running one named test by hand still works.
2. The run fails if any test fails, if a part crashes or is killed, or if the tests that ran aren't exactly the tests discovered. A failing test's name and output are shown.
3. The PR gives the time before and after on the same machine, and shows ten repeated passes, so that parallel running hasn't made a test flaky.

### FID-39a61a: balance CI shards by real test time, and report slow tests

Assured: `.github/scripts/ci_tests.py`, `durations.json` and their tests, and
`.github/workflows/ci.yml` if the summary needs it.

1. The shard plan uses a measured time for `TestV9LoopSelftest`, and `durations.json` is refreshed from CI logs taken after FID-ebd842. The PR gives each shard's planned and actual time.
2. Every CI run's summary shows each shard's test time, the ten slowest tests, and any test whose measured time is missing from `durations.json` although it takes over 5 seconds.
3. The summary warns when a shard's tests take over 4 minutes or one test takes over 60 seconds. A warning never fails CI, and a fault in the reporting never turns a failing run into a passing one.

### FID-b4de79: put the test limit back to 15 minutes, with timings and the epic's recipe

Assured: `.fid.toml`. Also `docs/specs/04_TRD_CONFIG.md`, `AGENTS.md` and
`docs/recipes/test-speed.md`. Runs last.

1. In `.fid.toml`, `[checks.test]` goes back to `15m` and the temporary comment goes. The matching example in `docs/specs/04_TRD_CONFIG.md` follows. If any `test` receipt since FID-ebd842 merged took over 10 minutes, stop and ask Mark instead.
2. `AGENTS.md` gives the current timings of `make test` and the integration suite, taken from fid's receipts.
3. `docs/recipes/test-speed.md` has one section per human validation below: the commands to run, what counts as a pass, and the command that records it.

## How we'll know it worked

These check the epic's outcome on real work after the last task merges, not
each task's own tests. The orchestrator gathers the evidence and Mark records
the human passes. An unmet starting condition is blocked, not a pass.

| | Promise | How it's checked | Pass |
| --- | --- | --- | --- |
| V1 | A pass is honest: a result is never reused after something it depends on has changed. | Human, `docs/recipes/test-speed.md`: run `make check-fresh-test-results` on main, then change one loop file in a scratch clone and run `make test`'s loop package. | The check passes, and the changed loop file makes the self-test run again. |
| V2 | Builders wait less on real work. | Human, same recipe: take `test` receipts from the first five Go changes and the first three docs-only changes built after FID-39a61a merged, in the order they ran. Count every run, including failures and timeouts, and note which overlapped another project's checks. | Median 7 minutes or less for Go changes and 3 or less for docs-only. None timed out. |
| V3 | CI is faster on real pull requests. | Human, same recipe: the first ten full pull request runs after FID-39a61a merged. | Median 5 minutes or less from start to finish. |
| V4 | Nothing was given up for speed. | Human, same recipe: compare the tests listed at the epic's first commit with those on main, including the loop self-test's own tests, and total coverage. | Every test is still there and still runs in CI, or the PR that removed it says why for a reason other than speed. Coverage is no more than 0.5 points lower. |
| V5 | Growth gets noticed. | Human, same recipe: open the latest full CI run. | The summary shows shard times and the slowest tests without searching the logs, and warns if a limit was passed. |
| V6 | The loop's own tests still pass as a whole. | `check:loop-selftest`. | Passes on main. |

If V2 or V3 misses its target, the epic stays open. The orchestrator brings
Mark the measured gap and what would close it, rather than changing the target.

A Go change here is one whose diff touches a `.go` file and whose receipt shows
`cmd/fid`'s tests really ran. Docs-only means no Go, Python, migration, test
fixture, `loops/` or `.github/` change.

## Out of scope

- Removing or weakening tests, or skipping the `test` check for docs-only work.
- A prebuilt `golangci-lint`: it saves job minutes but no waiting time.
- `cmd/fid`'s own `git` process starts, until the profile reports.
- kauri's checks, which share the machine but not fid's check slots.

## Decision index

- Raise the limit to 25 minutes for now: Mark, 2026-12-23, FID-252eec.
- These five fixes, with validations of the goal itself: Mark, 2026-12-23.
- Four CI shards: Mark, 2026-11-23, in `.github/workflows/ci.yml`.
- Race detection only where goroutines start: decision G, task 0.7.
