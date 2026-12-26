# A pre-approved run stops when it should

The orchestrator rehearses each failure below on a practice repository, one at a time,
and saves what fid and the loop said. fid's own ledger and `main` aren't touched.

First follow the isolated failure rehearsal setup in the
[epic branch protection runbook](epic-branch-protection.md). Keep the creation,
direct-push refusal and draft CI evidence from FID-463e42 separately. For the injected
unaccounted-commit failure below, temporarily disable the epic ruleset on the
practice repository only, create the unaccounted commit, then restore and audit
the rule before the next rehearsal.

| What goes wrong | What should happen |
| --- | --- |
| You withdraw while a merge is on its way | No new merge, and fid says how that one ended |
| `main` moves after the page was made | Accepting is refused, and a new page is made |
| CI fails on a task | It goes back to its builder |
| CI fails on `main` after landing | Every automatic merge stops until a person clears it |
| GitHub's reply to a merge is lost | fid looks at GitHub, and doesn't merge twice |
| Someone pushes a commit to the epic branch by hand | The run stops and names the commit |
| A pull request is pointed at another branch at the last moment | The run stops and names the merge |
| A task changes a protected path | It isn't merged |
| A criterion is edited in the middle of a run | The run pauses and shows what changed |

1. For each row, read what fid said. Without other help, say what stopped and what would
   clear it.
2. Compare it with the right-hand column.

Pass if all nine did what the table says, and fid's words were enough each time.

```sh
fid epic validation pass FID-2ce33f V2 --actor human:mark --reason '<what you saw>'
```
