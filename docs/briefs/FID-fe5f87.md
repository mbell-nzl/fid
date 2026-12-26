# Epic: honest names and a loop that recovers

Status: draft. fid records Mark's approval, so this line doesn't change when he
gives it.

## Goal

The loop gets past its known faults by itself, or stops safely and says why. A
decision recorded in Mark's name is one he made, and a task he accepted hasn't
changed since.

## Why

These are the gaps from the 2026-12-24 reviews, and faults found since, that aren't in
[FID-8f65bb](FID-8f65bb.md). Today each loop fault needs someone to step in, and
two of them could only be passed by recording a review nobody did. Answers the
orchestrator gives for Mark are recorded as his.

FID-468230 and FID-0146b6 must be done before pre-approval is built
([ADR-0016](../adr/0016-pre-approve-an-epic-on-its-own-branch.md)). FID-11da41 waits for
FID-64c269. The three loop faults, slices 1 to 3, wait for nothing, and nothing waits for
them, so slices 4 and 5 may go first.

## Slices, in order

One PR each, one at a time. The filed criteria stand. This brief settles what they
leave open.

### 1. FID-16e560: an unchanged hand-off after CHANGES leaves the task stuck

Assured: `loops/loop.py`, `loops/prompts/`, `internal/next/`. The loop already stops
when a builder session exits with an error, so the builder first finds out how the
2026-12-21 case got past that. The rest is as filed: no hand-off of an unchanged
head on rework, and fid offers rework instead of a review nobody can take.

There is one exception, seen on FID-703fd0 on 2026-12-25. The reviewer's only
finding asked for evidence, so the builder rightly changed no code, and the task got
stuck the same way.

- An unchanged head may be handed off again when the rework session ended normally and
  its hand-off gives new evidence for every open major finding, naming each one.
- fid then offers one fresh review of that head. The reviewer decides whether the
  evidence closes the finding; the hand-off itself closes nothing.
- If that review still says CHANGES, the task goes back to rework and counts towards
  the rework cap as usual.

### 2. FID-19e1f9: red CI on a handed-off PR has no route back to its builder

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

### 3. FID-0eb729: try again when the project changes while fid is reading it

Assured: `loops/loop.py`, `loops/prompts/builder.md`. Also `internal/project/` and
`internal/checkrun/`.

- fid repeats the whole look at the repository, up to three more times a second
  apart, without holding the ledger's lock, before it refuses.
- Builders usually run `fid check` themselves, so the second try applies to them as
  well as to the loop. It happens once, outside the loop's general 180-second retry.
- A check that had already started is closed without a pass first, and the second try
  uses a new key, so it isn't answered with the old failure.

### 4. FID-468230: record the orchestrator as the one who answered, when it did

Assured: `internal/persondecision/`, `internal/holdwork/`, `internal/journal/`,
`internal/policy/`. Being listed in `[actors] orchestrators` on the default branch
is the delegation. The record names the question answered and the policy it was
answered under. `docs/specs/04_TRD_CONFIG.md` says today that the list never grants
person decisions, and changes to say it grants moving tasks and answering, and
nothing else. jig's orchestrate skill tells the orchestrator to answer as the
person. The orchestrator files that change in jig, and it is installed here before
V1 starts.

### 5. FID-0146b6: a person's validation pass needs a terminal and a real reason

Assured: `internal/epicwork/`, `cmd/fid/epic*.go`, since FID-b9208d. An unfilled
placeholder is text in angle brackets with a letter straight after `<`, such as
`<seconds>`. `5 < 10` and `<5 s` are ordinary text.

### 6. FID-11da41: accepting a single task lapses when its criteria change

Assured: `internal/holdwork/`, `internal/workrecord/`, `internal/journal/`. It answers
FID-64c269's criterion 2, as Mark decided on 2026-12-25.

The task needs accepting again, or its epic's plan approving, before anyone can claim
or start it. A started task carries on. Of 97 tasks Mark had accepted singly by
2026-12-25, 21 had criteria added later.

## How we'll know it worked

Evidence is gathered from each feature's install onward, and kept in the
orchestrator's notes with record IDs. Rare cases are rehearsed on a ledger copy. An
unmet starting condition is blocked, not a pass.

| | Promise | How it's checked | Pass |
| --- | --- | --- | --- |
| V1 | A decision in Mark's name is Mark's, and what he accepted hasn't changed. | Human, `docs/recipes/decisions-in-my-name.md`: Mark reads every decision recorded as his since the install, and at least one answer from the orchestrator and one from him. On a copy, a script tries a pass with a good reason, a pass is tried from a terminal with a placeholder left in, and a criterion is added to an accepted task. | He recognises each as his. Each answer is under the right name. Both bad passes are refused for the right cause and record nothing. The accepted task asks for him again and can't be started. |
| V2 | The loop's side: it gets past the three loop faults, or stops safely and says why. | `check:loop-selftest`. | Passes on main, with a named test for each of slices 1, 2 and 3. |
| V3 | fid's side of the same three faults. | `check:integration`, with the real fid. | Passes on main, with a named journey each for `fid next`, `fid check` and the return from CI. |

## Out of scope

- Anything in FID-8f65bb.
- Stopping an agent that sets out to get round fid.
- Rewriting any past record.

## Decision index

- Address all the gaps the reviews found: Mark, 2026-12-24.
- Accepting a single task lapses when its criteria change: Mark, 2026-12-25.
- Split these from FID-8f65bb, so pre-approval waits for less: Mark, 2026-12-25.
