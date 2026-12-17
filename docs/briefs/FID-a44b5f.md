# Brief: FID-a44b5f, boxed epic approve preview and human epic validation receipts (Standard)

Part of epic FID-03f1aa, the CLI house style. Mark approves this brief with the
epic. The task has no RESET row, so commits use the footer
`Refs: RESET FID-a44b5f`. fid's loop builds and reviews it. Where this brief and
the repo disagree, park with the question rather than guess.

Read first:

- [the epic's brief](./FID-03f1aa.md): Mark's decisions of 2026-12-18 and the
  rules every task in the epic follows;
- in [`docs/audits/cli-output.md`](../audits/cli-output.md): row **12**
  of "Proposed follow-up PRs", these commands' rows in the inventory and in
  "Gaps by command", and the "Proposed house style" table.

## Scope

- **Commands:** `epic approve`, `epic validation add`, `update`, `remove`, `pass`, `verify`.
- **Paths:** `cmd/fid/epic.go`, `epic_verify.go`, plus their focused tests and goldens.
- **Waits for:** FID-396582 (Shared display helpers for receipts, warnings, refusals, next steps and stream width).

Leave `internal/epicwork/**` gate logic alone. Mark chose boxed decision previews (2026-12-18, option A).
