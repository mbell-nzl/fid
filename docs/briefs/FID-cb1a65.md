# Brief: FID-cb1a65, draw status, show and next at the terminal's width (Standard)

Mark asked for this on 2026-12-18. He approves this brief with epic
FID-78f082, the CLI polish epic. The task has no RESET row, so commits use
the footer `Refs: RESET FID-cb1a65`. fid's loop builds and reviews it. Where
this brief and the repo disagree, park with the question rather than guess.

## Why

`fid status`, `fid show` and `fid next` draw a box 72 columns wide. On a
wide terminal most of the screen is empty while titles are cut short: on
2026-12-18 `fid status` showed "Remove the frozen V1 tabl…". Mark: "I think
I'd like to see what it looks like if we just use the user's terminal
width. … The spacing, bulleting, colours and other structured formatting
are still important, but in fid status for example, I think it would be
nicer to use full-width and see more of the issue description." He wants to
see it working; adjustments may follow once he has used it.

## How it works today

- `internal/status/text.go`, `internal/show/text.go` and
  `internal/next/text.go` each set `boxWidth = 72` and `rowWidth =
  boxWidth - 2`. Every border, wrap, cut and flush-right in those packages
  uses them, including helpers such as `internal/status/merged_text.go`.
- `cmd/fid/display_environment.go` holds `displayEnvironment.screen`, which
  returns the terminal's size (read with `TIOCGWINSZ`), or nil when stdout
  isn't a terminal. Tests fix it. Today only the pager (`display.Page`)
  uses it.
- Colour is decided by stdout being a terminal and `NO_COLOR`.
- `docs/specs/06_DESIGN_PLAN_CLI.md` states the 72-column box for status
  (section on `fid status`, "Text output is a rounded box 72 columns
  wide"), the row rules ("Rows run to column 70 …"), show ("`status`'s
  72-column box") and next (the same).

## What to build

- **The width.** When stdout is a terminal W columns wide, the box is W
  columns wide, never narrower than a floor, with no upper cap. When stdout
  isn't a terminal, or its size can't be read, the box stays 72 columns.
- **The floor.** Choose the smallest width at which the spec's existing
  layout rules still hold (for example, a title keeps at least 10 columns
  next to the widest ID and state, or the state takes its own line as the
  spec already allows). It must be 72 or less. State it, and why, in the
  spec and the PR, and test at it. A terminal narrower than the floor gets
  the floor, as one narrower than 72 gets 72 today.
- **Pass the width in.** `cmd/fid` reads the screen and passes one width to
  each renderer. `internal/status`, `internal/show` and `internal/next`
  don't read the terminal themselves. Keep 72 as the named default.
- **The rules hold at any width.** Titles cut with `…`; prose wraps at
  words; paths from structured fields stay whole (FID-14bba5); fid commands
  wrap with the ` \` continuation; right-hand text sits flush right. Only
  the room changes: colour, symbols, spacing, sections and progress bars
  stay as they are.
- **The pager** still counts rows at the terminal's width. Test that a
  wide render that fits the screen doesn't page.
- **Tests and goldens.** Existing text goldens run with no terminal, so
  they must pass unchanged. Add goldens for each of the three commands at a
  wide terminal (for example 140 columns) and at the floor, through the
  test screen, and check that no line runs past the box's edge except a
  word or path longer than the line, which the spec already allows.
- **The spec.** Update `06_DESIGN_PLAN_CLI.md`'s width statements for
  status, show and next to the new rule.

## Leave alone

`fid review`'s box (`internal/reviewwork`, an Assured path) stays 72
columns. The epic's audit task (FID-b37c12) lists it for a follow-up. No
Assured path changes, and JSON output is unchanged.
