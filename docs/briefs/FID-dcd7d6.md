# Brief: FID-dcd7d6, port jig v0.1.1's Left over handling to fid's loop (Standard)

Part of epic FID-eab0ad. Mark approves this brief with the epic. The task has
no RESET row, so commits use the footer `Refs: RESET FID-dcd7d6`. fid's loop
builds and reviews it. Where this brief and the repo disagree, park with the
question rather than guess.

Read first:

- [the epic's brief](./FID-eab0ad.md): Mark's decision that the loop never
  stops on a report's wording, and the line-break choice;
- jig v0.1.1's `loops/loop.py`, `loops/selftest_leftovers.py`,
  `loops/selftest_leftovers_v010.json`, `loops/README.md` and
  `loops/prompts/builder.md`, and `docs/releases/v0.1.1.md`.

## Where jig's code is

jig is public: `github.com/mbell-nzl/jig`, tag `v0.1.1`, commit `cab6ecf`. A
clone usually sits beside fid's main checkout, in the same parent directory
(fid's main checkout is the first entry of `git worktree list`). Confirm that
`git -C <jig clone> rev-parse v0.1.1^{commit}` starts with `cab6ecf`, and read
the files at that tag with `git -C <jig clone> show v0.1.1:<path>`. If there
is no clone and the network is unavailable, park with the question.

## Why this is a clean port

Before v0.1.1, fid's Left over code and jig v0.1.0's were identical apart from
fid's default backlog: `LOOP_BACKLOG_EPIC` defaults to `FID-383e4e` in fid and
to empty in jig. So jig's v0.1.0 expectations, frozen in
`selftest_leftovers_v010.json`, describe fid's current behaviour too. The rest
of fid's loop differs from jig's on purpose (the contract's location, the
default repository, the builder prompt's opening, the self-test's
environment) and stays as it is.

## Scope

- **Paths:** `loops/loop.py`, `loops/selftest_leftovers.py`,
  `loops/selftest_leftovers_v010.json` (new), `loops/README.md`,
  `loops/prompts/builder.md`. fid's loop has no `SOURCES.md`; don't add one.
- No change to `docs/specs/`, the loop contract, policy or checks.

## What to do

1. Replace fid's Left over code in `loops/loop.py` (`leftover_section`,
   `file_leftovers` and whatever helpers jig v0.1.1 adds or changes for them)
   with jig v0.1.1's, keeping fid's `LOOP_BACKLOG_EPIC` default. Show in the
   PR a diff of those functions against jig v0.1.1's, with the default as the
   only difference.
2. Bring jig v0.1.1's Left over tests into `loops/selftest_leftovers.py`,
   keeping fid's `test_default_backlog` in place of jig's unset-backlog test.
   Copy `selftest_leftovers_v010.json` byte for byte. If any frozen
   expectation fails against fid's loop, park with the case rather than
   change the fixture.
3. In `loops/prompts/builder.md`, say `## Left over` is the report's last
   section and nothing follows it, as jig's prompt does, keeping fid's wording
   elsewhere.
4. In `loops/README.md`, replace "Other prose or repeated sections stop the
   loop before any filing" with the new behaviour, following jig v0.1.1's
   README: bullets are filed; other lines stay in the PR body; items fid
   would refuse stay visible and are logged; repeated sections are handled in
   place; lines split on LF only, with the exemption; and the fixture ships
   with the loop.

## Checks

`sh loops/selftest.sh`, then the lane's checks through `fid check` (the Go
test `loops/loop_test.go` runs the self-test too). After this merges, the
orchestrator restarts fid's loops by hand.
