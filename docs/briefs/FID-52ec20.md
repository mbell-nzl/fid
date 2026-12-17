# Brief: FID-52ec20, readable rows for issue get, issue list, issue ac list and activity list (Standard)

Part of epic FID-03f1aa, the CLI house style. Mark approves this brief with the
epic. The task has no RESET row, so commits use the footer
`Refs: RESET FID-52ec20`. fid's loop builds and reviews it. Where this brief and
the repo disagree, park with the question rather than guess.

Read first:

- [the epic's brief](./FID-03f1aa.md): Mark's decisions of 2026-12-18 and the
  rules every task in the epic follows;
- in [`docs/audits/cli-output.md`](../audits/cli-output.md): row **4**
  of "Proposed follow-up PRs", these commands' rows in the inventory and in
  "Gaps by command", and the "Proposed house style" table.

## Scope

- **Commands:** `issue get`, `issue list`, `issue ac list`, `activity list`.
- **Paths:** `cmd/fid/issue_get_list.go`, `issue_ac.go`, `activity.go`, plus their focused tests and goldens.
- **Waits for:** FID-396582 (Shared display helpers for receipts, warnings, refusals, next steps and stream width).

Aligned rows, not boxes. Don't turn `issue get` into a second `fid show`. Activity times become local per the house style's time rule.
