# Brief: FID-8cd307, record the human-output house style in the CLI spec (Standard)

Part of epic FID-03f1aa, the CLI house style. Mark approves this brief with the
epic. The task has no RESET row, so commits use the footer
`Refs: RESET FID-8cd307`. fid's loop builds and reviews it. Where this brief and
the repo disagree, park with the question rather than guess.

Read first:

- [the epic's brief](./FID-03f1aa.md): Mark's decisions of 2026-12-18 and the
  rules every task in the epic follows;
- in [`docs/audits/cli-output.md`](../audits/cli-output.md): row **1**
  of "Proposed follow-up PRs", these commands' rows in the inventory and in
  "Gaps by command", and the "Proposed house style" table.

## Scope

- **Commands:** all (documentation only).
- **Paths:** `docs/specs/06_DESIGN_PLAN_CLI.md`, plus their focused tests and goldens.
- **Waits for:** nothing.

Write the house style as Mark decided it (the epic brief's decisions) from the audit's "Proposed house style" table. Per-command sections stay as they are: each later task updates its own commands' sections. The paths are Routine; the orchestrator raised the task to Standard so that a reviewer checks the text against Mark's decisions.
