# Brief: FID-82c3ab, check and done output in the house style (Standard)

Part of epic FID-03f1aa, the CLI house style. Mark approves this brief with the
epic. The task has no RESET row, so commits use the footer
`Refs: RESET FID-82c3ab`. fid's loop builds and reviews it. Where this brief and
the repo disagree, park with the question rather than guess.

Read first:

- [the epic's brief](./FID-03f1aa.md): Mark's decisions of 2026-12-18 and the
  rules every task in the epic follows;
- in [`docs/audits/cli-output.md`](../audits/cli-output.md): row **7c**
  of "Proposed follow-up PRs", these commands' rows in the inventory and in
  "Gaps by command", and the "Proposed house style" table.

## Scope

- **Commands:** `check`, `done` (single task, epic close and reconciliation).
- **Paths:** `cmd/fid/check.go`, `done.go`, plus their focused tests and goldens.
- **Waits for:** FID-396582 (Shared display helpers for receipts, warnings, refusals, next steps and stream width), FID-31113a (Refusals and journal-change warnings in the house style).

Waits for the refusals task, which also edits both files. Leave `internal/checkrun/**`, `checkrecord/**`, `checkread/**` (Assured), `donework/**` and `doneeval/**` alone. Child output stays escaped and streams as today.
