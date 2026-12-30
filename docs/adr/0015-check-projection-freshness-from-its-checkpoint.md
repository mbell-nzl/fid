---
status: accepted
date: 2026-12-05
---

# Check the projection's freshness from its checkpoint

Every fid command checks that SQLite has caught up with the journal before
it answers. That check now costs time in proportion to what is new since
the projection last caught up, not to the whole history, as git's reads do.
Commands trust the journal bytes the projection has already applied unless
the file holding them has changed. Full validation of the whole journal
happens where history enters or leaves fid, on request, and periodically
for backup.

## Context

ADR-0001 makes the journal canonical and SQLite a projection that the next
command catches up before it answers. To decide whether it must catch up,
every command reads the whole journal from its first line. It parses each
line, re-encodes it canonically, checks it against the admission rules
(since 2026-11-16) and hashes it, to find one line: the checkpoint at the
file and offset `projection_meta` records.

Measured on the live ledger on 2026-12-05 (3,730 events, 9.5 MB):

- the check takes about 1.5 s, and every command runs it at least once;
- reading the journal's bytes takes 0.03 s, and the SQLite query behind
  `fid issue list` 0.02 s;
- `git log` over this repository's 22.5 MB of git data takes 0.08 s;
- `fid issue list` ran the check once per issue and took 172.5 s for 113
  issues.

The cost grows with every event. FID-eb4b38 recorded the same on 2026-11-29
(3,240 events: `fid sql 'select 1'` took 1.7 s).

The full scan guards less than its cost suggests. A malformed line, or one
that breaks the admission rules, makes every command refuse. But freshness
compares only the checkpoint line's Event ID and hash, so a well-formed edit
to any earlier event goes unnoticed and SQLite keeps the old value. A change
at the checkpoint itself makes fid rebuild the projection.

Systems that derive state from an append-only log keep reads cheap in the
same few ways:

- they record how far the derived state has applied the log, and read only
  what follows: Kafka's consumer offsets, event stores' projection
  checkpoints, SQLite's write-ahead log;
- they check data on the way in and run full verification on request:
  `git fsck`, SQLite's `PRAGMA integrity_check`;
- they detect change cheaply, by a file's size and modification time,
  before re-hashing it: git's index.

Mark chose this model on 2026-12-05 over keeping the full check on every
command.

## Decision

1. **Freshness reads from the checkpoint.** The check confirms that the line
   ending at the recorded file and offset still carries the recorded Event
   ID and hash. Then it reads, validates and applies only the lines after
   it. Its cost doesn't grow with the history the projection has applied.
2. **Changed files are detected.** For every journal file the projection has
   applied, it records the file's size, its modification time and a digest
   of the applied bytes. The check compares size and modification time.
   Where either differs, or the modification time is too recent to trust
   (git's "racy" case), fid re-hashes that file. A different digest means
   history changed under the projection, so fid rebuilds it from the
   journal with full validation, as a checkpoint mismatch does today. A fid
   whose admission rules differ from those that last validated the journal
   re-validates it in full.
3. **Full validation happens where history enters or leaves fid, and on
   request.** `fid rebuild`, import and `fid restore` validate every Event
   they apply with replay's rules, and catch-up validates the new lines.
   Export validates every Event it writes.
   Mark amended the backup rule on 2026-12-30 (FID-583918). A backup confirms
   by digest that the already validated Event stream is unchanged and fully
   validates only the new Events against the saved private replay state.
   It validates every Event if the prefix or checkpoint cannot be confirmed,
   if no validation is recorded, if the last full validation is more than
   24 hours old, or if a different fid executable made it. Each backup
   records the kind of validation it ran; archive member and Artifact
   integrity checks still run on every backup. Restore always checks every
   Event. A fault in the incremental validation of new Events can go
   unnoticed for up to a day.
   `fid maintenance check` runs the same full validation and reports each
   failure as a finding. It is fid's explicit verify, like `git fsck`.
4. **One check per command.** A command checks freshness once and reads
   everything after that from the same projection. No command checks per
   item. Writes use the same check and hold the write lock no longer than
   the write needs.

## Consequences

- Every command's fixed cost drops from about 1.5 s to a few file stats and
  one line's hash, and stays there as the journal grows. The fast-reads
  epic's human validation used a 100 ms reference on the warmed live ledger:
  the fastest of three runs each of `fid status`, `fid show <epic>` and
  `fid issue list`, with output redirected to `/dev/null` and other fid
  processes stopped. The measurement avoids terminal output and paging.
- An edit to applied history is caught on the next command when it changes
  its file's size or modification time. A well-formed edit, which goes
  unnoticed today, now triggers a rebuild, and a malformed one makes the
  rebuild refuse.
- An edit that leaves a file's size and modification time unchanged (someone
  resets the timestamp on purpose) goes unnoticed until the next full
  validation: `fid maintenance check`, a rebuild, an export or a backup.
  Git accepts the same gap.
- The projection records per-file state, so the work adds a migration.
- Epic FID-263edb holds the work, in an order where no step guards less than
  today: one check for `fid issue list` (FID-4367c9), changed-file detection
  (FID-db5e83), full validation in `fid maintenance check` (FID-f402cc),
  then freshness from the checkpoint (FID-627185, which supersedes
  FID-eb4b38).

## Superseded and amended records

| Record | Clause | Change |
|---|---|---|
| ADR-0001 | "If projection fails after the journal append, the next invocation catches the DB up from the journal under the same checkout-scoped projection lock before answering." | **Amended.** Catch-up and the freshness check read from the projection's checkpoint and validate only the lines after it. Applied files are trusted unless their size, modification time or digest changed. Full validation runs on rebuild, import, restore, export and `fid maintenance check`. |
