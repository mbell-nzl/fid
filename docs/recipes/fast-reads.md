# Fast reads on the live ledger

Epic FID-263edb's human validation: fid answers as quickly as git does on
fid's own ledger (ADR-0015).

## Setup

Install the fid built from the epic's last merge. In fid's checkout, run
`fid status` once, so that any one-off rebuild after the upgrade is out of
the way. No fid command may be running, the loop included.

## Steps

Run each line three times and note the fastest `real` time of each:

```sh
time fid status >/dev/null
time fid show FID-263edb >/dev/null
time fid issue list >/dev/null
```

Output goes to `/dev/null`, so neither the pager nor the terminal counts.

## Pass

Each command's fastest `real` time is under 100 ms. Record it with your
three times as the reason:

```sh
fid epic validation pass FID-263edb V1 --actor human:mark --reason "..."
```

If any is slower, record nothing and tell the orchestrator the three times.
