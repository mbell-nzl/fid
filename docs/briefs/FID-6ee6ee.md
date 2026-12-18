# Brief: FID-6ee6ee, make AGENTS.md and RESET.md follow the lanes' review rules (Standard)

Part of epic FID-eab0ad. Mark approves this brief with the epic. The task has
no RESET row, so commits use the footer `Refs: RESET FID-6ee6ee`. fid's loop
builds and reviews it. Where this brief and the repo disagree, park with the
question rather than guess.

The paths are Routine (`**/*.md`, `docs/**`); the orchestrator raised the
lane to Standard because the change alters fid's working method, which is
the rule this task writes down.

Read first:

- [the epic's brief](./FID-eab0ad.md): Mark's two decisions of 2026-12-18;
- `docs/reset/2026-10-31-reset-decisions.md`: the work model table and item 8
  of "What `done` requires" (search for "Routine: plus a test-adequacy
  review"), and the "Decided 2026-12-09 (FID-d879f9)" entry;
- `AGENTS.md` step 7 and `RESET.md`'s "Review" bullet under the rules.

## Scope

- **Paths:** `AGENTS.md`, `RESET.md`, `docs/reset/2026-10-31-reset-decisions.md`.
- No code, policy or check changes. `.fid.toml` already encodes the lanes.

## What to change

**AGENTS.md step 7.** Say which reviews each lane needs, in the work model's
terms, and that with fid's loop fid schedules exactly those reviews; work
outside the loop follows the same rules by hand. Keep what step 7 already
says about who reviews (a fresh session, the other model by default, the
same-model fallback when the other model isn't available, the comment naming
the model), about answering each finding and about fix rounds. Add the
filing rule: an orchestrator raises a docs-only task to Standard when its
content changes what fid does or how work is done; only Mark lowers a lane.
Keep the step about as long as it is now.

**RESET.md's Review bullet.** Make it agree with step 7 and the work model.
It still describes transitions that have happened: 1.6's `done` enforcing
the separate Assured review, `fid review` recording and posting rounds
(2.1), and the approval view's "no other-model review" (2.3). Update
sentences those tasks have made false or redundant, and keep its record of
the other-model default and the fallback. Leave the other rules, including
"Lanes, by hand until fid computes them", alone; note anything else stale
under Left over.

**Decisions record.** Add a "Decided 2026-12-18 (jig v0.1.1)" entry at the
end, recording Mark's two decisions as the epic's brief states them, and the
line-break choice. Note that the second decision amends the 2026-12-09
FID-d879f9 entry's report format: prose in `## Left over` no longer stops
the loop. Name the tasks that apply them in fid (this one and FID-dcd7d6)
and jig v0.1.1 as the source.

## Checks

The lane's checks through `fid check`. Show the changed wording of step 7 and
the Review bullet in the PR description.
