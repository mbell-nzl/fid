# Lanes at a glance

This human validation for epic `FID-26098d` checks whether the status board
and work queue show which upcoming tasks need Mark's approval.

1. In fid's checkout, run `fid status` and `fid next --explain` with the fid
   built from the epic's changes. Look at the served task and the `IN ORDER`
   list. Use a queue with both Assured work and a Routine or Standard task.
2. Say which upcoming tasks need your approval (`[ASSURED]`) and which can
   merge under the loop's delegation once their gates pass (`[routine]` or
   `[standard]`). If you see `[no lane]`, leave it unclassified.
3. Run `fid show <task>` for a few of those tasks, including one that needs
   approval and one that can merge under delegation. Use the current waiver
   in the `Lane` row if one is shown.

Pass if you can make the approval and delegation calls from the two lists
alone, and `fid show` confirms each sampled call. Run `fid show FID-26098d`
to find this human validation's ID, then record the task IDs and what you saw.

```sh
fid epic validation pass FID-26098d "<validation-id>" --actor human:mark --reason "<sampled task IDs and approval or delegation calls>"
```
