# Brief: FID-4af2a7, record the jig skills review in the plan (Standard)

Mark's decisions, 2026-12-13; he approves this brief with epic FID-3a1ed4,
whose only task this is. It has no RESET row, so commits use the footer
`Refs: RESET FID-4af2a7`. Its paths are Routine (Markdown); the
orchestrator raised it to Standard so a reviewer checks the text against
this brief. fid's loop builds and reviews it. It changes documents only.
Where this brief and the repo disagree, park with the question instead of
guessing.

## Why

On 2026-12-13 Mark and the orchestrator reviewed which skills jig, the kit,
should hold. The record is `docs/reset/2026-12-13-jig-skills-review.md`,
which reached `main` with this brief. Ten decisions came out of it, in its
section "Decisions taken (2026-12-13)". Three change fid's plan:

- **How fid's future is judged (decision 8).** The two-arm kauri trial is
  replaced by an evaluation: one arm, all work with fid, plus an evidence
  review. Mark now works through an orchestrator on every project, so a
  kit-only arm run by hand no longer stands for his alternative to fid, and
  five tasks per arm could not measure catches or seeded defects.
- **Which projects adopt fid, and when (decision 9).** kauri, then hearth,
  then yoyu, each starting on an event, not a date. yoyu no longer waits for
  the kill criteria; hearth is new to the plan.
- **What task 3.3 builds (decisions 1–7, 9 and 10).** jig v0.1.0: eleven
  skills, the reviewer with three profiles, the install script and the loop.

RESET.md and the decisions record must say so before that work starts.

Read first: RESET.md (task table rows 3.3 and 3.4, the line "Weeks 4–6 run
the trial; it may slip to week 7.", the Validations row V10, "## Trial
(kauri)" and "## Kill criteria"); in
`docs/reset/2026-10-31-reset-decisions.md`, D11, the "V1 docs archive"
paragraph after it, D13, D14 and the last "Decided" section; the top of
`docs/adr/0013-reset-fid-to-a-ledger-with-receipts.md`; and the review's
"Decisions taken (2026-12-13)".

## RESET.md

1. **Task table.** Keep the table's column layout.
   - **3.3.** What: "Kit, jig v0.1.0: eleven skills (`grill`, `own-words`,
     `plan-work`, `create-verify`, `maintain-verify`, `setup-checks`,
     `build`, `diagnose`, `catch-up`, `orchestrate`, `retro`), the reviewer
     with the `review-code`, `review-test-adequacy` and `review-skill`
     profiles, the plain-copy install, and the default loop moved from fid
     (jig skills review, 2026-12-13)". Lane: kit. Done when: "jig v0.1.0 is
     tagged with a release note, installed in kauri, and the loop self-test
     passes there".
   - **3.4.** What: "kauri: archive its V1 docs and delete V1's skill
     folders, a one-page AGENTS.md, `.fid.toml`, install jig". Lane: Mark.
     Done when: "kauri's first epic is ready for Mark's approval".
   - **New 3.5, hearth.** What: "hearth: a one-page AGENTS.md, `.fid.toml`,
     install the newest jig tag (nothing to archive). Starts once kauri's
     first epic is running in the loop". Lane: Mark. Done when: "hearth's
     first epic is ready for Mark's approval".
   - **New 3.6, yoyu.** What: "yoyu: archive its V1 docs and delete V1's
     skill folders, a one-page AGENTS.md, `.fid.toml`, install the newest
     jig tag. Starts after kauri's first epic closes and its `retro` fixes
     land". Lane: Mark. Done when: "yoyu's first epic is ready for Mark's
     approval".
2. **Schedule.** Replace "Weeks 4–6 run the trial; it may slip to week 7."
   with: "On 2026-12-13 Mark replaced the trial with the evaluation below.
   kauri, hearth and yoyu start in turn, each on an event rather than a
   date (3.4–3.6)."
3. **Validations.** In V10's verifier, after "moved to the trial
   (2026-11-29)", add "; part of the evaluation since 2026-12-13".
4. **Replace "## Trial (kauri)" with "## Evaluation"**, saying:
   - All work on kauri, hearth and yoyu runs with fid, the kit and the
     loop. There is no second arm.
   - Before 3.4 starts, Mark sets the thresholds below and a decision date,
     for example after the first ten tasks across the three projects.
   - **Evidence:**
     - a **catch audit**: a fresh session classifies each fid intervention
       (refusals, stale or missing bindings, holds, judge disagreements,
       rework rounds) on fid's own tasks and the projects' tasks, by whether
       the kit alone (the same reviewer, CI and AGENTS.md, without fid)
       would have caught it; Mark spot-checks a sample;
     - **seeded defects** in the projects' tasks, each recorded with the
       layer that caught it (reviewer, check or fid gate) and whether the
       kit's layers alone would have caught it;
     - the **resume and take-control drills**;
     - **per task:** Mark's active minutes, tokens, rework cycles, workflow
       words and defects found later, against rough baselines (V1's
       archived figures, and fid's own weeks before the loop);
     - **Mark's verdict:** "would you choose this again?"
   - If the catch audit is ambiguous on the decision date, two or three
     tasks run without fid then, as the comparison.
   - One sentence on why, from this brief's first bullet.
5. **Kill criteria.** Keep the numbered list, its order and the closing
   "If these fail" paragraph. Criteria 1, 5 and 6 keep their substance
   (reword "the trial" to "the evaluation" if they use it). Rewrite 2 to 4
   so none compares against a kit-only arm:
   2. The catch audit finds fid catching false, stale or inadequate claims
      that the kit alone would have missed (how many: set before 3.4).
   3. Seeded defects are caught before merge and no Assured defect escapes
      (the catch rate required: set before 3.4).
   4. Mark's minutes and tokens per task stay within bounds set before 3.4,
      against the baselines.

## The decisions record

1. **A new section, "## Decided 2026-12-13 (jig skills review)",** after the
   last "Decided" section, in that section's style:
   - one sentence on the session (Mark and the orchestrator, one decision
     per message) and the review document's path;
   - the ten decisions, one or two sentences each, from the review's
     "Decisions taken (2026-12-13)";
   - what they change in this record: the evaluation replaces D13's trial;
     the rollout order replaces D11's; D14's slots are now the eleven
     skills (`tdd` and the builder habit fold into `build`; `verify-app`
     becomes `create-verify` and `maintain-verify`; `plan` is `plan-work`),
     its curation rule reads "a skill goes beyond kauri only after it has
     helped on a real task there", its order line gives way to "all eleven
     are written before kauri installs v0.1.0, and Mark tags jig at each
     install", and `grill-with-docs` no longer stays user-level (it is
     removed when the kit's `grill` installs);
   - who writes and reviews the skills: gpt-6.1-sol writes eight from
     briefs, fresh Claude Opus 5.5 sessions write `orchestrate`, `catch-up`
     and `retro`, and GPT-6.3 Astra and a fresh Opus 5.5 session review
     every skill, their findings reconciled by the orchestrator. jig's work
     is orchestrated by hand, not through fid's loop;
   - "Earlier mentions of 'the trial' now mean the evaluation, and 'after
     the trial' means after its decision date."
2. **Amendment notes.** One dated note each, in the "(Amended …)" style the
   record already uses, pointing to the new section:
   - **D11:** the order is now kauri, hearth, yoyu, each starting on an
     event (RESET 3.4–3.6); yoyu no longer waits for the kill criteria.
   - **The "V1 docs archive" paragraph:** yoyu's archive happens at its
     setup (RESET 3.6), and kauri's and yoyu's setups also delete V1's
     skill folders.
   - **D13:** replaced by the evaluation in RESET.md.
   - **D14:** its slots, curation rule, order and `grill-with-docs`, as
     above.

   Leave the earlier text as it is.

## ADR-0013

Add a one-line amendment note in the style of the existing "Amended on
2026-11-10 by ADR-0014" note: "Amended on 2026-12-13: the trial and its
kill criteria are now the evaluation in RESET.md (decisions record, Decided
2026-12-13)."

## Out of scope

- Any other file: AGENTS.md, specs, other briefs, the review document.
- The evaluation's thresholds and date, which Mark sets before 3.4.
- Any change to jig.
