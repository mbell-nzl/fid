# Epic: issue summaries a person can decide from

Status: Draft, awaiting Mark's approval. He approved an earlier plan of five
tasks on 2026-12-20, before it had validations. This brief replaces it, following
a design session with him on 2026-12-24.

## Goal

When a task waits for Mark, he can tell from a short plain-English summary what
is wrong, why it matters and what would change, and accept or cancel it on that
alone. He can also see the whole title in every list, which lane each of an
epic's tasks is in, and how fresh an issue is.

## Why

Agents file most new tasks, and write their criteria for builders and
reviewers. `fid status` shows a person the title, cut short in a narrow terminal,
and a command that accepts the task. To learn more he has to read the criteria and
work out what they mean for him.

## Design

- **A summary is for deciding.** It is one paragraph of at most 500 characters
  saying what is wrong, why it matters and what would change. Whoever files the
  issue writes it. It is optional, and fid never requires it.
- **The criteria stay binding.** Builders build to them and reviewers check
  against them. A summary explains them and adds no requirement. Anyone who
  changes the criteria updates the summary to match.
- **`fid show` prints it**, under the title. The text output of `fid status`,
  `fid next` and `fid issue list` doesn't. Every JSON issue object carries it.
- **Titles are never cut.** A title too long for its row wraps at words onto the
  next line, aligned under where it started.
- **Edited means the text changed.** `fid show` gives the date an issue was
  created and the date its text last changed. The stored `updated_at` can't
  serve: it moves with every status change, and doesn't move when a criterion is
  added.

## Slices, in order

The tasks run in sequence. Each is one PR, and each task links to this brief.

### 1. FID-96779d: issues carry an optional summary

Lane: Assured (`migrations/`, `internal/journal/`). Likely paths also include
`internal/issues/`, `internal/show/`, `internal/export/` and `cmd/fid/`.

Its filed criteria stand. This brief settles what they leave open:

1. `fid issue create` and `fid issue update` take `--summary`. It is trimmed and
   checked as a title is, so an empty summary, or one with a line break or other
   control character inside it, is refused. The limit is 500 Unicode code points
   after trimming, not bytes. A refusal names the rule and records nothing. Tests
   cover 500 and 501 multibyte characters.
2. `fid issue update --clear-summary` removes a summary, as `--clear-spec-md`
   does for a brief link. It can't be combined with `--summary`.
3. The migration and projection versions both go up, as for earlier migrations. A
   test shows that the new fid's first read upgrades a ledger from before the
   change and keeps every record, and that an event without a summary is written
   exactly as before. Another shows that a fid that doesn't know the column refuses
   a journal holding a summary, and that the new fid still reads all of it after.

### 2. FID-792e57: `fid finding defer` can give the deferred task a summary

Lane: Assured (`internal/journal/finding_response.go`, `internal/reviewrecord/`,
`internal/reviewwork/`). Likely paths also include `cmd/fid/finding_response.go`.
Blocked by FID-96779d. Its filed criteria stand, with the rules above.

Replay rebuilds each deferral and compares it with what was recorded. So with no
summary, both the stored response and the new task's row leave the field out
instead of holding a null. A test replays a deferral recorded before this change.

### 3. FID-e9a683: the loop gives the tasks it files a summary

Lane: Assured, raised from Standard because it changes `loops/loop.py` and
`loops/prompts/`. Likely paths also include `loops/README.md`, the loop self-test
and `AGENTS.md`. Blocked by FID-96779d and FID-792e57. Its filed criteria stand,
and this brief settles:

1. In a `## Left over` bullet, the summary is the paragraph under the title line
   that starts `Summary:`. It ends at a blank line or the end of the item. The loop
   joins its lines with spaces and files the text after `Summary:`. An item without
   that paragraph, or with one fid would refuse, is filed without a summary, and
   the loop says so. The same goes for a deferral in `LOOP_ANSWERS` whose summary is
   missing, isn't text or would be refused: the loop checks it before calling fid.
   What the loop does with a bad title or an item it can't file is unchanged.
2. `loops/prompts/builder.md` asks for the three parts: what is wrong, why it
   matters and what would change, in words that need no knowledge of the code.
3. `AGENTS.md` says that any agent filing a task gives it a summary in that form,
   and updates it when the criteria change.
4. The self-test covers a filing interrupted after each step and then retried, a
   batch of deferrals with a good summary, none and an unusable one that is
   interrupted and retried, and the 500 character limit with multibyte text.

### 4. FID-97ed80: show each task's lane in an epic's task list

Lane: Standard. Likely paths: `internal/show/`, `internal/issues/view.go` and
`internal/status/`. Its filed criteria stand, so titles still shorten here; slice 5
then makes them wrap. A finished task's waiver is read from its completion record,
as `fid status` does under MERGED. A cancelled task shows its recorded lane.

### 5. FID-4500b0: never cut an issue's title

Replaces FID-38be13, which would have shown summaries in `fid status`.
Lane: Standard. Likely paths: `internal/display/`, `internal/status/`,
`internal/show/`, `internal/next/` and `cmd/fid/issue_get_list.go`. Blocked by
FID-97ed80, whose rows it changes from shortening to wrapping.

1. `fid status`, `fid issue list`, `fid next` with and without `--explain`, and
   the epic and task rows in `fid show` print every issue's whole title at any
   width from 53 columns up. A title too long for its row wraps at words, with
   each continuation line aligned under the title's first character. A single word
   too long for the column breaks across lines, but never inside an escape, which
   may run past the column when nothing else fits.
2. The status, count or blocker at the right of a row keeps today's rule: it shares
   the title's first line, or takes its own line beneath the title when sharing
   would leave the title fewer than ten columns.
3. JSON output is unchanged. `docs/specs/06_DESIGN_PLAN_CLI.md` gives the wrapping
   rule in place of the title ellipsis rules. Golden tests at 53, 72 and 120
   columns cover a short title, a wrapped one, an overlong word, a control
   character, and a nested row with a lane and a long blocker. One with Chinese
   text and emoji shows that nothing is lost; aligning wide characters stays with
   FID-e48398.

### 6. FID-df80cb: show when an issue was created and last edited

Lane: Standard. Likely paths: `internal/show/` and `internal/activity/`.
Blocked by FID-96779d.

1. `fid show` on any issue has a `Dates` row:
   `created 2026-12-21 · edited 2026-12-24`, in local time. The edited part
   appears only when its date differs from the created date. An old record with no
   creation time shows `created unknown`.
2. Edited is the latest time someone changed the issue's title, summary, lane or
   brief link with `fid issue update`, or added a criterion. Status, priority,
   links, moves between epics, holds, checks, reviews and approvals don't count,
   and neither does a lane that fid raises at hand-off. Nor do changes inside the
   brief file, which fid doesn't record, or to an epic's validations, which its
   database doesn't date.
3. The issue object that `fid show --json` and `fid issue get --json` share gains
   `edited_at`, the exact time, or null when fid has no record of a later edit.
   Older history without the detail to tell counts as no record. Existing fields
   are unchanged. `docs/specs/06_DESIGN_PLAN_CLI.md` describes the row and the
   field. Tests cover an issue never edited, one whose status changed after its
   last edit, a criterion added later, a priority change alone, a lane raised at
   hand-off, an edit on another local date, and the same dates after a rebuild and
   a restore.

## Rollout

The loop runs the fid installed on Mark's machine, and an older fid can't read a
ledger that holds a summary. So the orchestrator does three things. Each waits until
every task the loop has started is done, with none in review or rework, and then
stops the loop:

1. **After FID-792e57 merges, before FID-e9a683 starts:** save the copy of the ledger
   that V3 starts from. Then install a fid built from `main`, after the usual replay
   on a copy.
2. **After FID-e9a683 merges:** restart every loop, so script and prompts change
   together, and confirm each uses the installed fid before it takes new work.
3. **After the last task merges:** install again, before the validations.

Once a summary has been written, going back to the older fid isn't an option, and
neither is restoring the saved copy, which would lose everything recorded since. If
the new fid fails, keep the journal as it is and install a corrected fid that can
read it.

## How we'll know it worked

Mark records each pass after the last task merges and the new fid is installed.
The epic stays open meanwhile, and other epics' work supplies V2's tasks. Each has
its own short recipe, because `fid show` prints a validation's whole recipe on its
epic. An unmet starting condition is blocked, not a pass.

| | Promise | How it's checked | Pass |
| --- | --- | --- | --- |
| V1 | A summary is enough to decide from. | [summary-decisions.md](../recipes/summary-decisions.md): Mark decides on ten tasks from their summaries, then reads their criteria. | No criterion changes a decision, and no summary left out something he needed. |
| V2 | The loop writes summaries that good by itself. | [loop-summaries.md](../recipes/loop-summaries.md): Mark does the same with the first three tasks the loop files after the last install. Then a fresh Astra session checks each for accuracy. | He could decide on each from its summary, no criterion changed a decision, and none misled him. |
| V3 | No record is lost or changed. | [summary-upgrade.md](../recipes/summary-upgrade.md): the orchestrator upgrades, backs up and restores isolated copies of the ledger. | Every earlier record is the same, and every summary survives. |
| V4 | Titles and dates are easy to read, and right. | [titles-and-dates.md](../recipes/titles-and-dates.md): Mark looks at one long-titled task in `fid status` and `fid show`, at 60 and 120 columns, and at a task whose dates are known. | The title is whole and easy to read each time, no summary appears in `fid status`, and both dates are right. |

## Out of scope

- Summaries in `fid status`, `fid next` or `fid issue list`.
- Requiring a summary, or refusing work without one.
- Making an approval or acceptance stale when a task's text changes. That is
  FID-64c269's job.
- Editing or removing criteria (FID-3ebd97).
- Writing summaries for every open task. The orchestrator adds them to tasks as
  they come up for a decision.
