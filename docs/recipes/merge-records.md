# Merge records are right

The orchestrator lists every merge since the install as fid records it, beside
GitHub's record and the loop's log. On a ledger copy it also rehearses a refused
attempt followed by a merge by hand, an attempt whose reply was lost, and red CI
after each. If no live merge was automatic, it rehearses one.

1. Compare the live list. Each should say automatic, manual or unclear correctly.
2. Read the rehearsed records.

Pass if every live record is right, the refused attempt says manual, the lost reply
says unclear, a rehearsed automatic merge says automatic, and red CI stopped
automatic merges only after the unclear one.

```sh
fid epic validation pass FID-8f65bb V4 --actor human:mark --reason "<What you looked at and what you saw>"
```
