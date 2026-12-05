# Brief: FID-db5e83, detect changed journal files the projection has applied (Assured)

Approved under ADR-0015 (Mark, 2026-12-05). fid task FID-db5e83, the second
of four in epic FID-263edb (fast reads), after FID-4367c9. It has no RESET
row, so commits use the footer `Refs: RESET FID-db5e83`. Assured: it
changes `internal/journal/**` and adds a migration. fid's loop builds and
reviews it. Where this brief and the repo disagree, park with the question
instead of guessing.

## Why

ADR-0015 moves fid's reads to git's model. The epic's last task
(FID-627185) stops reading the whole journal on every command. Before that
can happen, fid needs a cheap way to notice when journal bytes it has
already applied change underneath it. This task adds that. Until FID-627185
the full scan stays, so no step guards less than today.

Today's check catches less than it costs. Freshness compares only the
checkpoint line's Event ID and hash (`readProjectionFreshness` in
`internal/journal/projection.go`). So a well-formed edit to any earlier
event, or to any line of an earlier day's file, goes unnoticed, and SQLite
keeps the old value. This task makes such an edit trigger a rebuild.

Read first:
- ADR-0015, decision 2;
- `internal/journal/projection.go`, `inspect.go` and `replay.go`;
- `internal/db/projection_meta.go`;
- `migrations/0046_baseline.up.sql` (`projection_meta`);
- the decisions record's replay entries.

## Approved design

- **What the projection records.** For each journal file it has applied, it
  keeps the file name, size and modification time (nanoseconds), how many
  bytes it applied, a SHA-256 digest of those bytes, and when it recorded
  them.
  - For a file it has applied completely, those bytes are the whole file.
    For the checkpoint file, they're the bytes up to the checkpoint offset.
  - It updates the records in the same transaction that advances the
    checkpoint: on rebuild, catch-up and every append it projects.
  - Use a new projection table (a migration). `projection_meta` keeps its
    shape.
- **What every command checks.** This sits beside today's freshness check,
  which stays until FID-627185.
  - fid stats each recorded file. When the size and modification time
    match, and the modification time is earlier than when the record was
    made (by more than the filesystem's timestamp granularity, to cover
    git's "racy" case), fid trusts the file without reading it.
  - Otherwise it re-hashes the file's applied bytes. If the digest matches,
    it refreshes the stat record. If it differs, or the file is missing or
    shorter than its applied bytes, history changed under the projection:
    fid rebuilds from the journal with full validation, as a checkpoint
    mismatch does today. It also emits a warning naming the file, on
    stderr in text mode and in `warnings[]` in JSON.
  - A checkpoint file that only grew is the ordinary append case. Re-hash
    its applied prefix, then catch up as today.
- **New admission rules.** The projection also records which fid build last
  fully validated the journal: the binary's VCS revision and its modified
  flag. A fid that differs, or that has no VCS information, validates the
  whole journal once, without re-projecting when nothing else changed, and
  records itself. Then a fid upgrade that tightens the admission rules
  re-checks history once.
- **The check for the epic's validation.** Add `[checks.journal-edits]` to
  `.fid.toml`, in no lane, running `make check-journal-edits`. That runs the
  named tests through `$(NAMED_TEST)`, as `check-concurrency` does. The
  orchestrator adds epic validation V2 ("A well-formed edit to an applied
  event makes the next command rebuild the projection, and a malformed one
  makes it refuse") after merge.
- **Out of scope:**
  - freshness from the checkpoint (FID-627185);
  - the full validation in `fid maintenance check` (FID-f402cc);
  - performance targets, which FID-627185 owns.

## Required work and evidence

1. TDD, failing tests first. On temporary ledgers:
   - A same-length, well-formed edit to an applied event, in an earlier
     day's file and in the checkpoint file, makes the next command rebuild,
     warn, and show the edited value.
   - A malformed edit makes the next command refuse, as replay does now.
   - A `touch` with no content change re-hashes but doesn't rebuild.
   - A deleted or truncated file rebuilds.
   - Ordinary appends from another worktree catch up without a rebuild.
   - The racy case: an edit within the timestamp granularity after the
     record is still caught.
   - A different fid build validates once and records itself.
   - Rebuild, replay, export and import derive the same records.
2. A mutation sweep, as for Assured work: one temporary mutation per rule
   (stat comparison, racy window, digest comparison, missing file, grown
   checkpoint file, build record), each caught by a test. Put the table in
   the report.
3. Specs: the journal and replay sections of the TRD on the new records and
   the warning, and the CLI spec on the warning.

## Real-ledger boundary

Every fid worktree shares Mark's live ledger under the git common directory.
Never run the installed fid, a freshly built fid or the loop with real fid in
fid's checkout, except the fid commands your prompt allows. Tests use
temporary repositories. A manual probe builds fid to a temporary path and
uses a temporary repository and a temporary `XDG_CONFIG_HOME`. Never run the
real gh, codex or claude in tests or probes, and push nowhere.

## Checks and completion report

Use targeted tests while working, and run the required checks once through
`fid check` after your last commit, as your prompt describes. If your
prompt doesn't describe that yet (FID-fa6a62 not merged), run each once,
one at a time, after the last change: `make fmt-check`, `make lint`,
`make test`, `make build`, and
`go test -count=1 -tags integration ./cmd/fid/integration/...`. A command
that didn't finish didn't pass.

The report (at `LOOP_REPORT`) covers what changed and why, the Assured lane,
failing-first evidence, the mutation table, each check with its last output
line, decisions and deviations, a `## Rollback` section, and anything left
over. Commit with Conventional Commits and the footer above, without a
co-author line, and leave the worktree clean.
