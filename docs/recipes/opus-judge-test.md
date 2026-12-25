# You know whether the Opus judge catches bad changes

1. In `docs/reset/2026-10-31-reset-decisions.md`, read the judge's call on three
   changes with known faults and two sound ones, and whether it named each fault.
2. Read the orchestrator's list of what the judge was given for each. None should
   mention the fault, the earlier judge's call or a later fix.

Pass if all five are there, nothing gave an answer away, and the record says what you
decided about any missed fault or false alarm.

```sh
fid epic validation pass FID-8f65bb V5 --actor human:mark --reason "<What you looked at and what you saw>"
```
