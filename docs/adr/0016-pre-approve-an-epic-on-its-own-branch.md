---
status: proposed
date: 2026-12-26
---

# Pre-approve an epic, and accept it once from its own branch

Mark may approve all of an epic's work up front. The loop then builds it on a branch
of its own, without stopping for him at each Assured task. Nothing reaches `main`
until he accepts the finished epic.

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

- It is a separate choice Mark makes for one epic, at a terminal. The default is
  unchanged: without it, he approves and merges each Assured task as now **(Mark)**.
- It covers the whole epic, with no limit on Assured tasks or hours **(Mark)**.
- It binds the plan he read: tasks, criteria, lanes, order, validations, and the text
  of the brief and recipes. If any of these changes, the run pauses until he confirms
  the difference. A raised lane is not a change of plan.
- fid refuses it for an epic with no validations, and unless every check validation
  has been seen to fail when it should.
- An epic may change fid's own rules **(Mark)**. A change to pre-approval itself is
  never covered: that task is approved and merged by him, on `main`, one at a time
  **(Mark)**.
- One pre-approved run per project at a time.

### The run

- The loop creates `epic/<epic ID>` from a `main` whose CI is green, and records the
  commit.
- Every task gets what an Assured, Standard or Routine task gets today: the checks, CI,
  its reviews, the judge. For Assured tasks both reviews are always required and the
  judge must say MERGE.
- When all of that holds, the loop's script merges the task's pull request into the
  epic branch. No agent session does. fid records it as merged under the epic's
  approval, not individually approved.
- Policy always comes from `main`, and so do the loop's code and prompts. What a task
  changed, whether it conflicts and whether it is up to date are measured against the
  epic branch. These two lookups are one today and must be split.
- Briefs and recipes are read from the approved version.
- A merged task is **in the epic**, not done. That releases its worktree and lets the
  epic's next task start. Work outside the epic that depends on it keeps waiting.

### Keeping the branch honest

- GitHub's rules for `epic/**` require a pull request with passing, up-to-date checks,
  and forbid force-pushes. Agents and Mark share one login, so GitHub can't tell them
  apart **(Mark)**. fid therefore checks the branch itself.
- fid refuses to go on if a commit on the branch's first-parent line isn't a task merge
  or an update from `main` that it recorded.
- `main` is brought in when a task is about to start and `main` has moved, and always
  after the last task, and only at a commit whose CI is green.
- An update from `main` whose tree equals git's own clean merge needs no review. Any
  other tree is new work: it gets a hand-off, both reviews and the judge.

### What stops the run for Mark

A changed plan. A question the plan doesn't settle. A judge HOLD that one rework
doesn't clear. The rework cap. A commit fid can't account for. A task that would change
pre-approval itself. And Mark, at any time, with one command. The run waits; nothing is
lost.

### Landing the epic

Landing is one ordinary Assured task that fid adds to the epic when its last task is
in. Its hand-off is the epic branch with `main` brought in.

- The full checks run on that exact commit, after every fix and before any report. The
  epic's check validations run there too.
- Its pull request to `main` stays a draft until Mark accepts **(Mark)**. CI also runs
  on these drafts **(Mark)**.
- The primary review is done by a session that built and reviewed nothing in the epic.
  It accounts for the whole branch, reviews any unreviewed merge work, and writes one
  page for Mark. The separate review and the sealed judge run as for any Assured task.
- fid prints the facts the page rests on: every rule the epic changes, before and
  after; plan changes he confirmed; questions answered for him; open findings;
  conflicts; and which checks ran on which commit. The page opens with the rules
  **(Mark)**, then the exceptions.

Mark decides on the whole epic, never on part of it **(Mark)**:

| Answer | What it is in fid | What happens |
| --- | --- | --- |
| Accept | He approves the landing task, bound to that exact commit | The draft is made ready and merged with a merge commit, reusing the commit's CI result. When `main` is green, every task in the epic is done together. |
| Send back | Rework on the landing task, with his words as the finding | The loop fixes it, or takes a task out by reverting its merge. Then full checks, reviews and a new page. |
| Refuse | He cancels the landing task | `main` is untouched. The tasks go back to not done, and the branch stays until he says to delete it. |

If either branch moves after the page is written, the acceptance no longer applies.
Human validations can be recorded on the landing commit before he accepts, and stay
valid if that commit is what lands.

## What has to exist first

FID-8f65bb: the rules agents work under are Assured, an approval lapses when its plan
changes, only an accepted fid can touch a real ledger, automatic merges are recorded
truthfully, and the Opus judge has been tested on known faults. The changes that build
pre-approval are themselves approved by Mark one at a time.

## Consequences

- ADR-0013's rule that a person merges Assured work now means `main`. Inside a
  pre-approved epic the loop's script merges it to the epic branch.
- "Done" keeps its meaning: on `main`, with CI green.
- A fault in one task can hold up the whole epic. Small epics limit that.
- `main` may move under a long run. Agents then resolve conflicts, and that work is
  reviewed.
- One shared login stays a weakness. If an agent ever merges something it shouldn't,
  agents get a login of their own.
- Nothing is installed from an epic branch.

## Rejected

- **Merging pre-approved Assured work straight to `main`.** Refusing would mean
  reverting it, perhaps under later work, and unfinished work could be installed.
- **Accepting some tasks and leaving others.** The rest is a combination nobody built,
  tested or reviewed.
- **Stopping at each task that changes a rule.** 25 of the 37 Assured tasks merged since
  8 December did, so little waiting would be saved.
- **A project setting that turns it on.** It could become the default by accident.
