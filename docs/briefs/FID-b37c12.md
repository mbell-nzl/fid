# Brief: FID-b37c12, audit fid's human output and propose a house style (Standard)

Mark asked for this on 2026-12-18. He approves this brief with epic
FID-78f082, the CLI polish epic. The task has no RESET row, so commits use
the footer `Refs: RESET FID-b37c12`. fid's loop builds and reviews it. Its
only output is one document, a Routine path; the orchestrator raised it to
Standard so that a reviewer checks the document against this brief. Where
this brief and the repo disagree, park with the question rather than guess.

## Why

Mark: "The CLI output design is inconsistent...some commands use the
coloured, structure whet-inspired style, but others are plain-text and
unformatted. I'd like a task to audit these and then bring all outputs to
have similar and consistent feel. The findings should produce more task(s)
to action the fixup."

This task is the audit. After it merges, the orchestrator puts Mark's open
questions to him, then files the follow-up tasks as a new epic.

## What exists

- `internal/display`, ported from whet's display package (decisions record,
  1.3a): a renderer with colour roles (header, ID, error, warning, success,
  muted, label), symbols (✓ ✗ ⚠ ● ○ ◆ →), rounded borders, a progress bar,
  padding that cuts with `…`, wrapping (`Wrap`, `WrapCommand`) and the
  pager.
- Boxed output: `status`, `show` and `next` (Standard paths) and `review`
  (`internal/reviewwork`, an Assured path).
- Refusal text: `internal/cli/human_failure.go` and its callers.
- `docs/specs/06_DESIGN_PLAN_CLI.md` describes each command's text output.
- Two tasks in this epic change output: FID-194a01 groups the root help,
  and FID-cb1a65 draws status, show and next at the terminal's width. Treat
  both as settled. If either hasn't merged when you start, work from its
  brief in `docs/briefs/`.

## What to write: `docs/audits/cli-output.md`

1. **Inventory.** A table of every command and subcommand fid's help lists
   (the root help and each parent's `--help`). For each: what it prints on
   success (a box, structured lines with colour and symbols, plain lines,
   or nothing), what it prints on refusal, whether it uses the colour roles
   and symbols, whether it wraps at a width, and whether it shows a next
   step. An evidence column names a golden (under `cmd/fid/testdata` or a
   package's `testdata`), a test, or the commands that reproduce the output
   in a temporary project.
2. **A proposed house style,** built from what status, show and next do
   now. It covers:
   - when a command earns a box, and when one line is right (for example,
     the receipt a write prints);
   - headers, IDs, dates and times;
   - colour roles and symbols for success, warning and refusal;
   - how next steps are shown;
   - width: the terminal's width as FID-cb1a65 sets it, 72 columns when
     stdout isn't a terminal;
   - behaviour when stdout isn't a terminal, and under `NO_COLOR`;
   - help text conventions, such as the tone and punctuation of each
     command's one-line description (today some end in a full stop and
     some don't).

   JSON is out of scope: it's the machine contract.
3. **Gaps.** Per command, how its output differs from the house style, with
   a size guess (S, M or L).
4. **Proposed follow-up tasks.** Each one reviewable PR, grouping commands
   that share code, with shared building blocks first. For each: the
   commands, the paths, the lane those paths need under `.fid.toml` (Assured
   paths include `cmd/fid/approve.go`, `cmd/fid/waive.go`,
   `internal/reviewwork/**` and `internal/checkread/**`; read the full list
   there), a size, and the order.
5. **Open questions for Mark,** one per item. Give each its options and a
   recommendation, and say whether the recommendation is the ideal or just
   existing behaviour.

Use tables for the inventory and gaps, and keep the prose short.

## Rules

- Change only `docs/audits/cli-output.md`. No code, golden or spec changes.
- Reproduce output only in temporary projects: a temporary git repository
  with `fid init`, using the binary built from your worktree. Never run a
  fid write command against this repository's ledger.
