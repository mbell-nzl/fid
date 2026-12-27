# How fid takes an idea to merge

This is fid's own workflow for work planned in an epic. Yellow boxes mark
Mark's decisions. [AGENTS.md] and [RESET.md] describe the working rules,
[.fid.toml] sets the policy, and the [loop contract] specifies what fid and
the loop enforce.

```mermaid
flowchart TD
  idea([Idea]) --> grill["Grill the idea and settle the design"]
  grill --> plan["Plan tasks, acceptance criteria, lanes and epic validations"]
  plan --> epic{{"MARK · Approve the epic plan"}}
  epic --> build["Build one task in one PR, test first for behaviour changes"]
  build -. Blocked on a decision .-> ask{{"MARK · Answer the parked question"}}
  ask -. Resume .-> build
  build --> check["Run fid check for the planned lane and path floor"]
  check -. Fix failures .-> build
  check --> handoff["Hand off the checked change and its draft PR"]
  handoff --> lane{"Effective lane"}
  lane -->|Routine| routine{"Test-adequacy paths changed?"}
  routine -->|Yes| tests["Test-adequacy review"]
  routine -->|No| reviewed
  lane -->|Standard or Assured| code["Code review plus test adequacy when paths require it"]
  code -->|Assured approved, separate review enabled| separate["Separate review of the same profiles"]
  code -->|Otherwise, approved| reviewed
  tests -->|Approved| reviewed
  separate -->|Approved| reviewed["Required reviews satisfied"]
  tests -. CHANGES .-> build
  code -. CHANGES .-> build
  separate -. CHANGES .-> build
  reviewed --> judge["Merge judge calls MERGE or HOLD"]
  reviewed --> ci["Ready PR runs GitHub CI, including quality"]
  judge -->|Routine or Standard| ready
  ci -->|Routine or Standard| ready{"Ledger permits merge and PR head, CI and base pass?"}
  ready -->|Yes| auto["Loop merges the verified PR head"]
  ready -->|Needs a person| manual{{"MARK · Decide what to do with a blocked merge"}}
  ready -. Default branch update due .-> update["Update from main"]
  update --> check
  update -. Conflict or edit needed .-> build
  manual -. Fix needed .-> build
  ci -->|Assured| report["Orchestrator reads the change and briefs Mark"]
  report -. Sends back .-> build
  report --> assured{{"MARK · Approve and merge Assured work"}}
  auto --> main["Green CI on main, then fid done"]
  manual -->|Manual merge| main
  assured --> main
  main -->|All epic tasks done| validate["Verify named checks and run any human validation recipes"]
  validate --> close{{"MARK · Record any human passes and close the epic"}}
  close --> retro[Retro]
  classDef mark fill:#f7e463,stroke:#151a00,color:#151a00
  class epic,ask,manual,assured,close mark
```

The diagram follows fid's current delegation. Routine and Standard use
automatic merge when the ledger and GitHub conditions are met. With
`auto_merge` off, the orchestrator may merge those lanes under Mark's
delegation and its conditions. Mark still owns Assured merges. A default
branch update can return work for fresh checks and another hand-off. A clean
update can keep the existing review and judge evidence under the contract's
rules. See the [merge rule], [.fid.toml] and [work selection].

## Quality layers

| Layer | Lanes | Stops, sends back or advises | Catches | Misses | Source |
| --- | --- | --- | --- | --- | --- |
| Design, plan and acceptance | All | Design and validation planning guide the work. fid withholds unstarted epic tasks until the plan has a current approval, and applies its task acceptance rules. | Unsettled requirements, gaps in criteria, work no person has accepted where acceptance is required. | A mistaken assumption shared by everyone in planning. | [Working rules], [work selection], [epic approval] |
| Lane floor | All | Raises the required evidence when a changed path calls for a higher lane. | Under-classified changes to the ledger, policy, CI or the loop and its prompts. | A consequential behaviour change on an ordinary path, if the plan also underestimates its risk. | [Working rules], [.fid.toml] |
| Test-first build | All lanes for behaviour changes | The builder watches the regression test fail before fixing the behaviour. This is a working rule. | A bug reproduced by the new test, or a test that already passes without the fix. | Cases the builder never thinks to exercise. | [AGENTS.md] |
| `fid check` and hand-off | All | Stops hand-off without current passing receipts. Format, lint, test and build apply across lanes. Integration runs when the configured input paths change. | Formatting, lint, build and exercised behaviour failures, or receipts for a different tree or check definition. | Missing assertions and unexercised cases. | [.fid.toml], [session commands] |
| Test-adequacy profile | All, on configured paths | A major finding returns the task for rework. Go, loop or CI Python, and test fixture changes can trigger this profile even without a test edit. | Missing regression tests, weak assertions and tests that miss the behaviour in the criterion. | Cases outside the reviewer's reasoning or focused probes. | [.fid.toml], [reviewer brief], [session commands] |
| Code profile | Standard and Assured | A major finding returns the task for rework. One session covers both profiles when both apply. | Incorrect behaviour, scope drift and problematic interactions visible in the change. | Subtle bugs that require conditions the reviewer did not inspect or reproduce. | [Working rules], [reviewer brief], [work selection] |
| Separate review | Assured by default | A required second session can send work back and must approve. fid uses the default setting. | A major problem the first reviewer overlooked. | Blind spots shared by the reviewers, including when they use the same model. | [Assured review setting], [work selection] |
| Merge judge | All | A current `MERGE` is required for automatic merge in Routine and Standard. For Assured the call is advisory and sealed until the first person call. A `HOLD` creates no rework round. | Evidence or risk the judge thinks should stop a merge, after required reviews approve. | Defects the judge shares with earlier readers, and CI results it does not wait for. | [Merge readiness], [shadow judge], [judge brief] |
| GitHub PR CI and merge readiness | PR CI in all lanes. Automatic merges in Routine and Standard. | The loop stops an automatic merge without fid's permission, green checks on the exact PR head and a current default base. fid requires `quality`, which checks that the PR's checks and test shards succeeded. | Regressions exercised in CI, incomplete CI, a moved PR head, a stale base or a ledger hold. | Behaviour outside the checks and interactions only exercised on `main`. | [Merge rule], [.fid.toml], [CI workflow], [merge readiness] |
| Orchestrator's read and Mark's approval | Assured | The orchestrator can send work back. Mark's approval is required, and Mark merges. | Product, policy, usage and risk concerns surfaced in the report or the lines Mark reads. | Defects the report and selected lines leave out. | [Merge rule] |
| Main CI and `fid done` | All | Stops completion until the merge and green CI on that commit are observed and the lane's evidence is present. Red CI after an automatic or unclear merge also pauses automatic merges across the project. | Missing or stale evidence and regressions exercised on the merged tree. | Defects outside the checks, or harm from a change that has already landed. | [Session commands], [merge readiness] |
| Post-merge review (completed trial) | First ten automatic merges in Routine and Standard | The orchestrator reviewed after merge. A serious defect would fail the trial validation and stop the loops. | A missed acceptance criterion, material regression or bypassed merge condition. | Defects beyond the sampled merges or their review evidence. | [Trial review decision] |
| Epic validation and retro | All, across the epic | Missing, failed or stale declared validations block epic closure. The retro informs future work. | An epic outcome that fails even though its individual tasks passed. | Outcomes the plan never validated. | [Working rules], [epic approval], [loop validation], [retro] |

## Mark's check-ins

| Check-in | Required or optional | What Mark decides | What it can realistically catch | Source |
| --- | --- | --- | --- | --- |
| Design and epic approval | Approval required before unstarted epic tasks can be served. Discuss design as needed. | Whether the scope, task criteria, planned lanes and validations are good enough to start. | A wrong goal, a missing acceptance criterion or a validation that cannot show the intended outcome. | [Working rules], [epic approval] |
| Accept additional agent-filed work | Required when the task is subject to acceptance and was not accepted with the plan. | Whether to take on discovered work. | A tangential task or a duplicate that would pull the epic off course. | [Work selection], [epic approval] |
| Answer a parked question | Required to resume work waiting on that answer. | The unresolved product, design or scope choice. The orchestrator can help frame the question. | An expensive guess before it becomes code. | [AGENTS.md], [session commands] |
| Allow more rework, take over or lower gates | Optional interventions. | Whether more attempts are worthwhile, whether to take control or whether a lower lane is justified within the waiver rules. | A repeated failure to resolve a finding, a default-update loop or an inappropriate lane. | [Work selection], [working rules] |
| Assured approval and merge | Required for Assured work. | Whether to accept the reported change and its risk. Mark reads the specific lines the orchestrator points to. | A trust-boundary or product decision requiring human judgement. | [Merge rule] |
| Routine or Standard merge exception | As needed when the delegated route cannot proceed. | Whether to hold, request a fix or merge manually. A normal automatic merge requires no Mark check-in. | A concern flagged by the judge, a failing check or a mismatch in the proposed merge. | [Merge rule], [merge readiness] |
| Clear an automatic-merge stop | A person must clear it before automatic merges can resume. | Whether the cause of red main CI has been understood and it is safe to resume. | A recurring failure that could affect the next merge. | [Merge readiness] |
| Review the automatic merge trial log | Completed with FID-044b2a. | Whether the orchestrator's post-merge review supports a pass. | A serious defect or bypassed merge condition in the changes read after landing. | [Trial review decision] |
| Close the epic | Person closure required. Human or review passes are required where declared. | Whether each declared outcome has current passing evidence. The loop can run named check validations. | A gap between individually completed tasks and the promised overall outcome. | [Epic approval], [loop validation] |

[AGENTS.md]: ../AGENTS.md#how-we-work
[RESET.md]: ../RESET.md#rules
[.fid.toml]: ../.fid.toml
[working rules]: ../RESET.md#rules
[merge rule]: ../RESET.md#rules
[loop contract]: specs/LOOP_CONTRACT.md
[work selection]: specs/LOOP_CONTRACT.md#work-selection
[session commands]: specs/LOOP_CONTRACT.md#session-commands-and-completion
[merge readiness]: specs/LOOP_CONTRACT.md#session-commands-and-completion
[shadow judge]: specs/LOOP_CONTRACT.md#shadow-merge-judge-reset-25b
[loop validation]: specs/LOOP_CONTRACT.md#epic-validation-verification-reset-31a
[epic approval]: specs/06_DESIGN_PLAN_CLI.md#epic-approval-and-validations-reset-31a
[Assured review setting]: reset/2026-10-31-reset-decisions.md#decided-2026-12-20-assured-review-count
[retro]: reset/2026-10-31-reset-decisions.md#decided-2026-12-13-jig-skills-review
[reviewer brief]: ../loops/prompts/reviewer.md
[judge brief]: ../loops/prompts/judge.md
[CI workflow]: ../.github/workflows/ci.yml
[trial review decision]: reset/2026-10-31-reset-decisions.md#decided-2026-12-22-work-rules-and-loop-models
