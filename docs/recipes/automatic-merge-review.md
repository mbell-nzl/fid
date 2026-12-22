# Review the first ten automatic merges

Human validation `V2` for epic `FID-044b2a`. The orchestrator reviews fid's
first ten automatic merges after they land. Mark reads the ten-line log.

## Review each merge

1. Start with the first automatic merge after `FID-e3a6c9` enabled
   `auto_merge`. Find landed PRs marked `merged automatically` under MERGED
   in `fid status --since 2026-12-22`. Use merge time to put them in order.
   Count only those marked automatic. The loop records merge intent before
   it attempts to merge, and that intent alone does not count.
2. As each PR lands, run `fid show <task>` to read its acceptance criteria.
   Read the merged PR diff against each criterion and inspect the relevant
   checks and review evidence. Use a focused probe if the diff and evidence
   leave a criterion in doubt.
3. Keep a single log in merge order, one line per PR. Record the task ID,
   PR number or link, and result (`pass`, `minor defect`, or `serious
   defect`). For a defect, add a short description or a link to the relevant
   line or evidence. For example, `FID-123abc | PR #123 | pass`.

## If a serious defect turns up

A defect is serious if the merged change materially fails an acceptance
criterion, introduces a material regression such as data loss or a broken
workflow, or lands despite a missing or failed required merge condition
such as an approving review, the judge's MERGE call, or successful required
GitHub checks on the PR head at merge.

One serious defect fails `V2`. Log it, tell Mark and stop the project's loops
immediately. Turn `auto_merge` off for both Routine and Standard in
`.fid.toml` through an Assured PR that Mark approves and merges. Keep the
loops stopped until that change is merged and their local `origin/main`
contains it.

## Record the pass

Once all ten merges have been read and none had a serious defect, give Mark
the ten-line log. Before recording the pass, refresh `origin/main` with
`git fetch origin`. The local `origin/main` must contain the recipe and the
epic's completed work for the pass to count at closure. After reading the
log, Mark records the pass using a reason that identifies it.

```sh
fid epic validation pass FID-044b2a V2 --actor human:mark --reason 'Reviewed the ten automatic merges in <log reference>; no serious defects'
```

Keep the epic open until this validation passes.
