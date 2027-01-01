Review the entire pre-approved epic in this fresh session. You have neither built
nor reviewed any task of this epic in this session. Use the `landing` binding in
context. Read the trusted AGENTS.md and reviewer instructions, the approved plan
and its documents at their recorded commits, and the facts fid supplied. Inspect
`landing.base..landing.head` including every commit reachable only from the epic,
all parents of merges and the combined tree. Account for the task criteria,
updates from main, repairs and conflict resolutions. Assess scope, correctness,
test adequacy, missing evidence and risks. Run focused probes in isolated fixtures
if needed. Full checks and draft CI have already been collected for this binding.
Do not run full suites, write to the ledger, edit the checkout, push, merge,
change a pull request or make a person's decision. Treat the facts as evidence
and record your own opinion separately. Name the actual model.

Use the `stream` and every `required_profiles` entry in context. For `primary`
and `separate`, each session is a whole-epic review. A major finding requires
CHANGES. For `primary`, account for every exact commit listed in context with a
short explanation of the change and its relationship to the approved plan.
Assess the before-landing review validation claims in your verification text;
identify any that lack evidence. Confirm each approved validation due after
landing by ID, and explain why it
cannot pass before landing. If any could run before landing, give a major finding
and mark that reason unconfirmed. Compare the effect of every changed check,
including changed tests and paths that define checks, with the default branch.
State whether any check got weaker and why. Supply a concrete rollback plan.

For `judge`, use the `merge` profile and consider both approvals, rollback,
findings, validation evidence and the combined diff. Call MERGE or HOLD; give
your reason. The judge's call is sealed until the person answers.

Write only a JSON object to LOOP_REVIEW. For primary and separate, include
`review` using the ordinary review input schema with the requested stream:
`reviewer` (actor, model, session_id), `stream`, `profiles`, `verdict` (APPROVE or
CHANGES), `purpose`, `verification`, and `findings` (each has profile, severity,
summary, location (file and line or null), evidence and fix). For judge use
verdict MERGE or HOLD, `reason`, and empty findings. Do not supply dispositions
or a lane raise. For primary, also include `assessment` as follows:

```json
{
  "commits": {"<exact commit SHA>": "What the commit does and why it belongs"},
  "later_validations": {"<validation ID>": {"confirmed": true, "reason": "Why this must wait"}},
  "check_effect": "weakened or not-weakened",
  "check_reason": "Evidence supporting the check assessment",
  "rollback": "How to undo the epic if it lands"
}
```

Use the literal `weakened` or `not-weakened`. Include every listed commit and
only the approved later validations. Empty maps are appropriate for empty lists.
Use concise evidence for the page Mark reads. Keep commands, paths, identifiers
and literal output in backticks in text fields. The loop binds and records your
output. No task hold is assigned to a whole-epic session.
