# Your approval covers what you read, and lasts

On a ledger copy, the orchestrator approves an epic, then changes a criterion, a
lane, the order, a brief and a recipe, one at a time, approving again after each.
Once, it makes the change after a task is claimed and before it starts. It also takes
one task whose lane rises at hand-off from start to done, and rebuilds the ledger.

1. For each change, read what `fid status` says. It should name what changed.
2. Read the approval preview once, before approving again.

Pass if every change lapsed the approval and was named, the claimed task couldn't
start, and the finished task and the rebuild lapsed nothing.

```sh
fid epic validation pass FID-8f65bb V2 --actor human:mark --reason "<What you looked at and what you saw>"
```
