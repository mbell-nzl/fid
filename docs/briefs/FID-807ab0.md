# Brief: FID-807ab0, review and finding receipts in the house style (Standard)

Part of epic FID-03f1aa, the CLI house style. Mark approves this brief with the
epic. The task has no RESET row, so commits use the footer
`Refs: RESET FID-807ab0`. fid's loop builds and reviews it. Where this brief and
the repo disagree, park with the question rather than guess.

Read first:

- [the epic's brief](./FID-03f1aa.md): Mark's decisions of 2026-12-18 and the
  rules every task in the epic follows;
- in [`docs/audits/cli-output.md`](../audits/cli-output.md): row **10**
  of "Proposed follow-up PRs", these commands' rows in the inventory and in
  "Gaps by command", and the "Proposed house style" table.

## Scope

- **Commands:** `review record`, `review post`, `finding answer`, `finding close`, `finding defer`.
- **Paths:** `cmd/fid/review.go`, `review_post.go`, `finding.go`, `finding_response.go`, plus their focused tests and goldens.
- **Waits for:** FID-396582 (Shared display helpers for receipts, warnings, refusals, next steps and stream width), FID-941489 (review list at the terminal's width in the house style).

Waits for the review-list task, which also edits `cmd/fid/review.go`. Leave `internal/reviewwork/**`, `reviewrecord/**` and `github/**` alone. Sealed judge calls stay sealed.
