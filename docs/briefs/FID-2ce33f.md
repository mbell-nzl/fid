# FID-2ce33f: pre-approve an epic and accept it once (first version)

Tasks, their order, criteria and checks are in fid. This brief holds the reasoning they
share. The design itself is [ADR-0016](../adr/0016-pre-approve-an-epic-on-its-own-branch.md).

## Goal

Mark approves an epic's plan once. The loop builds all of it on a branch of its own
without stopping between tasks, and Mark decides once on the finished result. Until Mark
accepts, nothing reaches `main`.

Since 20 December, fid's Assured tasks have averaged 1.8 hours in the loop and 3.2 hours
waiting for Mark, and each one holds up the next in its epic.

## What the first version leaves out

Each has a safe answer until the next epic. The second is narrower than Mark's decision
that a pre-approved epic may change any rule, so it is only for now.

| Left out | Until then |
| --- | --- |
| Taking a task out of a running epic | A new approval can't do it either. Mark sends the epic back for a fix, or refuses it. |
| Running both versions of a check the epic changes | A task, fix or conflict resolution that touches a workflow, or a file defining a check or the CI gate, goes back to its builder to leave it alone. If it can't, the run stops and that epic isn't suited to pre-approval yet. Epics that change other rules are fine. |
| Building several tasks of one run at once | A pre-approved epic must be sequential. Only the run moves its branch, so a task can't fall behind or conflict there. |

## Rules for every task here

- **Each is Assured, and one pull request.** Mark approves and merges it. Pre-approval
  never covers a change to itself, so this epic can't use its own feature.
- **Nothing runs for real before the last task.** Until then every normal build of fid
  refuses to pre-approve, or to permit or land anything under a pre-approval, including
  one that was restored or imported. Tests and rehearsals use a build tag that no install
  uses, with a throwaway ledger and backup and stub GitHub. The last task removes the tag.
  A remote-based test for "is this a rehearsal" was rejected: a live clone can fetch from
  a local mirror while `gh` still targets GitHub.
- **Everything recorded survives** replay, rebuild, backup, restore, export and import. An
  epic without a pre-approval behaves exactly as it does today. Until the last task of
  this epic merges, pre-approval records written by earlier rehearsal builds are
  unsupported. fid refuses such a journal or archive with a reason and grants no
  permission from it. Current rehearsal records must still survive all recovery paths
  (Mark, 2026-12-29, PDN-b092a6).
- **New records and policy keys are installed before anything writes them.** fid's loop
  runs the installed fid on its live ledger, and an unknown policy key stops fid. A pull
  request that adds a record, a key or an output shape says so. The orchestrator then
  stops the loops, replays a copy of the ledger, accepts the new build and restarts the
  loops with matching scripts. After an incompatible write, fix forward.
- **Each task adds its own journey** to the rehearsal harness, so the last task only has to
  run them together.

## Words

- The **epic branch** is `epic/<epic ID>`.
- A **run** is one pre-approved epic being built, from its approval to landing, refusal or
  withdrawal.
- **Landing** is the epic branch's merge into `main`.
- A task merged into the epic branch is **in the epic**. It isn't done until the epic lands.
- A **protected path** is one no run may change. The policy lists them, and the list names
  itself.

## Where the design is easy to get wrong

- **Permission can go stale while CI runs.** Matching the pull request's head isn't enough,
  because the base can move too. Check the approval, target, both tips and the tested tree
  again immediately before each merge is sent.
- **CI tests a merge GitHub makes up,** not the branch itself. Show that its tree equals the
  reviewed one rather than assuming it.
- **Marking a draft ready starts new CI.** For a moment only skipped runs exist, so
  `quality` alone can look settled. Wait for the run that starts, and require `checks` and
  all four shards too.
- **A head match can hide an early merge.** Someone can point a task's pull request at
  `main`. Look for that, and for the epic's own commits already on `main`.
- **Two records for each merge.** Write what fid is about to do before it asks GitHub, and
  what GitHub shows afterwards. A lost reply is then a question for GitHub, never a reason
  to try again.
- **Whose decision it was.** A merge inside a run is made under the pre-approval. No record
  may say Mark approved that task.
- **Agents start inside the changed code.** Their instructions and settings come from
  `main`, and the changed versions are only something to review.
- **One finishing record for all tasks** must fit in the journal's 1 MiB event limit, so it
  names receipts instead of copying them.
- **The judge's two calls differ.** On a task in a run it is shown at once, because no
  person is about to decide. On the whole epic it stays sealed until Mark's answer.

## Out of scope

- The three things left out above.
- Separate GitHub logins for agents, and stopping an agent that sets out to get round fid.
- More than one run at a time in a project, or accepting part of an epic.

## Decision index

- The design, with Mark's decisions of 24 to 26 December 2026: ADR-0016.
- One judge, in pre-approved epics too, and for now it is Astra: Mark, 2026-12-28. The
  evidence is in the [decisions record](../reset/2026-10-31-reset-decisions.md)
  under "Judge evaluation". FID-75ea43 looks at a second judge after two
  pre-approved epics.
