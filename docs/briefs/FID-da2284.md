# Brief: FID-da2284, help wording: one-line descriptions without a full stop (Standard)

Part of epic FID-03f1aa, the CLI house style. Mark approves this brief with the
epic. The task has no RESET row, so commits use the footer
`Refs: RESET FID-da2284`. fid's loop builds and reviews it. Where this brief and
the repo disagree, park with the question rather than guess.

Read first:

- [the epic's brief](./FID-03f1aa.md): Mark's decisions of 2026-12-18 and the
  rules every task in the epic follows;
- in [`docs/audits/cli-output.md`](../audits/cli-output.md): row **13**
  of "Proposed follow-up PRs", these commands' rows in the inventory and in
  "Gaps by command", and the "Proposed house style" table.

## Scope

- **Commands:** every command's help except `approve`, `waive` and `epic` (done in their own tasks).
- **Paths:** `cmd/fid/root.go`, the other Standard command constructors, `input_descriptor_command.go`, `input_descriptors.go`, `review_input.go`; `internal/cli/input_render.go` only if descriptor prose needs it; `docs/specs/06_DESIGN_PLAN_CLI.md`, plus their focused tests and goldens.
- **Waits for:** FID-31113a (Refusals and journal-change warnings in the house style), FID-52ec20 (Readable rows for issue get, issue list, issue ac list and activity list), FID-039ee9 (Issue write receipts in the house style), FID-7685e3 (Label and link output in the house style), FID-0e0971 (Session receipts: start, heartbeat, park, takeover, handoff, usage record), FID-48ffe7 (Person-decision receipts: accept, answer, hold, rework allow), FID-82c3ab (check and done output in the house style), FID-17022e (Recovery receipts: backup, restore, export, artifact verify), FID-c90737 (Setup and projection output: init, rebuild, maintenance), FID-941489 (review list at the terminal's width in the house style), FID-807ab0 (Review and finding receipts in the house style), FID-61a686 (Boxed approve and waive previews and their receipts), FID-a44b5f (Boxed epic approve preview and human epic validation receipts).

Runs last because it touches most command files. Don't touch `approve.go` or `waive.go` (Assured, done in the approve-waive task).
