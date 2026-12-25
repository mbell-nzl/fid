# Epic: honest records and protected rules

Status: draft. fid records Mark's approval, so this line doesn't change when he
gives it.

## Goal

When fid says Mark decided something, he did, and what he agreed to hasn't changed
since. No agent can loosen the rules it works under without his approval. And three
known faults no longer stop the loop or force a false record to get past them.

## Why

Mark wants to approve larger pieces of work up front and let agents build them
alone. Reviews of that idea on 2026-12-24 found places where fid's own records
would overstate what he agreed to, or where an agent could change its own rules in
a pull request that merges by itself. These come first, because everything later
relies on them. They are worth having even if pre-approval is never built.

## Slices, in order

One PR each, in sequence. The filed criteria stand. This brief settles what they
leave open. The list in slice 1 is **Proposed**: Mark settles it when he approves.

### 1. FID-b9208d: make the code and instructions that steer agents Assured by path

Assured: `.fid.toml`. Also a policy test, `AGENTS.md` and `docs/specs/04_TRD_CONFIG.md`.

**Proposed** list for criterion 2. The rule behind it: code that records a person's
decision, or decides whether one still counts, is Assured. Code that only shows it
or passes a command along is not.

| Path | What it does | Today | Proposed |
| --- | --- | --- | --- |
| `internal/holdwork/**` | Accepts tasks, records answers, allows rework, closes findings, takeovers, hand-offs | Standard | Assured |
| `internal/workrecord/**` | Says which tasks still need accepting and how much rework is allowed | Standard | Assured |
| `internal/epicrecord/**` | Decides whether an epic may close | Standard | Assured |
| `internal/completionrecord/**` | Records and rechecks what `fid done` relied on | Standard | Assured |
| `internal/mergehold/**` | Records a person's hold on a merge | Standard | Assured |
| `internal/questions/**` | Reads and resolves questions to a person | Standard | Assured |
| `internal/decisionview/**` | Works out whether an approval or waiver is current, and a task's lane | Standard | Assured |
| `internal/policysnapshot/**`, `internal/config/policy_config.go` | Record and interpret the policy work is done under | Standard | Assured |
| `internal/issues/{lane,transition,work,move}.go` | Who may lower a lane, cancel, start or move work | Standard | Assured |
| `.codex/**`, `.claude/**` | Agents' settings, reviewer definition and skill links | Standard, `.md` Routine | Assured |
| `RESET.md` | States the lane and merging rules | Routine | Assured |
| `internal/{holds,project,status,show}/**`, the rest of `internal/issues/**` and `cmd/fid/` | Reservations, reading the repository, display, passing commands along | Standard | Standard |

Of fid's last 72 merges, about 24 were Assured by path. Criterion 1's list would have
added 8, `RESET.md` 3, and the rest of this list none. Done marks no longer go in
`RESET.md` for fid tasks, so they won't raise anything.

The task also corrects the comment in `.fid.toml` that names a cancelled task.

### 2. FID-0bb80c: keep a fid that isn't the accepted one away from the live ledger

Assured: `internal/journal/`. Also `internal/config/`, `internal/backup/`,
`cmd/fid/`. It comes before the slices that change the journal.

The accepted fid is the one that was installed on purpose. Mark chose this on
2026-12-25, for criterion 3.

- **Accepting a build** is one command, run by the new fid itself as the last step of
  an install, after it has replayed a copy of the ledger. It records the build's
  commit, the one accepted before it, and the ledgers it protects, in fid's own
  settings folder outside any project. A build with uncommitted changes, or with no
  commit stamped in it, can't be accepted.
- **Protected ledgers** are the exact folders on that list. fid's and kauri's go on
  it. Every worktree of a project shares its one ledger, so all are covered.
- **What is refused:** any other build, before it locks, reads, rebuilds, restores or
  backs up a protected ledger. The message names both builds.
- **Going back** to the build accepted before works without a new step.
- **Everything else works as now.** A ledger that isn't on the list has no guard.
  That covers fid's tests, CI, a first install, and copies of a ledger in another
  folder.
- **The backup is protected too.** Only the accepted build may write to a protected
  project's backup folder, even from a copy of its ledger. Otherwise a copy that has
  gained test records could push them to the real backup and block the next one.
  Rehearsals use a separate backup folder.
- It guards against accidents, not against an agent that sets out to get round it.
  A build from before this change can't refuse anything.

### 3. FID-64c269: an epic's plan approval goes stale when a task's criteria change

Assured: `internal/epicplan/`, `internal/epicwork/`, `internal/holdwork/`,
`internal/journal/`. Committed text is slice 11, and accepting a single
task is slice 12.

- **What approval covers:** the epic's tasks and subtasks, their criteria, planned
  lanes, sequence and declared blocking links, the epic's own blockers and scheduling,
  and the validations. Priority counts only where it decides the order.
- **What never lapses it:** progress. That includes status, holds, reviews, usage, a
  blocker being finished, and a lane raised at hand-off because of the files a task
  touched. Titles, summaries and labels don't lapse it either.
- **A blocker a builder finds** while working keeps today's exception, more narrowly.
  A task filed after the approval that blocks an open task in the same epic doesn't
  need accepting and doesn't lapse the approval, before or after either is done.
  fid records the exception and the criteria it covers. It never excuses a change to
  a task that was already approved, or a later change to the blocker itself.
- **What Mark sees:** `fid status` and the approval preview list what changed since
  the last approval, by task, even when no task is left to start.
- **Checked again at `fid start`**, not only when the task is offered, so a change
  between the two is caught. Started work carries on.
- **Approvals from before this change** stay in the record. An open epic with one
  needs approving again before another task starts or it closes.

### 4. FID-468230: record the orchestrator as the one who answered, when it did

Assured: `internal/persondecision/`, `internal/holdwork/`, `internal/journal/`,
`internal/policy/`. Being listed in `[actors] orchestrators` on the default branch
is the delegation. The record names the question answered and the policy it was
answered under. `docs/specs/04_TRD_CONFIG.md` says today that the list never grants
person decisions, and changes to say it grants moving tasks and answering, and
nothing else. jig's orchestrate skill tells the orchestrator to answer as the
person. The orchestrator files that change in jig, and it is installed here before
V2 starts.

### 5. FID-2c4cfb: record a merge as automatic only when the loop made it

Assured: `loops/loop_merge.py`, `internal/mergework/`, `internal/mergerecord/`,
`internal/journal/`.

- Each attempt has its own ID. Recording the same attempt again keeps it, and a new
  attempt gets a new one. It has an ending: merged, refused, or unknown when the
  loop stopped or lost GitHub's reply. Later evidence adds to the record and rewrites
  nothing.
- A merge counts as automatic only with an attempt that ended "merged" for that
  commit. With an unknown ending the record says "unclear".
- fid no longer records a merge it merely observed as Mark's own MERGE decision, as
  it does today. Only his approval is his decision. Comparisons with the judge leave
  the others out.
- An unclear merge followed by red CI stops automatic merges, as an automatic one
  does. A manual one doesn't, as today.
- Seeing the same merge again, before or after its attempt is confirmed, adds what is
  new and never fails. `fid status`, `fid show` and the usage report all say
  automatic, manual or unclear.
- A person's explicit HOLD is still recorded as it is now.

### 6. FID-5c83aa: test the Opus judge on past hand-offs with known defects

Standard: `docs/reset/2026-10-31-reset-decisions.md`. The orchestrator runs the
judge before this slice starts and gives the builder the results. The judge's input
leaves out pull request comments, reviews and later commits, which would give the
answers away.

### 7. FID-0146b6: a person's validation pass needs a terminal and a real reason

Assured: `internal/epicwork/`, `cmd/fid/epic*.go`, after slice 1. An unfilled
placeholder is text in angle brackets with a letter straight after `<`, such as
`<seconds>`. `5 < 10` and `<5 s` are ordinary text.

### 8. FID-16e560: an unchanged hand-off after CHANGES leaves the task stuck

Assured: `loops/loop.py`, `loops/prompts/`, `internal/next/`. The loop already stops
when a builder session exits with an error, so the builder first finds out how the
2026-12-21 case got past that. The rest is as filed: no hand-off of an unchanged
head on rework, and fid offers rework instead of a review nobody can take.

### 9. FID-19e1f9: red CI on a handed-off PR has no route back to its builder

Assured: `loops/loop.py`, `internal/next/`, `internal/holdwork/`,
`internal/journal/`. If it won't fit one PR, the builder proposes a split.

- The loop looks at CI on every handed-off pull request, Assured ones included. fid
  itself makes no new network call.
- When a check the policy requires has failed on the hand-off's exact head, the loop
  looks at the open pull request, its head and that check's latest run once more, then
  records the failure once, with the run, attempt and link. A person can record the
  same by hand.
- fid then offers the task to its builder as rework in its kept worktree, with the
  failure as guidance that survives an interruption. It refuses if the hand-off has
  changed, a merge is recorded, or a review is under way.
- A cancelled, skipped, missing or running check is not a failure.
- The loop goes on to that rework in the same run instead of stopping.
- Each return counts once towards the rework cap, so a test that keeps failing still
  stops and asks Mark.

### 10. FID-0eb729: try again when the project changes while fid is reading it

Assured: `loops/loop.py`, `loops/prompts/builder.md`. Also `internal/project/` and
`internal/checkrun/`.

- fid repeats the whole look at the repository, up to three more times a second
  apart, without holding the ledger's lock, before it refuses.
- Builders usually run `fid check` themselves, so the second try applies to them as
  well as to the loop. It happens once, outside the loop's general 180-second retry.
- A check that had already started is closed without a pass first, and the second try
  uses a new key, so it isn't answered with the old failure.

### 11. FID-8b0954: an epic's approval covers the text of its brief and recipes

Assured: `internal/epicplan/`, `internal/journal/`, `loops/loop.py`. Split from
FID-64c269 to keep each PR reviewable.

- Approval also covers the committed text of the epic's brief, its tasks' briefs and
  each human validation's recipe. It records the default-branch commit they were read
  from and a digest of each, so fid can show what changed and replay without Git.
- A linked file that isn't there yet is shown as missing, and adding it later lapses
  the approval.
- A changed recipe also makes an earlier pass of that validation stale.
- The file versions are checked again after Mark confirms. When a task first starts,
  fid records which approval applies to it. Builders and reviewers get the brief from
  that approval's commit throughout, on resume, on rework and after a later
  approval. If it can't be read, or doesn't match its digest, the loop stops and says
  so. It never swaps in newer text silently.

### 12. FID-11da41: accepting a single task lapses when its criteria change

Assured: `internal/holdwork/`, `internal/workrecord/`, `internal/journal/`. It answers
FID-64c269's criterion 2, as Mark decided on 2026-12-25.

The task needs accepting again, or its epic's plan approving, before anyone can claim
or start it. A started task carries on. Of 97 tasks Mark had accepted singly by
2026-12-25, 21 had criteria added later.

## How we'll know it worked

Evidence is gathered from each feature's install onward, and kept in the
orchestrator's notes with record IDs. Rare cases are rehearsed on a ledger copy, so
nothing waits for an accident. Each human validation has its own short recipe. An
unmet starting condition is blocked, not a pass.

| | Promise | How it's checked | Pass |
| --- | --- | --- | --- |
| V1 | No change to the agents' rules merges without Mark. | Human, `docs/recipes/rules-need-mark.md`: the orchestrator lists every merge since slice 1 that touches a listed file, with its lane, approval, waivers and who merged it. The policy test covers every path, and controls that stay Routine or Standard. | At least three such merges, each Assured and approved by Mark or waived by him by name, and none automatic. |
| V2 | A decision in Mark's name is Mark's. | Human, `docs/recipes/decisions-in-my-name.md`: Mark reads every decision recorded as his since the install, and at least one answer from the orchestrator and one from him. On a copy, a script tries a pass with a good reason, and a pass is tried from a terminal with a placeholder left in. | He recognises each as his. Each answer is under the right name. Both bad passes are refused for the right cause and record nothing. |
| V3 | An approval covers what Mark read, and lasts while work goes to plan. | Human, `docs/recipes/approval-covers-plan.md`. On a copy: after approval, change a criterion, a lane, the order, a brief and a recipe, one at a time, once between claim and start; then re-approve and rebuild. On the live ledger, take one task whose lane is raised at hand-off, or a rehearsed one, from start to done. | Each change lapses the approval and is named, and the claimed task can't start. The finished task didn't lapse it. |
| V4 | Merge records are right. | Human, `docs/recipes/merge-records.md`: compare every merge since the install with GitHub and the loop's logs. On a copy: a refused attempt then a manual merge, a lost reply, and red CI after each. | Every live merge is recorded correctly. On the copy the refused attempt says manual, the lost reply says unclear, and red CI stops automatic merges after the unclear one but not the manual one. If no live merge was automatic, one is rehearsed too, and must say automatic. |
| V5 | Mark knows whether the Opus judge catches bad changes. | Human, `docs/recipes/opus-judge-test.md`: read the result and the inputs the judge was given. | All five calls are there, none of the inputs gave the answer away, and Mark has recorded what follows from any miss or false alarm. |
| V6 | Unaccepted builds can't touch a protected ledger. | Human, `docs/recipes/accepted-build.md`, on a full copy that is on the protected list: run a read, a write, a rebuild, a restore and a backup with a build from an unmerged branch and with `go run`. Restore into an empty folder. From a second copy that isn't on the list, try a backup to the protected backup folder. Then use the accepted build, the one before it, and the accepted build in kauri. | Each unaccepted try is refused and every file's digest and the backup's last commit are unchanged. The accepted builds work. |
| V7 | The loop's side: it gets past the three faults, or stops safely and says why. | `check:loop-selftest`. | Passes on main, with a named test for each of slices 8, 9 and 10. |
| V8 | fid's side of the same three faults. | `check:integration`, with the real fid. | Passes on main, with a named journey each for `fid next`, `fid check` and the return from CI. |

## Out of scope

- Pre-approving Assured work, an epic branch, and separate GitHub logins for agents.
- Stopping an agent that sets out to get round fid.
- Editing or removing criteria (FID-3ebd97).
- Rewriting any past record.

## Decision index

- Address all the gaps the reviews found, as one epic: Mark, 2026-12-24.
- FID-64c269, FID-16e560 and FID-19e1f9 join it: Mark, 2026-12-25.
- Accepting a single task lapses when its criteria change: Mark, 2026-12-25.
- The accepted fid is the one installed on purpose, not any build from merged work:
  Mark, 2026-12-25.
