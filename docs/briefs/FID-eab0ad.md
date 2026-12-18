# Brief: FID-eab0ad, apply jig v0.1.1's fixes to fid

kauri's first task, on 2026-12-18, surfaced two problems that fid shares,
because kauri copied fid's working method and loop. Mark decided both the
same day and asked for each fix to reach every surface. jig v0.1.1
(public, `github.com/mbell-nzl/jig`, tag `v0.1.1`, commit `cab6ecf`) carries
them for every project; this epic brings fid's own copies into line.

## Mark's decisions, 2026-12-18

1. **Reviews follow the lane.** fid's lanes already say which reviews each
   change needs (decisions record, the work model and item 8 of "What
   `done` requires"): Routine needs no code review, and a test-adequacy
   review only when test paths change; Standard adds one code review; Assured
   adds a separate review and Mark's approval. The shadow judge runs in every
   lane. AGENTS.md step 7 and RESET.md's Review rule predate the lanes and
   still say every PR gets an other-model review, so kauri's orchestrator
   arranged reviews by hand for Routine work. When a docs-only task changes
   what the project does or how work is done, the orchestrator raises its
   lane to Standard when filing it, so fid schedules the review. Raising is
   allowed; only Mark lowers a lane.
2. **The loop never stops on a report's wording.** kauri's builders twice
   wrote a line after `None.` in `## Left over`, and the loop stopped before
   publishing, repeatedly. Format gates that block work were the worst part
   of fid's V1 workflow. The loop files what it recognises as tasks and keeps
   every other line visible in the PR body. jig v0.1.1 implements this, with
   v0.1.0's tasks and retry keys preserved, after six review rounds; its
   brief (`docs/briefs/kauri-fixes.md` in jig) records one further choice,
   below.

**Line breaks other than LF** (jig's brief, "Decided during review"): lines
split on LF only, with a CR before the LF as part of the ending. A bare CR,
vertical tab, form feed, `\x1c`–`\x1e`, NEL, U+2028 or U+2029 stays inside
its item, so fid's own checks decide whether the item can be filed. Reports
containing one of those may file differently from v0.1.0; every other report
files exactly as before.

## Tasks

| Task | What | Lane |
|---|---|---|
| FID-6ee6ee | AGENTS.md step 7, RESET.md's Review rule and a decisions record entry | Standard (Routine paths, raised: it changes the working method) |
| FID-dcd7d6 | Port jig v0.1.1's Left over handling into fid's `loops/` | Standard |

They touch different files and can merge in either order.

## Validation

None beyond each task's checks and reviews. After FID-dcd7d6 merges, the
orchestrator restarts fid's loops by hand, because the merge script doesn't
fast-forward or restart when `loops/loop.py` or its prompts change.
