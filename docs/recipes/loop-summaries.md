# The loop writes summaries good enough to decide from

This needs the first three tasks the loop files after epic FID-eb0af1's last
install. The orchestrator saves each as it was first filed, including any without a
summary, before anyone changes it. If all three came from builders' `## Left over`
sections, add the first deferred finding, and the other way round.

If the tasks aren't there by 2027-01-15, this is blocked, not passed. The
orchestrator then brings you what there is, and you decide what to do.

1. For each, read the title and summary only. Write one sentence on what would
   change, and your decision: accept, cancel or "can't tell".
2. Read its criterion, leaving out the `Summary:` paragraph. Note anything that
   changes your decision or shows your sentence was wrong.
3. Only then read the accuracy check. A fresh GPT-6.3 Astra session has compared
   each summary with the original item or finding, also without that paragraph, and
   listed anything wrong, missing or misleading.

Pass if every task was filed with a summary, you decided on every one, no criterion
changed a decision or showed a sentence was wrong, no summary left out something you
needed, and Astra found nothing misleading that you agree with.

```sh
fid epic validation pass FID-eb0af1 <validation> --actor human:mark --reason "What you looked at and what you decided"
```
