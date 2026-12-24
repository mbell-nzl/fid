# Titles and dates are easy to read, and right

The orchestrator names two tasks, and writes down what you should see for each:

- one with a summary and a title of 50 characters or more, whose row in
  `fid status` ends with `blocked by <task>`;
- one created, last edited and last moved to a new status on three different local
  dates.

If the ledger has no such task, the orchestrator sets one up on a copy.

1. In a terminal 60 columns wide, find the first task in `fid status --all`, then in
   its epic's `fid show`. Then run `fid show` on the task itself. Repeat at 120
   columns.
2. Run `fid show` on the second task and read its `Dates` row.

Pass if the whole title, the lane and the blocker are there and easy to read in
`fid status` and in the epic at both widths, the summary appears only in the task's
own `fid show`, and the created and edited dates are the days written down.

```sh
fid epic validation pass FID-eb0af1 <validation> --actor human:mark --reason "What you looked at and what you saw"
```
