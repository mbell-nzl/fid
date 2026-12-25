# A decision in your name is yours

The orchestrator lists every decision fid has recorded as yours since the install,
with its date, subject and reason, and every answer given by the orchestrator. There
must be at least one answer from each of you.

1. Read your list. You should recognise each decision, and the reason as your own.
2. On a ledger copy, the orchestrator tries a pass from a script with a good reason,
   then one from a terminal with `<what you saw>` left in the reason. Read both
   refusals.
3. On the same copy, it adds a criterion to a task you had accepted. Read what
   `fid status` says about it.

Pass if you recognise every decision, each answer is under the right name, the first
refusal says a terminal is needed, the second names the placeholder, neither
recorded a pass, and the changed task asks to be accepted again.

```sh
fid epic validation pass FID-fe5f87 V1 --actor human:mark --reason "<What you looked at and what you saw>"
```
