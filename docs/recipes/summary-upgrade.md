# No record is lost or changed

The orchestrator does this and gives you the comparison. It never touches the live
ledger, the real backup or GitHub. Every step runs in a separate clone with:

- its own `XDG_CONFIG_HOME` and `XDG_CACHE_HOME`;
- a new, empty local repository as the backup target, used for the restore too;
- a `gh` that always fails, first on `PATH`, because deferring a finding tries to
  post to the pull request.

1. Start from the copy saved before the first install. With the old fid, save its
   events in order and every issue, criterion, link, hand-off, review, decision and
   completion.
2. Upgrade it with the new fid. Before changing anything, compare every field and
   event saved in step 1. Check the new `edited_at` of ten issues against the history
   in the journal, by hand.
3. Create three issues with summaries. Change the second one's, clear the third's,
   and defer a minor finding with a summary, adding a review to the copy if none is
   open. After each write, check that `fid show --json` gives exactly the text you
   wrote, or null once cleared. `edited_at` must be null for the first issue and the
   deferred task, and match the time of the update for the other two.
4. Save everything again. Rebuild; back up and restore into an empty clone; then
   export and import. After each, compare everything, times included.

Pass if every field and event from step 1 is unchanged in step 2, every summary and
edited time was right, and step 4 shows no difference.

```sh
fid epic validation pass FID-eb0af1 <validation> --actor human:mark --reason "What the comparison showed"
```
