# GLOSSARY - fid

This document defines current product language under
[ADR-0013](../adr/0013-reset-fid-to-a-ledger-with-receipts.md),
[ADR-0014](../adr/0014-build-the-golden-path-on-a-lean-core.md) and the
[reset decisions](../reset/2026-10-31-reset-decisions.md). It contains no
new interface or storage requirements. Exact commands and JSON shapes live in
[the CLI spec](06_DESIGN_PLAN_CLI.md); the fields a loop may rely on live in
[the loop contract](LOOP_CONTRACT.md).

## Product and durable state

**fid**
Definition: A local-first work ledger with receipts for agent-written code.
It tracks Issues, evaluates project lane policy and records checks, reviews
and people's decisions.
Use when: naming the product that owns work state and evidence.
Avoid: describing fid as the kit's backend or the owner of agents and technique.

**Kit**
Definition: The engineering method around fid: curated skills, a reviewer
agent and a default loop, copied into a project. The kit owns technique;
fid owns the loop contract.
Use when: distinguishing how work is done from its recorded state.
Avoid: treating kit policy compilation or activation as a fid lifecycle.

**Ledger**
Definition: The repository's local operational record in
`$(git rev-parse --git-common-dir)/fid/`, normally `.git/fid/`. Every worktree
shares it. Its journal is canonical; SQLite is a derived projection. The
ledger is never committed to the source repository; `fid backup` preserves it
in a separate backup repository.
Use when: referring to the state shared by this repository's workers.
Avoid: calling a worktree's `.fid/` directory the ledger.

**Journal and Event**
Definition: The journal is the ordered, append-only history of canonical
Events. An Event records one durable fact and the effects that project it.
Use when: explaining audit, replay or reconstruction of state.
Avoid: treating a current SQLite row or a command's text as canonical history.

**Projection**
Definition: Rebuildable state derived from the journal, including SQLite
tables and the views that answer status, selection and detail questions.
Use when: distinguishing a read model from durable history.
Avoid: editing it as a second source of truth.

**Export and restore**
Definition: A portable archive preserves journal history and retained
Artifacts. Restore validates backup members and rebuilds the projection
with the running fid; a newer unsupported archive is refused.
Use when: recovering durable state or moving it to another machine.
Avoid: treating copied SQLite bytes as the canonical backup.

**Project root and worktree**
Definition: The project root is the top level of the git worktree fid runs
in. A worktree has its own checkout and working changes while sharing the
repository's ledger with other worktrees.
Use when: describing discovery, work location or kept changes.
Avoid: confusing the project root with the ledger directory.

**Project-owned prose**
Definition: Requirements, architecture, briefs, specs, recipes and decision
prose whose canonical content lives in project files and git. Issues may
reference it by path.
Use when: distinguishing project intent from fid's recorded facts.
Avoid: copying specs into a second fid document system.

**Recorded reasoning**
Definition: Attributed text explaining a review, finding, response or person's
decision. It belongs to that record and may be displayed or posted to a PR.
Use when: explaining why someone made a call.
Avoid: presenting reasoning alone as a passing check.

**Actor**
Definition: A caller labelled `agent:<id>`, `human:<id>` or `service:<id>`.
Authority comes from actor type: agents and people may work; only people
make a person's decisions; services have no user work rights. Configured
orchestrator actors additionally have the narrowly scoped issue-move and
task-answer rights.
Use when: attributing an action or checking who may perform it.
Avoid: treating a role name or model name as authority or authentication.

## Work inventory and planning

**Issue**
Definition: A durable epic, task or subtask. Issues and their relationships
form the work graph.
Use when: referring to any tracked unit of work.
Avoid: introducing a second durable Work Item hierarchy.

**Summary**
Definition: An optional plain-text paragraph of up to 500 characters that
says what an issue is and why it exists. It helps a person decide what to
do with the issue. Acceptance criteria remain the requirements for the work.
Use when: explaining an issue in the space between its title and its brief.

**Epic**
Definition: A top-level Issue grouping tasks, with sequential or prioritised
scheduling, a validation list and a person's plan approval. A person closes
it after its tasks are done or cancelled and its approval and validation
passes are current.
Use when: grouping related outcomes and deciding how to prove them.
Avoid: equating an epic with a V1 phase.

**Task**
Definition: One independently served unit of work, optionally under an epic.
Its fixed states are `todo`, `in_progress`, `in_review`, `in_epic`, `done`
and `cancelled`. Start, hand-off, rework, the verified epic merge observation,
completion and a person's cancellation own the corresponding moves. A task
in `in_epic` has reached its pre-approved run's branch and remains open for
completion and dependencies outside the run.
Use when: work needs its own build, PR and review lifecycle.
Avoid: using a generic transition to bypass the task commands.

**Subtask**
Definition: An independently meaningful child of a task with acceptance
criteria and plain state transitions. It has no lane and is never served by
`next`, started with `start` or checked with `check`.
Use when: decomposition must remain visible beneath a task.
Avoid: treating it as another independently scheduled build session.

**Acceptance criterion**
Definition: A task- or subtask-level statement of an observable required
outcome.
Use when: specifying what that work must achieve.
Avoid: treating an unchecked assertion as evidence or as an epic validation.

**Validation**
Definition: An epic-level claim with a verifier: `check:<name>`,
`review:<profile>` or `human`. A human validation also names a project-relative
fixture recipe. A validation is due before landing unless its plan records
why it must wait until after landing. Its pass must remain current for the
validation list and the epic's completed-task merges before the epic may close.
Use when: defining how the epic's delivered outcome will be demonstrated.
Avoid: confusing the claim with its pass or with a task acceptance criterion.

**Epic approval**
Definition: A person's approval bound to the epic's full plan: task
membership, criteria, planned lanes, order, declared blocking links and
validations. It also accepts the plan's agent-created tasks and subtasks.
Changes to the plan make it stale. Progress and the recorded discovered-blocker
exception preserve it. Unstarted work waits for current approval, and
started resume, rework, review and judge work continues.
Use when: authorising the plan before automatic work begins.
Avoid: treating it as approval of the eventual code or a task fingerprint.

**Accepted work and discovered work**
Definition: A person's work is accepted immediately. Agent-created tasks and
subtasks are proposed discoveries until accepted by a person or by an epic
approval. A criterion change lapses single acceptance while the task or
subtask is unstarted. A current full epic plan or a new single acceptance
covers the changed criteria. Started work retains acceptance. An
agent-created blocker filed after its epic was approved receives a
recorded acceptance exception for its plan at the first link blocking an
open task in that epic. It can start while approval remains current. Subtasks use their
parent task's epic for acceptance.
Use when: distinguishing proposed work from work eligible to be served.
Avoid: making acceptance another workflow state or approval of the code.

**Lane**
Definition: The task's assurance level: Routine, Standard or Assured. Each
adds evidence requirements. Routine is for work without production code;
Standard covers code changes; Assured covers the trust boundary and other
designated risky paths. Policy defines required checks; Standard adds code
review, and Assured adds a separate session, a person's approval and a
`## Rollback` note. Test-adequacy review applies in every lane when required.
Use when: planning and explaining the evidence needed for this change.
Avoid: treating Routine as an external kit term or lowering a lane as an agent.

**Floor (lane floor)**
Definition: The highest lane required by committed changed paths, compared
with the merge-base of HEAD and the locally known origin default branch.
Assured paths and check-defining paths beat Routine paths; unmatched paths
are Standard; unsupported Git paths are Assured. An empty change has no
floor. Required checks use the higher of lane and floor; hand-off raises the
task atomically when needed.
Use when: explaining why changed paths require stronger assurance.
Avoid: treating today's working-tree policy as trusted policy.

**Hard floor**
Definition: An unwaivable floor set by the built-in `.fid.toml` and
`.github/workflows/**` paths, which always require Assured.
Use when: explaining why a person cannot waive a change to a lower lane.
Avoid: calling every configured Assured path or check's `defined_by` hard.

**Policy snapshot**
Definition: The recorded effective policy, its digest and source: a local
`origin/<default>` commit or built-in defaults. Policy includes actor rules,
check definitions and lane settings. A new snapshot is written only when
the effective digest changes; read-only commands never write one.
Use when: naming the policy a check, hand-off or completion relies on.
Avoid: calling it an Activation or assuming fid fetches policy itself.

## Sessions and delivery

**Session and model attribution**
Definition: One builder, fixer, reviewer or judge invocation, attributed to
an actor and a model named `<family>/<model>`. Build holds and review
reservations retain model attribution; rounds also name the reviewer session.
Use when: distinguishing who built or reviewed a task and comparing model
families for other-model coverage.
Avoid: treating different model names in the same family as other-model review.

**Hold**
Definition: A task handed out by `fid next --claim` to one actor in one
worktree, with its own ID. Heartbeats renew it for an hour. A lapsed hold on
started work leaves that task kept for its worktree; resuming creates a new
hold linked to the old one. Parking, hand-off, takeover and cancellation
end the exact current hold.
Use when: saying who is building a task and where.
Avoid: treating a lapse as proof that its process stopped, or confusing a
build hold with the person's merge HOLD call.

**Kept work**
Definition: A task reserved for its builder worktree after interruption,
waiting, hand-off or requested rework. That worktree receives no other task
while the reservation remains. fid leaves its git changes in place.
Use when: explaining why another worker cannot take the task.
Avoid: assuming that ending a live hold always frees the worktree.

**Park, question and answer**
Definition: Parking ends the current hold explicitly, either as interrupted
with a reason or waiting for a person with a question. A waiting task stays
kept for its worktree. The answer is a decision bound to that task and
question and travels with resumed work, including its actor. A named
orchestrator may answer under its own name on delegated authority.
Use when: leaving enough state for another session to continue.
Avoid: turning an unanswered question into a guessed decision.

**Takeover**
Definition: A person's recorded decision ending an earlier hold or kept
reservation and giving that person a hold in the current worktree. The old
session's subsequent hold commands refuse. Git changes stay where they are.
Use when: taking control of a stuck task.
Avoid: implying that fid moves, resets or deletes the builder's changes.

**Hand-off**
Definition: The immutable receipt of a builder passing a task to review. It
binds PR, head, tree, comparison base, lane, policy and required counting
check results, moves the task to `in_review` and ends its hold while keeping
the builder worktree. A changed delivery needs another hand-off.
Use when: naming which change and evidence review and `done` rely on.
Avoid: confusing it with the retired V1 handoff document.

**Review work and review reservation**
Definition: Due independent review served by `next`, primary before separate,
with the required profiles. An `RCL-` session reserves the review for an
actor and reviewer worktree, separately from build holds. A lapse frees it;
recording its round ends the reservation. An actor who ever built the task
cannot review it.
Use when: coordinating independent review without changing builder attribution.
Avoid: requiring a reservation to record a review produced elsewhere.

**Rework**
Definition: Further building on the original task after a `CHANGES` round or
a proven default conflict returns it to `in_progress`. Its kept builder
worktree receives it before new work, then checks and hands it off again.
Use when: fixing the delivery under review.
Avoid: inventing a new task or a second start for the same fix round.

**Rework cap and allowance**
Definition: The frozen hand-off lane's `rework_cap` limits automatic rework
by counting all rounds asking for changes across streams and hand-offs.
The default is 3; rework is served at the cap and stopped past it. Each
person's task-bound allowance adds rounds; the latest reason travels as
guidance. Counts never reset.
Use when: explaining a `rework-cap` wait and permission to continue.
Avoid: counting findings, resetting the cap on a new hand-off or binding an
allowance to a fingerprint.

**Default conflict**
Definition: The latest hand-off head no longer merges cleanly into the local
origin default branch. Once review and open-major gates are satisfied, fid
can return it to its kept builder worktree as rework, with recorded conflict
evidence. It fetches nothing and creates no review round or cap charge.
Use when: explaining why an approved PR needs a builder update.
Avoid: treating an unavailable comparison as proof of a conflict.

**Epic scope**
Definition: A worker's selection boundary from `next --epic`: every kind of
work, including review and judge work, stays within that epic. Existing
reservations and ordinary scheduling rules still apply.
Use when: running workers on separate epics.
Avoid: treating scope as ownership or a dependency bypass.

## Receipts, review and decisions

**Receipt**
Definition: A durable record of observed or accepted evidence and what it
binds to, such as a check result, hand-off, completion or PR delivery receipt.
Use when: explaining why fid can rely on a fact later.
Avoid: using the term for an unobserved assertion or the retired kernel
Execution Receipt entity.

**Check and check result**
Definition: A named policy command and fid's observation of its execution.
Local execution records its start before spawning and its outcome, output
identity, toolchain and retained Artifacts afterward. A counting pass binds
to this task, tree and check definition: it starts clean, the tree stays
unchanged, ownership remains current and all listed files are kept. The
latest finished result in journal order counts; an unfinished newer start
does not replace it. CI results separately record observed runs on the
merge commit.
Use when: explaining which deterministic evidence qualifies for hand-off.
Avoid: counting a start, another task's pass or caller-reported exit code.

**Artifact**
Definition: Retained file bytes, addressed by digest and linked to a check
result. Availability is separate from the immutable result; required kept
files must still exist with matching digests at hand-off and completion.
Use when: referring to full retained material beyond a bounded output excerpt.
Avoid: treating loss of bytes as deletion or rewriting of the original result.

**Fingerprint and freshness**
Definition: A fingerprint identifies the change from a hand-off's recorded
base and head using the recorded patch-id algorithm. Reviews, task approvals
and waivers are current when their algorithm and fingerprint match. A clean
rebase can preserve them; an edit makes them stale. Checks instead bind to
the tree and their own definition. Epic approval binds to the plan snapshot.
A tree-neutral epic conflict repair binds its reviews to the exact epic base,
pinned main commit and resolved head.
Use when: explaining which evidence survives a later hand-off.
Avoid: equating a commit ID, tree ID and change fingerprint, or promising
that every rebase preserves a fingerprint.

**Round (review round)**
Definition: An immutable attributed review with reviewer actor, model and
session, stream, profiles, verdict, full reasoning, findings, verification
and any earlier-finding dispositions. Ordinary streams are `primary` and
`separate`; their verdicts are `APPROVE` or `CHANGES`. A round binds to the
hand-off's fingerprint. The separate stream needs a different session.
Use when: recording all profiles one independent reviewer session ran.
Avoid: treating the person who records a review as necessarily its reviewer.

**Finding**
Definition: A structured review defect or improvement with a stable ID,
profile, severity, summary, evidence, requested fix and optional location.
Major blocks completion; minor needs a fix or reasoned answer; nit is
optional. An edit can stale its round but never closes its findings. A later
round may resolve one or rule it inapplicable; a person may close one with
a reason.
Use when: tracking actionable review work across rounds.
Avoid: treating a builder's answer as a closure of a major.

**Finding answer and deferral**
Definition: A builder/person response to an open finding. An answer records
reasoning and closes nothing. Deferring a minor or nit atomically files a
discovered task and closes the finding by naming that task. A major cannot
be deferred.
Use when: recording a fix, explaining a decision or preserving later work.
Avoid: reopening approved work solely to fix an optional finding.

**Posted review and delivery receipt**
Definition: A PR comment rendered from a canonical round or finding response,
with its destination, rendered-body digest and comment URL recorded by a
delivery receipt. Failed posting remains pending and can be retried.
Use when: distinguishing canonical review from its delivery to GitHub.
Avoid: treating delivery success as a completion gate or authoring a second
review that can disagree with fid's record.

**Person's decision**
Definition: An attributed decision reserved for `human:*`, with a kind,
subject, reason and binding. Examples include acceptance, takeover, answers,
rework allowances, finding closure, approvals, waivers and epic closure.
Use when: naming a recorded exercise of a person's authority.
Avoid: attributing one to an agent or confusing it with project decision prose.

**Task approval**
Definition: A person's interactive approval bound to the latest hand-off's
change fingerprint. Assured completion requires it to be current, together
with the other required evidence.
Use when: recording a person's informed approval of a change.
Avoid: assuming approval by itself completes or merges the task.

**Waiver (lane waiver)**
Definition: A person's interactive decision lowering the effective lane for
an in-review change, bound to its fingerprint. A current waiver changes all
lane-dependent completion requirements; it edits neither task lane nor
hand-off. An edit makes it stale. It cannot lower a hard floor.
Use when: explaining why completion uses lower-lane requirements.
Avoid: treating it as a permanent policy change or an agent's permission.

**No other-model review**
Definition: No current primary or separate round establishes a known model
family different from every builder's. Unknown agent-builder or reviewer
models cannot establish coverage. Assured approval discloses the fallback.
Use when: explaining same-model review to the approving person.
Avoid: treating this disclosure as a replacement for the separate session.

**Merge judge and person's merge call**
Definition: A fresh independent judge's shadow `MERGE` or `HOLD` round in
stream `judge`, profile `merge`. Its verdict and reasons stay sealed until
the person's first call for that hand-off: approval or an explicit
`fid hold`. Historical merge observations may have recorded a person call. The judge satisfies no required review and never merges.
Use when: comparing judgement without anchoring the person's call.
Avoid: confusing the person's HOLD call with a build hold or requested rework.

**Completion receipt**
Definition: The immutable evidence `fid done` accepted when finishing a task:
its hand-off, merged head tree, merge and CI results, counted reviews,
approval, any required Rollback observation, fingerprint and attribution.
`show` expands the named evidence offline. Every lane needs a merged PR and
green CI on its merge commit.
Use when: explaining what finished work completed with, independent of
today's HEAD or policy.
Avoid: applying a task receipt to an epic's person-recorded close.

**Usage**
Definition: Immutable per-session reported and normalised token counts,
attributed to the task, actor, model and build, fix, review or judge role.
`show` totals them; SQL can query the projection. `token_budget` is parsed
and validated but is not enforced.
Use when: measuring the cost of work from captured tool output.
Avoid: claiming token-budget enforcement or inventing missing counts.

## Machine interface

**Loop contract**
Definition: fid's declared, versioned JSON fields, work kinds, waiting kinds
and process exits that loops may rely on.
Use when: distinguishing a stable loop interface from other command output.
Avoid: parsing human text or treating undeclared fields as guarantees.

**Response Envelope**
Definition: The versioned JSON transport wrapper carrying contract version,
operation and either a result with Event identity or a typed error.
Use when: naming the current machine response format.
Avoid: confusing it with the retired Work Envelope; this wrapper is no
durable work entity.

**Public enum value**
Definition: A value from a declared closed machine-interface set. Consumers
use its exact contract spelling, including workflow states such as
`in_progress` and review verdicts such as `APPROVE`.
Use when: distinguishing a closed set from opaque IDs, paths and digests.
Avoid: guessing valid values from human display labels.

**Operation name and failure code**
Definition: An operation name is the dotted machine identifier of a command,
such as `issue.get`. A failure code names why that request was refused,
with a category, retryability and process exit.
Use when: routing machine responses or deciding whether to retry.
Avoid: deriving machine control flow from command text or a human message.

**Evaluation reason**
Definition: The explanation of an evidence requirement's evaluated state,
such as a missing check or stale approval. An evaluation reason is distinct
from the failure code of a refused command and has no exit status itself.
Use when: explaining a successfully read state or a completion refusal.
Avoid: treating every unsatisfied state returned by a read as a failed read.

## Retired terms

These are historical vocabulary, retired by ADR-0013 and ADR-0014. They are
not current entities or commands. References in the older spec bodies do
not restore them; those bodies carry supersession banners.

| Retired term | Current language or boundary |
|---|---|
| Concern | Review findings and discovered Issues replace it; no Concern record or Issue Concern fields remain. |
| Activation, Kit Activation | Policy snapshot replaces runtime policy authority; no kit/backend activation protocol remains. |
| Envelope, Work Envelope, Envelope Revision | Removed execution contract chain. Work uses a task, hold and hand-off. **Response Envelope** remains the JSON wrapper. |
| Gate, Gate Definition, Gate Definition Registration | Removed registration/execution entities. Named policy checks replace them. The ordinary word “gate” may still describe a completion requirement. |
| Obligation | Removed durable condition entity. Checks and the single completion evaluator enforce the required evidence directly. |
| Attention Item | Removed entity. `status` derives NEEDS YOU items from current facts. |
| `fid ready` | Removed command. Use `fid next` for dependency-aware selection and `fid status` for the board. |
| Authority Grant, Claim, Mutation Claim | Removed authority and lease entities. Actor rules and holds replace them; `next --claim` remains a real flag. |
| Run, Interrupted Run, Execution Attempt, Execution Receipt, Evidence Record | Removed execution chain. Use sessions, recorded check starts/results and linked holds for interruption. “Run” and “attempt” remain ordinary English, including CI runs. |
| Stop, Stop Disposition Event | Removed records. Current commands return typed refusals and waiting state. |
| Deviation, Human Outcome | Removed records. Use a person's decision where authority is required. |
| Review Record, Review Finding | The old kernel schemas are removed. Current records are rounds and findings as defined above. |
| Requirement Reference, Decision Reference | Removed reference entities; project requirements and decision prose remain in git. |
| Recovery Adoption, Dirty Digest, Reconciliation Digest | Removed kernel recovery protocol; fid keeps worktree changes without adopting them as proof. |
| Work Item, fid Role, QA Plan, Validation Contract, Validation Assertion, Triage Entry | Retired V1 product aggregates; use the Issue graph, lanes and epic validations. |
| Developer completion report, V1 handoff, Human Validation Brief | Retired workflow artifacts/projections. The current hand-off and completion receipt are ledger records. |

The V1 delivery procedure and its phase artifacts are archived history,
not the current way to build fid. Use `AGENTS.md` and `RESET.md` for the
working method.

*Last updated: 2026-12-09 (FID-ca0edb: current reset vocabulary)*
