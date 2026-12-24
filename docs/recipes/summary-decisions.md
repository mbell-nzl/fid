# A summary is enough to decide from

Start when epic FID-eb0af1's tasks are done and the fid built from them is
installed. The orchestrator adds summaries to the six tasks waiting in FID-8f65bb,
which nobody accepts first, and to four from the Later list that you haven't
discussed lately: FID-98c528, FID-5071d3, FID-51509c and FID-93f235, or the next
oldest for any no longer open.

1. For each, run `fid show <task>` and stop reading after the summary. Write one
   sentence on what would change, and your decision: accept or cancel for the six,
   keep or cancel for the four, or "can't tell".
2. When all ten are written down, read their criteria. Note anything that changes a
   decision, shows your sentence was wrong, or should have been in the summary.

Pass if you decided on all ten, no criterion changed a decision or showed a
sentence was wrong, and no summary left out something you needed.

```sh
fid epic validation pass FID-eb0af1 <validation> --actor human:mark --reason "What you looked at and what you decided"
```
