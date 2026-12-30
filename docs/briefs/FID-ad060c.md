# Epic: faster tests and CI, with evidence just as strong

Status: Mark approved the first six tasks on 2026-12-23, then five more, FID-851d47
to FID-e21647, and validation V7 later that day. All eleven are done. Later tasks,
and the plan's current approval, are in fid.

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

A profile of half of `cmd/fid`'s tests on 2026-12-23 then showed where their CPU
time goes: 63% in fid's own code, 31% in `git` and 6% in other child processes.
Opening SQLite is about 18% of the total. fid starts a `git` process for each
small question and asks many again for safety, so one `fid check` starts `git`
146 times for 24 different commands. A prototype of the five tasks this added
cut wall time by 23% and CPU by 25% on three slices of the package, one run
each. The estimate for a Go change is then 5 to 5.5 minutes with nothing else
running. The 7-minute target stays, because real work often runs alongside
another loop.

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
4. A Codex session directory is dropped only when everything in it is one of Codex's own entries: `.lock`, `apply_patch`, `applypatch`, `codex-execve-wrapper`, `codex-linux-sandbox`. One that holds anything else, or can't be read, stays in its place, and the run prints which directory it kept and why. One that no longer exists is dropped.

Criterion 4 decides which session directories are dropped, and replaces comparing
what each command resolves to before and after. Where it and criterion 1 differ,
criterion 4 wins: a dropped directory's own five names may resolve elsewhere or
not at all. Mark chose this on 2026-12-23, because comparing lookups needed a new
special case in each review round.

For criterion 3, the kinds of child-read file are: the loop's scripts, prompts
and the two files outside `loops/` its tests read; `named_test.py`; the child
CLI's Go source, including packages only it imports; `go.mod` and `go.sum`; files
a child package embeds, including one in a subdirectory; and a newly added file.
No embedded file is in a subdirectory today, so the check adds one to its scratch
module.

### FID-ebd842: run the loop self-test in parallel parts

Standard: `loops/selftest.py`, `loops/selftest.sh`, `loops/loop_test.go`.
In the investigation, all 75 tests passed in four processes in 52 s, against
204 s of summed test time.

1. `sh loops/selftest.sh` runs its tests in up to four processes, with a setting for fewer. Running one named test by hand still works.
2. The run fails if any test fails, if a part crashes or is killed, or if the tests that ran aren't exactly the tests discovered. A failing test's name and output are shown.
3. The PR gives the time before and after on the same machine, and shows ten repeated passes, so that parallel running hasn't made a test flaky.

### FID-851d47: compile each flag pattern once

Standard: `cmd/fid/flag_domains.go`. The profile puts recompiling at about 5% of
`cmd/fid`'s test CPU, and every real command pays for it too.

1. Building fid's commands more than once in a process compiles each flag pattern at most once, and a test fails if that stops being true.
2. Every flag accepts and refuses the same values as before, with the same message, reason and exit code. The existing grammar tests pass unchanged.
3. The PR gives the CPU and wall time of the same named `cmd/fid` tests before and after, measured the same way.

### FID-b22768: copy prepared test workspaces instead of rebuilding them

Standard, tests only: `cmd/fid/status_test.go`, `hold_lifecycle_test.go`,
`done_evaluator_test.go` and `workspace_fixture_test.go`, which already has
`clonePristineWorkspace`. In one slice of the profile this alone cut wall time by
20%. A hold records its worktree's path, so take care with any copied ledger that
already contains one.

1. `newStatusFixture`, `newLifecycleFixture` and `doneBuildFixture` start from a copy of a prepared workspace instead of running the setup commands for each test. Each test gets its own copy, and no two tests share a file that either can write.
2. Tests that need a freshly initialised ledger still get one. The PR lists them and says why each needs it.
3. The same tests run with the same assertions. The affected tests pass five times in a row in shuffled order, and the PR gives their CPU and wall time before and after.

### FID-5fb215: use one `git patch-id` process per fingerprint, and limit git starts

Assured: `internal/fingerprint/`. fid starts one `git patch-id` per changed file,
because patch-id can skip a file header after a binary patch. A numbered
`commit <40 hex digits>` line before each section resets patch-id and labels its
output, so one process can hash them all. In the profile this gave the same result
for all 203 fingerprints in the ledger and 353 random commit pairs, on git 2.56.1
only. Reviews and approvals are bound to fingerprints, so any difference would make
them all stale.

1. A fingerprint starts `git patch-id` once, however many files changed. It requires exactly one ID for each file section, in order, and a missing, extra, repeated or out-of-order ID fails as an error, never as a fingerprint.
2. Fingerprints are identical to today's and the algorithm name stays `patch-id-verbatim-per-file-v1`. The old one-process-per-file method stays as a test-only reference, and a test compares the two on text and binary files, renames, mode changes, unusual file names, content that looks like a diff header or a commit line, and different section orders. It runs in CI too, on CI's git.
3. The PR reports how many of the live ledger's recorded fingerprints were recomputed, and that every one matched. If any differs, stop and ask Mark.
4. A test named `TestGitStartsStayWithinLimits` counts the git processes started by check, handoff, review record, status, show and approve in a repository with 40 changed files. It fails when a command goes over its limit, naming the command, the count and the limit. The limits are the counts measured in this task, and a run with 3 changed files gives the same counts.

### FID-4c5677: open SQLite less often

Assured: `internal/journal/` (`projection.go`, `writer.go`, `aggregate.go`), perhaps
`internal/db/`. Each open makes SQLite read the whole schema again, about 18% of
`cmd/fid`'s test CPU. This is the path every write takes.

1. The two freshness reads share one connection, the sequence checks for one event share one, and catching up opens none when no validation is due. The PR gives the number of opens for the same named tests before and after, and it falls by at least 20%.
2. Every read and check made under the ledger lock today is still made under that lock and sees the same committed state. A test shows that a change committed by another process between two commands, and one committed while a command waits for the lock, is still noticed.
3. Connections are closed on every path, including errors. The existing freshness, sequence, locking, rebuild and crash tests pass unchanged.

### FID-e21647: ask `git` several questions per process

Assured on the orchestrator's judgement, though its path isn't on the list, because
what it reads goes into receipts: `internal/project/` (`resolve.go`, `preview.go`,
`repository.go`, `head.go`). fid starts a process for each small question; several
`rev-parse` questions or `ls-files` listings can share one.

1. Questions are combined, but no safety read is dropped: both captures in `ObserveRepository` and `ObserveHead`, every reading of local state, the recheck under the ledger lock, policy read from origin's default branch, and the recomputation in approve and done all remain.
2. A repository gives the same observation, digests and refusal reasons as before. A test compares the old and new reads across clean, staged, unstaged, untracked, unmerged and detached states, a linked worktree, an operation in progress, and paths containing a newline. Where a combined answer could be misread, or git is too old for it, fid asks separately.
3. The existing tests that change a repository during a capture or while a command waits for the lock pass unchanged.
4. The limits in `TestGitStartsStayWithinLimits` come down to the new counts and are no higher than the brief's table. If one can't be met without dropping a safety read, stop and ask Mark.

Limits on `git` starts, in a repository with 40 changed files and one task with one
check. "Before" is the profile's count; the limits are its prototype's counts plus
about a tenth.

| Command | Before | Limit |
| --- | ---: | ---: |
| `check` | 146 | 114 |
| `handoff` | 43 | 38 |
| `review record` | 47 | 8 |
| `status`, awaiting approval | 62 | 25 |
| `show`, in review | 109 | 33 |
| `approve` | 94 | 17 |

### FID-39a61a: balance CI shards by real test time, and report slow tests

Assured: `.github/scripts/ci_tests.py`, `durations.json` and their tests, and
`.github/workflows/ci.yml` if the summary needs it.
It runs after the five tasks above, so take the logs from after FID-e21647, when
`cmd/fid`'s times have settled.

1. The shard plan uses a measured time for `TestV9LoopSelftest`, and `durations.json` is refreshed from CI logs taken after FID-ebd842. The PR gives each shard's planned and actual time.
2. Every CI run's summary shows each shard's test time, the ten slowest tests, and any test whose measured time is missing from `durations.json` although it takes over 5 seconds.
3. The summary warns when a shard's tests take over 4 minutes or one test takes over 60 seconds. A warning never fails CI, and a fault in the reporting never turns a failing run into a passing one.

### FID-b4de79: put the test limit back to 15 minutes, with timings and the epic's recipe

Assured: `.fid.toml`. Also `docs/specs/04_TRD_CONFIG.md`, `AGENTS.md` and
`docs/recipes/test-speed.md`. Runs last.

1. In `.fid.toml`, `[checks.test]` goes back to `15m` and the temporary comment goes. The matching example in `docs/specs/04_TRD_CONFIG.md` follows. If any `test` receipt since FID-ebd842 merged took over 10 minutes, stop and ask Mark instead.
2. `AGENTS.md` gives the current timings of `make test` and the integration suite, taken from fid's receipts.
3. `docs/recipes/test-speed.md` has one section per human validation below: the commands to run, what counts as a pass, and the command that records it.

### FID-703fd0: don't rerun tests because an unrelated file came or went

Standard. Tests only: `internal/gittest/cache_inputs.go`,
`internal/gittest/fresh_test_results_test.go`,
`internal/export/archive_limits_test.go` and `archive_scale_test.go`.

FID-b4de79, the first docs-only change after FID-39a61a, took 313 s and 294 s
against V2's 180 s. Only one document changed between its two runs, yet `cmd/fid`
and `internal/export` ran in full both times. Go's test cache counts the modified
time of any folder a test looks at. `fidBuildCommand` starts `go` with its folder set
to the checkout, and Go looks at that folder first, so creating or deleting any file
there reruns both packages. When nothing reruns, the whole check takes about 42 s.

In a trial, passing the folder with `go -C` instead kept one `internal/export` test
cached when a file came and went, and an edit to `cmd/fid/main.go` still reran it.

1. Creating and deleting a file in the checkout's top folder, or in its .cache folder, no longer reruns a test result. After a passing make test, doing both and running make test again reports (cached) for ./cmd/fid and ./internal/export. The PR shows both runs, and the time of the second. Today gittest's fidBuildCommand starts go with its folder set to the checkout, and the export limit tests write to ../../.cache, so both folders' modified times count as test inputs.
2. Nothing a test depends on stops counting. Everything make check-fresh-test-results proves today still passes with its existing probes unchanged, and adding vendor/modules.txt or go.sum where there was none still causes a rerun. No test is removed, skipped or weakened, and the export limit tests still write their large files to disk in a gitignored place that they clean up.
3. make check-fresh-test-results also fails if an unrelated file in the top folder or in .cache causes a rerun. The PR shows it failing with the old code and passing with the new.

## How we'll know it worked

These check the epic's outcome on real work after the last task merges, not
each task's own tests. The orchestrator gathers the evidence and Mark records
the human passes. An unmet starting condition is blocked, not a pass.

| | Promise | How it's checked | Pass |
| --- | --- | --- | --- |
| V1 | A pass is honest: a result is never reused after something it depends on has changed. | Human, `docs/recipes/test-speed.md`: run `make check-fresh-test-results` on main, then change one loop file in a scratch clone and run `make test`'s loop package. | The check passes, and the changed loop file makes the self-test run again. |
| V2 | Builders wait less on real work. | Human, same recipe: take `test` receipts from the first five Go changes built after FID-39a61a merged and the first three docs-only changes built after FID-703fd0 merged, in the order they ran. Count every run, including failures and timeouts, and note which overlapped another project's checks. | Median 7 minutes or less for Go changes, and 3 or less for the first three docs-only changes built after FID-703fd0 merged. None timed out. |
| V3 | CI is faster on real pull requests. | Human, same recipe: the first ten full pull request runs after FID-39a61a merged. | Median 5 minutes or less from start to finish. |
| V4 | Nothing was given up for speed. | Human, same recipe: compare the tests listed at the epic's first commit with those on main, including the loop self-test's own tests, and the coverage of the functions in both. | Every test is still there and still runs in CI, or the PR that removed it says why for a reason other than speed. Code that was there at the start is covered no more than 0.5 points less. |
| V5 | Growth gets noticed. | Human, same recipe: open the latest full CI run. | The summary shows shard times and the slowest tests without searching the logs, and warns if a limit was passed. |
| V6 | The loop's own tests still pass as a whole. | `check:loop-selftest`. | Passes on main. |
| V7 | fid's everyday commands start `git` far less often, and that can't creep back unnoticed. | Human, same recipe: run `python3 .github/scripts/named_test.py ./cmd/fid TestGitStartsStayWithinLimits` on main and compare its limits with the table under FID-e21647. | The test passes, and no limit is above the table's. |

If V2 or V3 misses its target, the epic stays open. The orchestrator brings
Mark the measured gap and what would close it, rather than changing the target.
V2's docs-only half was heading for a miss on 2026-12-25: FID-b4de79's median was
303 s. Mark kept the target and chose to add FID-703fd0, then count again. FID-b4de79
stays on record as the miss behind it and doesn't count in the new sample.

V4 compared total coverage until 2026-12-30, when it missed: 60.4% at the start,
55.2% on 5f92984a. CI credits a test only to its own package, and the new epic
packages are mostly tested from `cmd/fid`. Mark chose to compare only the code that
was there at the start, which went from 59.9% to 60.3%.

A Go change here is one whose diff touches a `.go` file and whose receipt shows
`cmd/fid`'s tests really ran. Docs-only means no Go, Python, migration, test
fixture, `loops/` or `.github/` change.

## Out of scope

- Removing or weakening tests, or skipping the `test` check for docs-only work.
- A prebuilt `golangci-lint`: it saves job minutes but no waiting time.
- Dropping any of fid's safety rechecks, or keeping a fingerprint cache on disk.
- The profile's three smaller cuts: one fixture per table test, `status` reusing a
  finished task's fingerprint, and setting up test origins without `git push`.
- kauri's checks, which share the machine but not fid's check slots.

## Decision index

- Raise the limit to 25 minutes for now: Mark, 2026-12-23, FID-252eec.
- These five fixes, with validations of the goal itself: Mark, 2026-12-23.
- Five tasks from the `cmd/fid` profile and a limit on `git` starts: Mark, 2026-12-23.
- Fix the needless reruns, then count three new docs-only changes: Mark, 2026-12-25.
- Four CI shards: Mark, 2026-11-23, in `.github/workflows/ci.yml`.
- Race detection only where goroutines start: decision G, task 0.7.
