# Brief: FID-55ef06, the takeover test's write-lock refusal (Standard)

Task agreed by Mark, 2026-12-06: the seventh of eight in epic FID-655d2e
(hardening: loop and refusals). The orchestrator wrote this brief. It has no
RESET row, so commits use the footer `Refs: RESET FID-55ef06`. fid's loop
builds and reviews it. Where this brief and the repo disagree, park with the
question instead of guessing.

## Why

`TestLeanCheckRenewsHoldAndStopsOnTakeover/takeover`
(`cmd/fid/check_ownership_test.go`) has failed now and then with
`task.takeover: write lock unavailable` under full-suite load. It was first
seen on 2026-11-14 (PR #68), and again around PR #80. Each time it passed on
a rerun.

fid waits up to 30 s for the journal write lock
(`internal/journal/lock.go`, `defaultLockWaitTimeout`). So either something
holds the lock for longer than that while the check runs, or the takeover
queues behind a long series of short writes, such as hold renewals or
check-process records, each paying the full freshness scan. On Mark's
ledger in December 2026 that scan took about 2 s per write. On a test's
small ledger it is far cheaper, but full-suite load slows everything.

Read first: the test and its fixture helpers in `cmd/fid/`,
`internal/checkrun/` (renewal and the check-process records), `holdwork`'s
takeover, and `internal/journal/lock.go`.

## Work

1. **Find the cause and show it.** Make a deterministic reproduction: a
   test that forces the interleaving, or holds the condition, behind the
   refusal. A stress run alone isn't enough. In the report, say what holds
   the lock, for how long and why.
2. **Fix the cause.**
   - If it's in the test, fix the test without weakening what it checks.
     The takeover must still stop the check, kill its child and record
     `ownership-lost`, with the next check not started.
   - If it's in production code, fix it there. fid raises the hand-off's
     lane from the paths you change, so a fix under an Assured path such
     as `internal/checkrun/**` or `internal/journal/**` makes this task
     Assured, which is fine. Say so in the report.
3. **No masking.** Don't raise the lock wait, add retries or loosen the
   test's deadline to make it pass (AGENTS.md: never weaken a test). If
   those are the only fixes you find, park with the evidence.

## Real-ledger boundary

Every fid worktree shares Mark's live ledger under the git common directory.
Never run the installed fid, a freshly built fid or the loop with real fid in
fid's checkout, except the fid commands your prompt allows. Tests use
temporary repositories. Never run the real gh, codex or claude in tests or
probes, and push nowhere.

## Checks and completion report

Use targeted tests while working, and run the required checks once through
`fid check` after your last commit, as your prompt describes.

The report (at `LOOP_REPORT`) covers the cause and its reproduction, what
changed and why, the lane, failing-first evidence, each check with its last
output line, decisions and deviations, and anything left over. Commit with
Conventional Commits and the footer above, without a co-author line, and
leave the worktree clean.
