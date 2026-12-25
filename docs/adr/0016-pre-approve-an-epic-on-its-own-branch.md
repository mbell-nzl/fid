---
status: proposed
date: 2026-12-26
---

# Pre-approve an epic, and accept it once from its own branch

Mark may approve all of an epic's work up front. The loop then builds it on a branch
of its own, without stopping for him at each Assured task. The loop and fid put none of
it on `main` until he accepts the finished epic.

## Context

Mark approves and merges every Assured task himself. Between 8 and 24 December 2026,
29 of fid's Assured tasks spent 60 hours in the loop and 190 hours waiting for him.
He works at the level of design, product and validation, and seldom reads a whole
change. Reviewers and the judge caught the code problems. His own part added the most
at the two ends: settling the plan, and judging the result.

Two reviewers compared pre-approved work merging straight to `main` with an epic
branch. Both chose the branch, because refusing the result then costs nothing. A
rehearsal on FID-eb0af1 passed on 2026-12-26: a fresh reviewer found both planted
faults, Mark decided twice from one page, the accepted result reached the practice
`main` whole, and refusing left it untouched.

## Decision

Points marked **(Mark)** are his decisions of 24 to 26 December 2026.

### The approval

- It is a separate choice Mark makes for one epic, at a terminal. Without it, he
  approves and merges each Assured task as now **(Mark)**.
- It covers the whole epic, with no limit on Assured tasks or hours **(Mark)**.
- It freezes the plan he read: the tasks, their criteria, planned lanes, order and
  links, the validations, and the text of the brief and recipes. Any change pauses the
  run until he confirms the difference. That includes a new task that blocks an old one,
  which an ordinary approval lets through. A lane raised by the files a task touched is
  not a change.
- He can withdraw it at any time with one command. That is recorded, survives restarts,
  and stops anything not yet merged.
- The epic needs at least one validation that can be checked before landing.
- An epic may change fid's own rules **(Mark)**. A change to pre-approval itself is never
  covered: he approves and merges that task himself, on `main` **(Mark)**. The policy
  lists the files that implement it, and fid refuses to merge a covered task that
  touches one.
- One pre-approved run per project at a time.

### Where the work goes

- fid records the run: its epic, its branch `epic/<epic ID>`, and the `main` commit it
  started from, whose CI was green.
- Whether a task belongs to a run, and which branch it targets, are facts in the ledger.
  fid checks them at claim, start, hand-off, merge and done, in every worktree. A task in
  a run can't take the ordinary route to `main`, whichever loop picks it up.
- Policy, the loop's code and prompts, and the instructions reviewers and judges follow
  come from `main`, never from the epic. What a task changed, whether it conflicts and
  whether it is up to date are measured against the epic branch.
- The loop merges a task into the epic branch when its checks, CI and reviews have
  passed, the judge says MERGE, and the approval is still current. Assured tasks always
  get both reviews. fid gives permission for one pull request, one target, one head and
  one base, and afterwards confirms that the merge matches.
- fid records that merge as made under the epic's approval, not individually approved.
- The task is then **in the epic**, not done. Its worktree is released and the epic's
  next task may start. Work outside the epic that depends on it keeps waiting.

### Keeping the branch honest

- GitHub requires a pull request with passing, up-to-date checks on `epic/**`, and
  forbids force-pushes.
- Every commit on the branch's first-parent line must be a task merge or an update from
  `main` that fid recorded. Otherwise the run stops.
- Agents and Mark share one GitHub login **(Mark)**. So a session that ignored its
  instructions could still merge a pull request by hand. fid would notice and stop the
  run, but only afterwards. Agents get a login of their own if that ever happens.
- `main` is brought in after the last task, and earlier only when a task needs it or a
  conflict is coming. It must be at a commit whose CI is green.
- An update whose tree equals git's own clean merge needs no review. Any other tree,
  including one with renumbered migrations, is new work with a hand-off, both reviews
  and the judge.

### What stops the run

A changed plan, or a question the plan doesn't settle. A second judge HOLD on the same
task. The rework cap. A commit or merge fid can't account for. A covered task that
touches pre-approval itself. Red CI on `main`. Mark's withdrawal.

Inside a run no decision of Mark's is pending on a task, so the judge's call is shown at
once. A first HOLD sends the task back with its reason, once per task.

### Landing

Landing is its own step, not a task in the plan. It reuses the checks, reviews, judge
and approval, but the ordinary merge path never touches it.

- After `main` is brought in, the full checks run on that exact commit, and again after
  every fix. The epic's check validations run there too.
- The pull request to `main` stays a draft until Mark accepts **(Mark)**. The loop never
  marks it ready. CI runs on these drafts **(Mark)**.
- A session that built and reviewed nothing in the epic reviews it whole, accounts for
  every commit, and writes one page for Mark. A separate reviewer and the judge follow.
  The judge's call stays sealed until Mark answers.
- fid prints the facts from its own records, apart from the reviewer's opinion: the rules
  the epic changes; plan changes he confirmed; questions, and who answered them; open
  findings; conflicts; which checks ran on which commit, and what is missing. The page
  opens with the rules **(Mark)**. A change to a file that defines a check counts as one,
  and the reviewer says whether the check got weaker.
- Mark can record human validations on this commit before he answers.

He decides on the whole epic, never on part of it **(Mark)**:

- **Accept.** This covers the plan, both branch tips and the tested tree, and lapses if
  any of them moves. If the judge also says MERGE, the same command merges with a merge
  commit, reusing the CI result for that tree. Once `main` is green, one recorded event
  completes every task together.
- **Send back.** His words become the finding. The loop fixes it, or takes a task out by
  reverting its merge, and that task goes back to not done. Then come full checks,
  reviews and a new page. This doesn't count towards the rework cap.
- **Refuse.** Nothing reaches `main`. No task counts as done or cancelled, so work that
  depends on them keeps waiting. The branch stays until he says to delete it.

fid records the acceptance, the merge attempt, the merge it saw and the completion
separately. After a crash or a lost connection it looks at GitHub before trying again.
Red CI on `main` after a landing stops every automatic merge until it is fixed.

**Proposed, for Mark to decide:** some validations need the installed product in real
use. The plan marks them "after landing". They don't hold up acceptance, and the epic
stays open until they pass, as today.

## What has to exist first

All of FID-8f65bb, and two tasks now planned for later: answers given for Mark are
recorded under the name of whoever gave them (FID-468230), and only a person at a
terminal can pass a human validation (FID-0146b6). Without those two, the page could show
as Mark's what an agent decided.

The changes that build pre-approval are approved by Mark one at a time. The first is
useful alone: fid prints the facts page for any epic. Nothing gains new permission until
the failures above have been rehearsed.

## Consequences

- ADR-0013's rule that a person merges Assured work now means `main`. Inside a
  pre-approved epic the loop merges it to the epic branch.
- "Done" keeps its meaning: on `main`, with CI green.
- fid needs a second kind of merge permission, a new task state, evidence tied to a
  commit that isn't on `main`, and one event that completes many tasks. All must survive
  rebuild, backup and restore.
- A fault in one task can hold up the whole epic. Small epics limit that.
- Nothing is installed from an epic branch.

## Rejected

- **Merging pre-approved Assured work straight to `main`.** Refusing would mean
  reverting it, perhaps under later work, and unfinished work could be installed.
- **Accepting some tasks and leaving others.** The rest is a combination nobody built,
  tested or reviewed.
- **Stopping at each task that changes a rule.** 25 of the 37 Assured tasks merged since
  8 December did, so little waiting would be saved.
- **Treating landing as an ordinary Assured task.** It would reuse more, but the ordinary
  path marks such pull requests ready, compares only against `main`, and lets an approval
  outlive the commit it was given for.
- **A project setting that turns it on.** It could become the default by accident.
