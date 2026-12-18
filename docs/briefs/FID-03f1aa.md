# Brief: FID-03f1aa, the CLI house style (shared by its tasks)

Mark asked on 2026-12-18 for every command's human output to have a similar,
consistent feel. Task FID-b37c12 audited it: read
[`docs/audits/cli-output.md`](../audits/cli-output.md), which inventories
every command, proposes a house style, lists the gaps and splits the work
into the PRs this epic files. Each task has its own brief, which names its
row in the audit's "Proposed follow-up PRs" table; this file holds what all
of them share. Mark approves these briefs with epic FID-03f1aa.

## Mark's decisions, 2026-12-18

The audit's ten questions, answered:

1. **Boxes (option A).** Anything with several sections is boxed: `status`,
   `show`, `next`, `review list`, and the decision previews of `approve`,
   `waive` and `epic approve`. Simple lists are aligned rows without a
   frame. Write receipts stay one line.
2. **Refusals.** `✗ error: <summary>`, then an indented
   `reason: <code>; <evidence>`, then an indented `→ <action>` when one is
   known, in the error role on a terminal. Codes, budgets, streams and exit
   statuses stay. The silent missing-argument failures of `sql` and
   `journal inspect` become visible, keeping their exit status.
3. **Width and colour of stderr.** Each destination uses its own terminal:
   stderr's width and colour come from stderr, with FID-cb1a65's floor, 72
   columns when it isn't a terminal, and no colour under a non-empty
   `NO_COLOR`.
4. **Paging.** Long reads page on a terminal, including lists and
   `review list`. Confirmation previews never page, so the typed-ID prompt
   stays visible.
5. **Help.** One-line command and flag descriptions are imperative, in
   sentence case and end without a full stop. Long help uses full
   sentences.
6. **Diagnostics.** `sql` and `journal inspect` keep their raw JSON for this
   series; only their refusals change. Completion scripts, input templates
   (`--example`) and `--version` keep their form.
7. **Empty lists.** An empty successful list prints one muted `○` line
   naming what's empty, such as `○ No labels`, with an action only when one
   is useful.
8. **Label names.** Label names use the semantic label role; a label's
   stored colour stays data.
9. **Receipts.** `✓ <Verb> <ID> · <useful result>` in the success role: the
   verb, the ID and what the caller needs, such as a validation's ID and
   claim, a new task's ID, a review's verdict or a hand-off's PR. Changed
   fields and exact recorded values stay as detail lines. No routine
   "next" commands.
10. **Cancelled confirmations.** A declined prompt prints a muted
    `○ … cancelled; nothing recorded` on stderr, exits 0 and records
    nothing.

## Rules for every task

- Change only the task's paths (its brief lists them). If the change needs
  another path, especially an Assured one, park with the question before
  building.
- JSON, exit codes, output streams, gate results and the evidence each
  command shows don't change. Existing behaviour tests stay and pass; add
  human goldens or tests alongside them, not instead of them.
- An existing assertion that checks only the old presentation (wording,
  case, symbols, framing, an empty line or whether a command pages) of
  output this task restyles is updated to the house style, without parking
  to ask. Keep what the test is for and every behavioural assertion in it;
  where a test parsed the old text to find a value, parse the new text
  rather than dropping the check. List each test whose assertions changed,
  and why, in the PR. (Clarified 2026-12-18 after FID-52ec20 and FID-039ee9
  both parked on this.)
- Escape controls before layout and colour, as today.
- Use the shared helpers from the "Shared display helpers" task. Don't
  build a second set.
- Wide Unicode characters belong to FID-e48398: no new width dependency.
- Update the command's own section of `docs/specs/06_DESIGN_PLAN_CLI.md`
  when its text output changes.
