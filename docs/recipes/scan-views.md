# The three views are easy to scan

The orchestrator names a task with at least three acceptance criteria and an open
epic with tasks in different lanes. Do this at 60 columns wide, then at 120.

1. Run `fid show` on the task, then on the epic.
2. Run `fid epic approve <epic> --actor human:mark --reason "Checking the layout"`.
   Read the preview, then press Enter without typing the epic's ID, so nothing is
   approved. A real approval you were about to give works just as well.

Pass if one blank line separates the criteria, the epic's tasks appear once, and in
both task lists the IDs, lanes and statuses line up.

```sh
fid epic validation pass FID-d58078 V1 --actor human:mark --reason "What you looked at and what you saw"
```
