# Brief: FID-039ee9, issue write receipts in the house style (Standard)

Part of epic FID-03f1aa, the CLI house style. Mark approves this brief with the
epic. The task has no RESET row, so commits use the footer
`Refs: RESET FID-039ee9`. fid's loop builds and reviews it. Where this brief and
the repo disagree, park with the question rather than guess.

Read first:

- [the epic's brief](./FID-03f1aa.md): Mark's decisions of 2026-12-18 and the
  rules every task in the epic follows;
- in [`docs/audits/cli-output.md`](../audits/cli-output.md): row **5**
  of "Proposed follow-up PRs", these commands' rows in the inventory and in
  "Gaps by command", and the "Proposed house style" table.

## Scope

- **Commands:** `issue create`, `issue update`, `issue transition`, `issue move`, `issue ac add`, `issue label add`, `issue label remove`.
- **Paths:** `cmd/fid/issue_mutation_response.go`, `issue_helpers.go`, `issue_move.go`, `issue_ac.go`, `issue_label.go`, plus their focused tests and goldens.
- **Waits for:** FID-396582 (Shared display helpers for receipts, warnings, refusals, next steps and stream width), FID-52ec20 (Readable rows for issue get, issue list, issue ac list and activity list).

Keep every changed value `issue update` shows today, and both cancellation variants of `issue transition`.
