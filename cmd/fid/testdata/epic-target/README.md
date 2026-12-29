# Rehearsal archives before task targets

Both archives use projection schema 58 and built-in policy rules version 5.
They come from the `fid_epic_rehearsal` build at `8bd888b666e47af2b61528ed348f4f61413c0604`.
The practice epic has an ordinary plan approval and a pre-approval. Its
Routine task starts, changes `code.go`, checks and hands off, raising its
lane to Standard. The original work receipts have no run target.

- `base-empty-check.zip` came from the reviewer's export of
  `TestPreApprovalRehearsalAutomaticLaneRaise` after rebuild.
- `base-named-check.zip` came from the same base test with `probe`, a check
  running `true`, required in each lane before approval. The archive was
  exported after rebuild. The generating machine and boot IDs in the check
  records were replaced with fixture values, and the manifest's journal
  member digest was recomputed.

`TestPreApprovalHistoricalTaskReceipts` imports and rebuilds these histories
in both builds, and requires fresh, targeted evidence for run work. GitHub
was stubbed during the source journeys and no Git objects are in the archives.
