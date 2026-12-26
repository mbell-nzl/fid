# The first real pre-approved epic

This needs the first epic you pre-approve for real, finished one way or another: accepted
or refused. If there isn't one within a month of the install, this is blocked, not
passed.

The orchestrator lists every decision you made on that epic, with its time, and every
merge to `main` while it was running. It also gives the hours the epic spent building and
the hours it spent waiting for you.

1. Read the list. You should find one plan approval and your answer on the result. Any
   other stop should be one that ADR-0016 names.
2. Check that none of the epic's work was on `main` before you accepted.
3. Say whether the page told you enough to decide. Note anything you had to look for
   elsewhere.

Pass if steps 1 and 2 hold and the page was enough. If it wasn't, keep this open and say
what was missing.

```sh
fid epic validation pass FID-2ce33f V3 --actor human:mark --reason '<what you saw>'
```
