# Brief: FID-b74d4b, the second reviewer doesn't see the first review's findings (Standard)

Task agreed by Mark, 2026-12-06: the first of eight in epic FID-655d2e
(hardening: loop and refusals). The orchestrator wrote this brief. It has no
RESET row, so commits use the footer `Refs: RESET FID-b74d4b`. fid's loop
builds and reviews it. Where this brief and the repo disagree, park with the
question instead of guessing.

## Why

On Assured tasks a second review, the `separate` stream, gives an
independent opinion. `loops/README.md` says "Separate review context
excludes primary rounds", and `loops/loop.py` drops other streams' rounds
from `reviews.rounds` when it builds the context. But the work item from
`fid next` carries the task's findings again, in `work.review.findings`,
and the loop passes that through unfiltered.

On FID-7f7dec (2026-12-05), the separate reviewer's prompt held both
findings of the primary round RND-3518ce, each `"open": false`. It wrote
dispositions for them, fid refused the review ("finding is already
closed"), and the loop stopped. FID-91643f, next in this epic, adds the
loop's guard against that refusal; this task removes its cause.

Read first: `loops/loop.py` (the context build beside the existing rounds
filter), `loops/README.md`, `loops/prompts/reviewer.md`, the loop's tests
behind `make check-loop-selftest`, and decision 18 in
`docs/reset/2026-10-31-reset-decisions.md`.

## Design

- **Filter in the loop.** For a `separate` stream review, the context and
  prompt keep, from `work.review.findings`:
  - findings from the separate stream's own rounds;
  - open majors from other streams, with what resolving them needs
    (evidence, fix and responses). Decision 18: a major stays open until a
    later round of the same task resolves it.

  They drop every other finding from other streams: closed findings of any
  severity, and open minors. A finding's round, and so its stream, comes
  from its ID's round prefix and `fid review list`.
- **No fid change.** `fid next`'s output stays as it is. The filtering
  belongs to the loop, like the rounds filter beside it.
- **Nothing else changes.** The primary stream, the judge and builders see
  what they see today.
- **The README.** Its sentence becomes true. Name the open-major exception
  there in one clause.

## Required work and evidence

1. TDD in the loop's self-tests. Build a separate review's context from a
   `fid next` reply whose findings include a primary closed major, a
   primary open minor, a primary open major and a separate round's own
   finding. The context and prompt contain the open major and the separate
   finding, and none of the others. A primary review built from the same
   reply is unchanged.
2. Mutations, each caught by a test: no filter; a filter that keeps closed
   findings; a filter that drops the open major.

## Real-ledger boundary

Every fid worktree shares Mark's live ledger under the git common directory.
Never run the installed fid, a freshly built fid or the loop with real fid in
fid's checkout, except the fid commands your prompt allows. Tests use
temporary repositories and mocked fid replies. Never run the real gh, codex
or claude in tests or probes, and push nowhere.

## Checks and completion report

Use targeted tests while working, and run the required checks once through
`fid check` after your last commit, as your prompt describes.

The report (at `LOOP_REPORT`) covers what changed and why, the Standard
lane, failing-first evidence, the mutation table, each check with its last
output line, decisions and deviations, and anything left over. Commit with
Conventional Commits and the footer above, without a co-author line, and
leave the worktree clean.
