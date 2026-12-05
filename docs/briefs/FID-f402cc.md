# Brief: FID-f402cc, full journal validation in `fid maintenance check` (Assured)

Approved under ADR-0015 (Mark, 2026-12-05). fid task FID-f402cc, the third
of four in epic FID-263edb (fast reads), after FID-db5e83. It has no RESET
row, so commits use the footer `Refs: RESET FID-f402cc`. Assured: it
reuses replay's checks inside `internal/journal/**`. fid's loop builds and
reviews it. Where this brief and the repo disagree, park with the question
instead of guessing.

## Why

ADR-0015 decision 3 makes `fid maintenance check` fid's explicit verify, as
`git fsck` is for git. Once FID-627185 stops every command from reading the
whole journal, an edit that keeps a file's size and modification time goes
unnoticed until the next full validation. This command is where a person
asks for that validation. Export and backup already validate every line they
write (`internal/export/archive_journal.go`), and rebuild, import and restore
replay everything.

Today `maintenance check` calls `journal.EnsureProjectionFresh` first
(`cmd/fid/maintenance.go`). On a corrupt journal it refuses with
`journal-replay-stopped`, naming only the first bad line, and it never
reaches its checks.

Read first:
- ADR-0015;
- `internal/maintenance/check.go` and `cmd/fid/maintenance.go`;
- `internal/journal/replay.go`, `inspect.go` and `aggregate.go`;
- `internal/export/archive_journal.go`;
- the CLI spec's `maintenance check` section.

## Approved design

- **Validate first, without writing.**
  - `maintenance check` validates every journal Event with replay's rules
    before anything else: the line budget, shape, canonical form, hash,
    admission, repeated Event IDs, dated-ID order and aggregate sequence
    gaps. Share replay's code; don't copy it.
  - The validation writes nothing, neither to the journal nor to the
    projection.
- **Each failure is a finding.**
  - Every failure becomes an `errors` finding with `check: "journal"`,
    `entity_id: "<journal file>:<line>"` and the rule's message.
  - Validation continues past a failing line and treats it as absent. So
    one bad line can produce follow-on findings (a sequence gap after a
    dropped event). Their messages say they follow an earlier failure.
  - Journal findings stop at 100, with a last finding saying validation
    stopped there. The collection never reaches the existing 1,000-finding
    limit from the journal alone.
- **Then the projection checks.**
  - When the journal validates, the command catches the projection up as
    every command does (ADR-0001, amended by ADR-0015). Then it runs today's
    structural checks.
  - When the journal doesn't validate, it skips catch-up and the structural
    checks, and reports the journal findings with `status: fail`. A warning
    finding says the projection checks were skipped.
  - The `{status, errors, warnings, info}` shape and `--warn-as-error`
    stay as they are. The `journal-replay-stopped` refusal no longer comes
    from this command.
- **The check for the epic's validation.** Add `[checks.journal-verify]` to
  `.fid.toml`, in no lane, running `make check-journal-verify` through
  `$(NAMED_TEST)`, as `check-concurrency` does. The orchestrator adds epic
  validation V3 after merge: "fid maintenance check reports every
  invalid journal line, naming its file and line, and changes nothing".
- **Out of scope:**
  - freshness from the checkpoint (FID-627185);
  - any change to export's validation. If you find a rule replay applies
    and export doesn't, list it as left over.

## Required work and evidence

1. TDD, failing tests first. On temporary ledgers:
   - a clean journal passes, with output as today;
   - each rule above, broken on its own line, gives one finding naming the
     file and line;
   - two bad lines in different files give two findings;
   - a dropped event's follow-on finding says so;
   - more than 100 failures stop at 100, with the last finding saying so;
   - an invalid journal leaves the journal bytes and the projection file
     unchanged (compare digests), and skips the structural checks with the
     warning;
   - a same-size edit with its modification time restored, which ordinary
     commands may miss after FID-627185, is found here.
2. A mutation sweep, as for Assured work: one temporary mutation per rule
   and per behaviour above (continue past a failure, the 100 cap, writing
   nothing, the skip), each caught by a test. Put the table in the report.
3. Specs: the CLI spec's `maintenance check` section and the TRD's
   journal-integrity section.

## Real-ledger boundary

Every fid worktree shares Mark's live ledger under the git common directory.
Never run the installed fid, a freshly built fid or the loop with real fid in
fid's checkout, except the fid commands your prompt allows. Tests use
temporary repositories. A manual probe builds fid to a temporary path and
uses a temporary repository and a temporary `XDG_CONFIG_HOME`. Never run the
real gh, codex or claude in tests or probes, and push nowhere.

## Checks and completion report

Use targeted tests while working, and run the required checks once through
`fid check` after your last commit, as your prompt describes.

The report (at `LOOP_REPORT`) covers what changed and why, the Assured lane,
failing-first evidence, the mutation table, each check with its last output
line, decisions and deviations, a `## Rollback` section, and anything left
over. Commit with Conventional Commits and the footer above, without a
co-author line, and leave the worktree clean.
