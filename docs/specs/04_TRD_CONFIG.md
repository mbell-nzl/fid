# RUNTIME LAYOUT AND CONFIGURATION - fid

> **Superseded in part by the reset (2026-12-09).**
> [ADR-0013](../adr/0013-reset-fid-to-a-ledger-with-receipts.md) replaces the
> kit's policy ownership and pre-dogfood reset assumptions below.
> [ADR-0014](../adr/0014-build-the-golden-path-on-a-lean-core.md) removes the
> kernel authority and execution model: the temporary Envelope-authority
> statement in section 2.1 and the Gate registration, activation, credential,
> environment and full-material Obligation rules in sections 2.3, 3, 4 and 6
> no longer govern checks. Dead executor/grace keys remain parsed pending
> separate cleanup. Current ledger layout, `.fid.toml` policy, backup/restore
> and lean-check amendments remain applicable; `RESET.md`, the reset decisions
> and CLI/loop specs govern conflicts. The older kernel body awaits a
> post-trial rewrite.

> **Phase 20 accepted amendment:** the required `config_version = 1` field is
> accepted with the Phase 20 slice pack.

## 1. Ledger Layout

The ledger lives in the git common directory, at
`$(git rev-parse --git-common-dir)/fid/`, so every worktree of a repository
shares one ledger and git never tracks it (ADR-0013; decisions record D4 /
F1). fid finds it from the project root, the worktree's top level, by reading
the worktree's `.git` entry as git does, without running git: a `.git`
directory is the common directory, and a `.git` file names the worktree's git
directory, whose `commondir` file names the common directory.
fid resolves symlinks in the common directory before forming the ledger
path. The ledger directory itself and its members are checked separately.

Discovery normally runs `git rev-parse --show-toplevel --path-format=absolute
--git-common-dir` from the selected directory (git 2.31 or later). It uses
the combined output when it contains exactly two nonempty, newline-terminated
absolute paths without NUL bytes. If the query fails or its output is ambiguous
(for example, a path contains a newline), fid queries `--show-toplevel` and
`--path-format=absolute --git-common-dir` separately, stripping exactly one
trailing newline from each report. Discovery compares Git's reported common
directory with the one read from the worktree's `.git` entry. fid refuses,
before it writes anything, where the two name different ledgers once
symlinks are resolved (usually `GIT_DIR`
or `GIT_COMMON_DIR` naming another repository), and where the common
directory is inside the worktree but not within a `.git` directory, because
git could track the ledger there. A worktree at or below the ledger itself
is also refused, since Git could track ledger files from that worktree.
These refusals are `repository-unavailable` with reason `unsafe-path`
(`06_DESIGN_PLAN_CLI.md` section 1). With Git older than 2.31, the refusal's
detail names the installed and required versions.

```text
<git-common-dir>/fid/
├── journal/
│   └── YYYY-MM-DD.jsonl
├── artifacts/
├── config.toml
├── fid.sqlite
├── backups.jsonl
├── write.lock
└── .gitignore
```

| Path | Purpose |
|---|---|
| `journal/*.jsonl` | Canonical append-only Events |
| `config.toml` | Minimal fid-local project/storage/operator configuration |
| `fid.sqlite` | Derived query projection |
| `backups.jsonl` | Record of backup attempts (section 2.4); not part of the journal |
| `import.marker.json` | Record of the import that made the ledger, by `export import` or `fid restore` (section 2.4); not part of the journal |
| `artifacts/` | Retention-limited content-addressed execution material |
| `write.lock` | Cross-process mutation lock |
| `.gitignore` | Names `fid.sqlite`. Kept for now, though git never looks inside its common directory |

Nothing in the ledger is committed. D4 / F1 makes a backup, not git, its copy
off the machine (`fid backup`, section 2.4).

There is no migration from the earlier layout, which kept the ledger in
`.fid/` at the project root. fid doesn't treat a `.fid/` directory left in a
worktree as a ledger: it's an ordinary path, so its files make the worktree
dirty like any other. Moving it into place by hand keeps it: in the main
worktree, `mv .fid .git/fid`.

`fid init` and `export import` stage a new ledger in
`<git-common-dir>/fid-staging-*`, beside the ledger and so on the same
filesystem, and rename it to `<git-common-dir>/fid/`. Temporary append,
migration, export, and artifact files use unique names inside the owning
directory, are fsynced before atomic replacement where applicable, and are
never treated as durable success state.

## 2. Configuration files

### 2.1. Committed project identity: `.fid.toml`

At the repository root, separate from the ledger:

```toml
[project]
id = "project-0123456789abcdef0123456789abcdef"
```

`fid init` generates `project-` plus 32 lowercase hexadecimal digits from
128 cryptographically random bits, never from a path or hostname. This ID
keys the project's backup folder and is also used in the new ledger's
`config.toml` and `project.initialized` event. A clone with an existing valid
`.fid.toml` keeps that ID and the file's exact bytes. Invalid, unreadable or
non-regular identity files are refused before ledger creation, never
overwritten. A project that already has a ledger still refuses re-init;
there is no automatic migration or rewriting of its identity.

Init publishes a complete identity file without overwriting an existing
one, after staging and checking the ledger and before activating it. A
failure after publication can leave the ID file for the next init to reuse.
The user commits `.fid.toml`; fid does not stage or commit it. Restoring a
fresh clone relies on this committed identity. Init keeps writing only the
ID. When init, backup or restore reads a working-tree identity,
`ReadProjectIdentity` decodes only `[project]` and ignores keys and tables
outside it (Mark, 2026-12-09; `FID-aa486b`). The file must still be valid TOML;
the identity read requires a valid `project.id` and refuses unknown keys or
wrong types within `[project]`. This lets an installed fid read the identity
when a newer fid adds policy keys. The working-tree identity is not policy
authority.

#### Policy in `.fid.toml` (RESET 2.2a)

Policy is read from the blob at the local `origin/<default branch>` commit,
never from the working tree, index or a local branch. fid never fetches it;
the caller's last fetch sets its freshness. Missing policy uses built-in
defaults. Invalid or unreadable policy on origin is refused with
`policy-unavailable` (precondition, exit 4), naming its ref, commit and
problem, with no fallback. Status keeps showing the board with a warning.
Unknown keys and wrong types anywhere in the policy file are refused, and
there is no schema-version key. A present `[project]` table requires a valid
ID; policy-only files may omit the table. The parser is BurntSushi/toml v1.6.0
with `MetaData.Undecoded()` for strict keys.

Re-pin the installed fid as soon as a change adding a `.fid.toml` key
merges. Until then, an older fid still reads the working-tree identity for
init, backup and restore, but refuses the newer default-branch policy with
`policy-unavailable`.

The default-branch and unset-key rules below are Mark's decisions of
14 November 2026 (P1: A, P2: C, P3: B; decisions record F3).
`refs/remotes/origin/HEAD` names the default. An origin with no known
default refuses writing commands needing policy with `policy-unavailable`
and points at `git remote set-head origin <branch>`. No origin uses built-in defaults.

```toml
[actors]
orchestrators = ["agent:orchestrator"]

[merge]
required_github_checks = ["quality"]

[checks.test]
run = ["go", "test", "./..."]
timeout = "15m"
defined_by = ["Makefile", ".github/scripts/**"]
when_changed = ["**/*.go"]
artifacts = ["coverage.out"]

[lanes.routine]
paths = ["docs/**", "**/*.md"]
checks = []
auto_merge = false

[lanes.standard]
checks = ["test"]
rework_cap = 3

[lanes.assured]
paths = ["migrations/**", "go.mod", "go.sum"]
checks = ["test"]
token_budget = 2_000_000
separate_review = true

[review]
test_adequacy = ["**/*_test.go", "**/testdata/**"]
```

| Table/key | Meaning and validation |
|---|---|
| `actors.orchestrators` | Optional list of well-formed `agent:` actors; default `[]`. Grants the limited `issue move` and `answer` authority described in the CLI spec. Other person decisions remain person-only. Canonically sorted and deduplicated in effective policy and snapshots; changing membership changes the digest. Read only from `origin/<default>` |
| `merge.max_behind_updates` | Positive signed 64-bit integer; default `3`. Bounds consecutive completed clean default-behind updates per task. Read only from `origin/<default>` and recorded in effective policy; `3` and unset have the same digest. Historical snapshots omit the field and retain the default. Person rework allowances add more updates. Leave unset in fid's own policy until the installed fid is re-pinned after this schema change merges |
| `epic.protected_paths` | Optional repository glob list for pre-approved epic runs, read from `origin/<default>`. Pre-approval requires the list to match `.fid.toml` itself. Sorted and deduplicated in effective policy; absent and empty preserve the historical policy digest. The final activation task supplies the complete list of protected paths. |
| `merge.required_github_checks` | Project-level list of exact, case-sensitive GitHub check names, independent of local `checks`. Default `[]`; empty or unset prevents automatic merges. Names must be nonblank and contain no control characters; spaces and punctuation are allowed. Sorted and deduplicated in effective policy and snapshots; membership changes the digest. Read only from `origin/<default>` |
| `checks.<name>.run` | Required non-empty string argv list with a non-empty executable; no shell |
| `checks.<name>.timeout` | Required positive Go-duration string, e.g. `"15m"` |
| `checks.<name>.defined_by` | Optional glob list; changes to any check-defining path require Assured |
| `checks.<name>.artifacts` | Optional plain worktree-relative file paths, not globs; retained after successful and unsuccessful execution, at most 50 MiB each. Files over the cap, missing files and unsafe files are recorded as refused and prevent qualification |
| `checks.<name>.when_changed` | Optional glob list restricting when the check is required |
| `lanes.<lane>.paths` | Optional glob list for `routine` and `assured`; refused even when empty under `standard` |
| `lanes.<lane>.checks` | Defined check names; missing means not set up, explicit `[]` means no checks required |
| `lanes.<lane>.rework_cap` | Non-negative integer; default 3. Counts CHANGES review rounds and recorded CI-failure returns across hand-offs |
| `lanes.<lane>.token_budget` | Non-negative integer token count, default 0. Parsed and validated but not enforced |
| `lanes.<lane>.auto_merge` | Boolean, default false; the key is refused even when false under `assured` |
| `lanes.assured.separate_review` | Boolean, default true; refused under every other lane, even when true. False removes only the separate review requirement; the primary review, person's approval and `## Rollback` section remain required |
| `review.test_adequacy` | Glob list requiring a test-adequacy review in every lane; missing means not set up, explicit `[]` means none needed |

Only `routine`, `standard` and `assured` are lanes. Unset lane paths are
empty. Unset checks leave each lane not set up; missing
`[review] test_adequacy` likewise means test paths are not set up. The
effective policy records `checks_set` per lane and `test_adequacy_set`
alongside the path list, so its digest, snapshots, replay and
export/import distinguish a missing key from an explicit empty list. Other
paths are Standard; the highest floor among changed paths applies. `.fid.toml`
and `.github/workflows/**` are always Assured, built into fid, and cannot
be configured away or waived. Every `defined_by` path also needs Assured.
RESET 2.2b computes both the floor and the hard floor. A path matching an
Assured rule takes precedence over Routine; an unsupported path is Assured.
No changed paths means no floor, so the planned lane stands. Only the two
built-in patterns set an unwaivable hard floor; `defined_by` and configured
Assured paths can be waived by a person with `fid waive`.

For fid itself, FID-b9208d extends the Assured path list in `.fid.toml` to
cover the rules agents work under and the code that records or checks a
person's decisions. This includes `AGENTS.md`, `CLAUDE.md`, `RESET.md`,
`.agents/skills/**`, `.codex/**`, `.claude/**` and
`docs/specs/LOOP_CONTRACT.md`. It also covers `internal/next/**`,
`internal/epicplan/**`, `internal/epicwork/**`, `cmd/fid/epic*.go`,
`internal/holdwork/**`, `internal/workrecord/**`, `internal/epicrecord/**`,
`internal/completionrecord/**`, `internal/mergehold/**`, `internal/questions/**`,
`internal/decisionview/**`, `internal/policysnapshot/**`,
`internal/config/policy_config.go` and the four files `lane.go`, `transition.go`,
`work.go` and `move.go` in `internal/issues/`. These configured floors take
effect once the policy change is merged and fetched. `docs/briefs/**` and
`docs/recipes/**` retain their Routine floor. Ordinary Go paths in the
reservation, repository and display packages and other command adapters
retain their existing floor as listed in `.fid.toml`. FID-0bb80c adds the
installation record and build access rules in `internal/config/accept_build*.go`,
`internal/config/accepted_build*.go` and `internal/config/ledger_access*.go` to
the Assured list.

fid's RESET validations define eight checks that no lane lists:
`two-worktree` (V3), `interrupt-scenario` (V4), `done-refusals` (V5),
`approval-binding` (V6), `policy-from-main` (V7), `restore` (V8),
`loop-selftest` (V9) and `concurrency` (V11). Each runs its `make check-<name>`
target through `.github/scripts/named_test.py`, requiring a run and pass
event for its exact named Go test. A missing, skipped or failing test fails
the check. The runner always disables Go's test cache with `-count=1`,
including the integration-tagged concurrency journey. These checks are
available to epic validation verify without adding hand-off requirements.
Their `defined_by` paths are the Makefile and runner; changes to their test
files already require test-adequacy review in every lane.

An unnamed `check` selects requirements at the higher of the task's lane and
the floor. It never edits the task. Hand-off uses the same comparison and
raises the task's lane when needed, in the same Issue update that moves it
to review. Its immutable receipt keeps the floor, the paths setting it, the
hard floor and its paths, and the previous lane when raised. Later policy
changes do not change that receipt. `done` checks the frozen policy's floor
and applies a current fingerprint-bound waiver to every lane-dependent gate:
checks, review profiles, separate review, approval and rollback. A waiver
never edits the task lane or hand-off. Its latest matching algorithm and
fingerprint determine currency; unchanged later hand-offs retain it and an
edited change makes it stale. Without a current waiver the hand-off lane
applies. The hard floor remains enforced against the frozen policy.

`separate_review` follows the same hand-off rule: changing it on
`origin/<default>` changes new hand-offs, never an existing receipt's frozen
requirements. Its value survives snapshots, replay, export/import and restore.
Unset and explicit true have the same effective policy; historical snapshots
without the field retain the separate review requirement and their original
digest. Changing this setting changes `.fid.toml`, so it is an unwaivable
Assured change that Mark approves and merges. fid's own policy keeps the
default of two reviews.

Automatic merge readiness uses the current trusted policy's `auto_merge` and
`merge.required_github_checks`, so revoking delegation or changing the GitHub
requirements applies to existing hand-offs too. Review requirements still use
the hand-off's frozen policy. The new list is omitted from canonical snapshots
when empty, preserving historical digests; replay and export/import retain it
when set. Changing this list changes `.fid.toml`, an unwaivable Assured change.
The loop must observe every named check completed green on the PR head; a missing
check has not passed. GitHub branch protection is an optional extra layer, for
protected and unprotected repositories alike (D5 amendment, 2026-12-21).

Globs are anchored at the repo root and use `/` separators. `*` matches
within a folder, `**` crosses folders, and `**/` can match zero folders:
`**/*.md` matches `README.md` and `docs/guide.md`. Every glob is validated
when loaded. Empty or absolute patterns, empty/`.`/`..` components,
backslashes, control characters, `***` and unsupported glob operators
(`?`, character classes and braces) are refused. Spaces and Unicode in
literal paths are accepted.

A check with omitted or empty `when_changed` is always required when its
name is in the lane's `checks`. Otherwise it is required only if a pattern
matches a committed path between HEAD and its merge-base with the local
`origin/<default>` ref. The base is recomputed at each check and hand-off,
never fetched. Deleted paths and both names of renames count; uncommitted
paths are excluded from this comparison. An unavailable comparison refuses
as `comparison-unavailable` (precondition / exit 4), with the task subject
and `{ref, problem}` details (`ref` nullable). Explicitly named checks do
not need the comparison.

Local Git diff settings cannot hide committed paths from this comparison,
including changed submodule commits. A committed Git path outside the glob
matcher's supported path grammar (for example a control character, backslash
or invalid UTF-8) conservatively requires every conditional check. Show uses
the same requirement rule.

Show keeps working when policy, lane checks or the comparison is unavailable,
with warnings and nullable required/satisfied fields instead of a refusal.
JSON adds `floor: {lane, paths, hard_floor, hard_paths}` (null when unknown);
no changed paths has null lanes and empty arrays. The latest hand-off also
keeps its recorded floor and optional `raised_from`. Show retains that
recorded explanation when current policy or comparison is unavailable.
Its `checks_base` is null when no conditional check needs it or the base is missing.
An unavailable base leaves unconditional lane checks required and conditional
ones unknown. A missing current definition makes satisfaction unknown.

A project with no checks can still use next, status and show. Status warns
about missing checks or test paths, but explicit empty lists do not warn
(1.5a1). A missing lane's checks will refuse check (1.5a5), hand-off
(1.5a7) and done (1.6), naming the fix; missing test paths do not stop check, but refuse
hand-off and done too. Those refusals are not part of 1.5a1. 2.1 enforces
the rework cap. 2.6 captures usage. `token_budget` is parsed and validated
but not enforced. The enforcement task FID-fb8271 was cancelled on 2026-12-25.

Lean checks (1.5a5) inherit only set `CI`, `GOCACHE`, `GOMODCACHE`, `GOPATH`,
`HOME`, `LANG`, `LC_ALL`, `PATH`, `TMPDIR` and `XDG_CACHE_HOME`. There are no
`env` or `secrets` keys. Only the resolved environment's digest is recorded.
The working directory is the worktree root; executable lookup uses the inherited
PATH, argv has no implicit shell, and the per-check timeout has no fid cap.
The 10 MiB bounded output has a 16 KiB excerpt. `artifacts` joins the effective
policy digest and recorded snapshots; it does not use the glob grammar above.
Each check's own definition digest includes argv, timeout, inherited names and
Artifacts, excluding `defined_by`, `when_changed` and unrelated policy.

Actor trust by type is built into the policy package. A well-formed
`agent:*` gets the named `work` action set (take, start, check, park,
finish, review). `human:*` gets work plus
`person-decisions`; `service:*` gets no user actions. The latter set names
approval, waiver, takeover, more rework rounds, closing a finding,
accepting discovered work, epic approval, answering and epic close.
The trusted `[actors] orchestrators` list gives named agents the limited task
move authority (rules version 4) and the right to answer a task's open
question as themselves (rules version 5). It grants no other decision
authority. An answer made by a named agent binds to the policy snapshot
that authorized it.

`next --claim` loads policy and compares its digest with the latest
snapshot under the ledger write lock. A change writes a
`policy.snapshotted` Event first, then takes the hold with the same lock.
It also checks when returning a live hold or no task. A delegated answer
loads and records policy under the same lock before resolving the question.
Read-only next, status and show never write a snapshot. The Event records the source ref
and commit, or built-in defaults, the SHA-256 digest and the full effective
policy, including actor rules, action sets and check definitions.

The stable effective encoding is JSON with sorted map keys, sorted and
deduplicated set lists, argv in order, durations in nanoseconds and an
explicit built-in rules version. Project identity and source metadata do
not change the effective digest. Formatting, comments and key order do
not change it; semantic policy changes and built-in rule changes do.
Snapshots are projected into `policy_snapshots` (migration 21), ordered by
sequence; projection format 6 triggers a rebuild of a caught-up older
projection on upgrade. Rebuild and export/import preserve the snapshots.
Repeated digests at
different source commits produce no new snapshot. An A→B→A change does
produce three snapshots, because the latest effective digest changes at
each step. The Event is attributed to fid's internal writer, independent
of the user action sets.

### 2.2. User config: backup target and check concurrency

`$XDG_CONFIG_HOME/fid/config.toml`, default `~/.config/fid/config.toml`:

```toml
[backup]
target = "git@example.com:mark/fid-ledgers.git"

[checks]
max_parallel = 3
```

The target accepts any git remote URL or local path, stored verbatim without
expansion, existence checks or network access. C0 controls and DEL are escaped
in TOML so the target round-trips without raw forbidden characters.
Missing or empty targets are
unconfigured. `fid init` asks only if stdin and stdout are both terminals,
`--json` is off, and no target is configured. An empty answer (including
whitespace only) skips setup. Non-interactive and JSON runs do not open user
config. Existing configured files are left untouched. New config directories
are private (`0700`); a saved config is atomically replaced with mode `0600`.
Malformed or unreadable config is refused when init needs to read it, using
`invalid-argument` / `invalid-input`, exit 2 (CLI spec section 3). Init prints
the ID and commit instruction before asking, so a target-save failure cannot
hide them; it reports that the ledger exists and target setup failed.
`fid status` warns until a target is set (CLI spec section 3). `fid backup`
and `fid restore` read the target (section 2.4).

`checks.max_parallel` limits the number of check processes running at once
per ledger on this machine. It is a positive TOML integer in the range
1..9223372036854775807, default 1 when absent. There is no unlimited value;
set it above the worktree count to lift the practical restriction. It applies
to task checks, loop checks and epic validation checks, without affecting
targeted tests run outside fid. A malformed value or an unknown key makes
`fid check` refuse with `invalid-argument`, naming the file and key.

The user config uses a strict TOML subset: `[backup] target` takes a
single-line basic (double-quoted, with TOML escapes) or literal (single-quoted)
string, and `[checks] max_parallel` takes an integer. Blank lines and comments
are allowed; duplicate or unknown tables and keys are refused. Saving a backup
target preserves the configured check limit.

**Accepted builds (FID-0bb80c).** The installation record is a separate file,
`$XDG_CONFIG_HOME/fid/accepted-build.json` (by default
`~/.config/fid/accepted-build.json`). It is written by the new executable
itself as the last step of an intentional installation. Acceptance requires
Go's stamp to contain a valid VCS commit and `vcs.modified=false`. For a
build from a loop worktree nested inside the main checkout, Go can stamp the
enclosing checkout's commit and clean state, even when the worktree has
uncommitted changes. `maintenance accept-build` cannot detect that incorrect
stamp. Always build an installation from a fresh standalone copy of `main`.
Whoever installs fid is responsible for following this rule.

fid records the SHA-256 digest of the running executable file. Access is
decided exclusively by the executable digest. The embedded commit IDs
identify builds in messages. Stop running fid commands and loops before
installing, and replay a copy of each live ledger with the new build first.
The first installation can name the repositories to protect in one command.

```sh
fid maintenance accept-build --protect /path/to/fid --protect /path/to/kauri
```

Each `--protect` names a Git repository with a valid project ID in
`.fid.toml`. Symlinks and parent traversal are resolved in filesystem order
before Git discovers the repository. Installation discovery ignores inherited
Git repository selectors and command-line configuration overrides, and
requires the discovered worktree to contain the supplied path.
It registers the canonical absolute path of the shared ledger and that
project's backup folder ID. For an existing
ledger, the project ID in its config must match the worktree's ID before
acceptance is published.
The ledger directory may be absent, as it is before a restore. A later
installation needs only `fid maintenance accept-build`. It retains all
registered projects, and additional `--protect` flags add projects. Repeating
acceptance of the same executable keeps the earlier rollback build. A
different executable becomes the current build and the formerly current
executable becomes the rollback build, even when both have the same
commit stamp. The first acceptance has no prior recorded build and may
register an empty list on a new installation.

The record has `current` and `previous` (full commit IDs),
`current_digest` and `previous_digest` (SHA-256 executable digests with a
`sha256:` prefix), `ledgers` (absolute paths), and `backup_folders` (project
IDs). The previous commit and digest are both empty on the first acceptance.
When a registered ledger has linked members outside its registered
directory, `linked_locations` records their resolved absolute paths, including SQLite sidecar paths that do not yet exist.
Registration requires access to inspect those locations. Later installations
retain recorded locations and add newly discovered ones.
The record is replaced atomically with mode `0600`.
Concurrent installations are serialized. Missing acceptance means no
protection is configured. A malformed or unreadable record refuses ledger
and backup operations until the settings are repaired.

Project discovery checks the running build before opening the ledger.
Projection access and write-lock acquisition also check it. Every linked
worktree shares the registered location. Only an executable whose digest
matches `current_digest` or `previous_digest` can access a registered ledger.
fid hashes the running image through the kernel's executable handle, including
when its original pathname has been replaced. It computes the digest when
protection is configured, a build is explicitly accepted or a backup checks
which executable validated its checkpoint. If the running image cannot be
read, access to protected locations is refused with
`accepted-build-unavailable`. A backup without a build digest validates every
Event. Other builds can still use unrelated ledgers and replay independent
copies elsewhere. The guard also checks resolved locations of linked members
on both sides, including
targets outside a protected ledger's registered directory, dangling targets
and the SQLite rollback journal, WAL and shared memory files beside either
side's linked projection, before SQLite opens the database. It checks regular files
sharing a file identity with protected members before opening them or
acquiring a write lock. Independently copied files, including hard links
between unprotected locations, remain available when their independence can
be established. The recorded paths remain protected when a registered ledger
is unreadable or absent. An unreadable protected directory does not stop an
independent project using ordinary files, including one with a symlinked
Git common directory. The guard still discovers links in
accessible protected directories and refuses uncertain aliases when it cannot
complete the metadata check.
Explicit archive paths in `export create`, `export import` and
`export validate`, JSON input files for `artifact verify` and
`review record`, and files supplied to `usage record --tool-output` are
checked before use, even for an unlisted project. Path checks resolve
symlinks and parent traversal in filesystem order and check hard-linked file
identities. Archive operations use the checked parent for temporary files
and the final archive. Backup checks the project ID before reading the ledger
for export or acquiring the clone lock,
including when the ledger is an unprotected copy. The folder ID is protected
regardless of the spelling of the backup target. Restore checks the
destination ledger, including when it does not exist yet. A rehearsal that
needs to write a backup for the same project ID uses its own backup target
and isolated fid settings.

If a protected access is refused, fid reports the running and accepted
builds, including their executable digests, and performs no ledger work or
backup writes, including appending a failed backup record. The previously
accepted executable can be used immediately for recovery without changing
the record. The guard applies to
builds containing this feature and covers accidental access. Deliberate
evasion is outside its scope.

Check slots are transient `flock` files in
`<git-common-dir>/fid-operations/check-slots/`, one per slot, with holder
metadata (task or epic, check, worktree and acquisition time). Waiting processes
publish locked waiter files there as well. Unlocked metadata is ignored, so
process death cannot leave a live holder or waiter. These files are outside
the canonical ledger and its backups; slot files are never unlinked, preserving
their lock inodes. Waiting holds no journal write lock.
The invoking fid and a guardian share the holder's lock. If fid dies, the
guardian kills the check process group and retains the slot until it stops.

### 2.3. Ledger-local `config.toml`

fid-local configuration is intentionally small:

```toml
config_version = 1

[project]
id = "project-opaque-id"
issue_prefix = "FID"

[storage]
artifact_root = "artifacts"
```

Rules:

- `config_version` is required and must be the integer `1` for this baseline.
  Unsupported or missing versions reject before any operation uses config.
- Project ID is stable and not inferred from a directory name. It is generated,
  opaque, non-empty ASCII, and at most 128 bytes.
- Issue prefix is presentation only; IDs remain opaque to consumers. Its exact
  grammar is ASCII `^[A-Z][A-Z0-9]{0,15}$`.
- Paths are relative to the ledger directory, normalized, and cannot escape
  it unless an explicit later security decision authorizes an external
  artifact store.
- `artifact_root` is valid UTF-8 of `1..4096` bytes, relative, not `.`, and has
  no lexical `..` escape. An existing symlink component must resolve within
  the ledger directory when the path is used.
- Phase 21 accepts Gate values only within `timeout_ms:1..600000`,
  `output_bytes:1..10485760`, `excerpt_bytes:0..min(output_bytes,16384)`, and
  `artifact_bytes:1..1073741824`.
- Phase 21 `inherit` environment entries name only `CI`, `GOCACHE`,
  `GOMODCACHE`, `GOPATH`, `HOME`, `LANG`, `LC_ALL`, `PATH`, `TMPDIR`, or
  `XDG_CACHE_HOME`. Credential entry `NAME` reads only the parent variable
  `FID_CREDENTIAL_NAME`, passes it to the child as `NAME`, and fails before an
  Attempt if absent. Literal, inherited, and credential names are one unique
  set; no ambient variable is otherwise copied.
- Config contains no role matrix, risk policy, QA policy, templates, model
  prompts, gate commands, credentials, or provider routing.
- Unknown keys and unsupported config versions reject rather than being
  silently ignored.

**Withdrawn keys (Mark, 2026-12-12; FID-4ba4ff).**
`executor_limits.max_output_bytes`, `executor_limits.max_excerpt_bytes` and
`maintenance.abandoned_attempt_grace_seconds` are no longer written by
`fid init` or export. Reading an existing ledger config still accepts these
names and ignores their values; neither table nor any of its retired keys
is required. Reading does not rewrite the existing file. Unknown keys and
duplicate keys or tables remain refused, including in the retired tables.
The lean check runner's fixed output limits in section 2.1 are unchanged.

The export manifest's `project_config` likewise omits `executor_limits` and
`maintenance`. Import accepts archives from v0.2.0 or later containing the
retired keys, ignores their values, and also accepts archives without them.
The imported config and any subsequent export omit them. Config version `1`,
manifest schema `fid.export-manifest.v2` and the journal are unchanged.
**Re-pin the installed fid to a build containing this change before restoring
a backup made without these keys:** older binaries require them and cannot
restore such a backup.

### 2.4. Backups

`fid backup` (CLI spec section 3) writes to three places, none of them the
journal: the backup repository, fid's own clone of it, and the record.

**The backup repository.** Its `main` branch holds one folder per project,
named by the project ID in `.fid.toml`:

```text
<project-id>/
├── backup.json           # backup wrapper
├── manifest.json         # fid export create's manifest
├── journal/
│   ├── 00000001.jsonl     # at most 64 MiB per piece
│   └── …
└── artifacts/            # available Artifacts, named by digest
```

`backup.json` is canonical JSON with a trailing newline: `schema`
(`fid.backup.v2`), `project_id`, `archive_digest`
(the `sha256:` digest of the deterministic ZIP `fid export create` makes),
and the export's `manifest_schema`,
`event_count`, `terminal_event_hash`, `projection_schema` and `entry_count`,
plus `genesis_event_hash`, which names the ledger that wrote the folder
(below). It holds nothing that changes unless the export does. Before it
commits, fid validates the archive as described in ADR-0015 point 3, including
confirming the previously validated Event prefix by digest and checking new
Events against a private replay checkpoint. It validates every Event if the
prefix, checkpoint or record cannot be confirmed, the last full validation
is more than 24 hours old, the clock precedes that validation or the build
has changed. Archive member, Artifact and manifest validation runs every
time, and restore checks every Event. The folder holds the archive's members
unzipped and byte for byte, including the export's journal pieces of at most
64 MiB. fid owns its ledger's folder and replaces its complete contents on
every backup; it never changes another path in the repository. The older
`fid.backup.v1` ZIP folder is unsupported; no real backups existed when the
format changed in task 1.2d, so there is no migration.

**Artifact storage.** Each newly kept check Artifact is at most 50 MiB
(`checkrecord.ArtifactLimit`), stored as one raw Git blob. A listed file over
that cap is recorded as refused with reason `oversized`; the check does not
qualify (`artifact-not-kept`). Exactly 50 MiB is allowed. Chunked storage of
larger Artifacts is deferred. Journal admission preserves historical
Artifacts up to 64 MiB (`checkrecord.ArtifactAdmissionLimit`) on append,
replay, rebuild and import, including re-export under today's schema.
This separate ceiling never raises capture's 50 MiB cap and does not depend
on writer-supplied dates, schema or Event sequence. Epic validation
Artifacts use the same ceilings. Larger journal references are refused.
The archive scanner's 1 GiB defensive member limit remains; semantic
admission bounds actual retained Artifacts to 64 MiB. The new retention
cap does not rewrite historical records.
Journal pieces remain at most 64 MiB and manifest files use the 64 MiB
non-Artifact ceiling. These can exceed GitHub's 50 MiB warning threshold,
but remain below its 100 MiB refusal threshold.

**One ledger per folder.** Clones of one project each make their own ledger
with the project's ID, and so does `fid init` on a new machine, so their
backups name the same folder. fid replaces a folder only when its
`backup.json` names this ledger: its `genesis_event_hash` must be the hash of
this ledger's genesis Event, the `project.initialized` Event `fid init`
appends first. Its `terminal_event_hash` must also match the canonical hash
of an Event in this ledger's journal. Otherwise, including when the folder
has no `backup.json` or one that names no genesis or terminal Event, the
backup refuses with
`repository-unavailable` / `different-ledger`, records the attempt and
pushes nothing, because the folder may be another ledger's only copy. After
reading the target's tip, fid checks the genesis hash before exporting and
confirms the terminal hash against the validated archive before committing.
It never forces the push, so if another backup changes the target after the
check, git rejects the push, which is recorded as `push-rejected`, and the
next backup checks the new tip. To clear the refusal, keep one
ledger for the project: restore this project from the folder with
`fid restore` in place of this ledger, or, if the folder's backup is no longer
needed, remove the folder from the backup repository's `main` by hand, and
the next backup writes it afresh.

Every `fid init` appends its own genesis Event, and two differ in their
time, to the nanosecond, even for one project. The journal never appends
before its latest date, which after a restore is the date of the last
restored Event, so the genesis Event stays its first line. An
import keeps the journal byte for byte, so a restored ledger keeps its
genesis Event and goes on backing up into its folder. Copies of one ledger
share a genesis Event. The terminal Event check prevents an older restore
or a diverged copy from overwriting a backup whose history it lacks; equal
Event IDs or counts do not prove ancestry.

Each changed backup is one commit on the target's tip, unsigned, by
`fid backup <backup@fid.invalid>`, with the message `fid backup
<project-id>` followed by the event count, terminal event hash and archive
digest. fid sets that identity itself, so a backup never depends on the
user's git config, which CI and cron may not have. When the new tree matches
the tip's, fid makes no commit and pushes nothing: the outcome is
`unchanged`.

**fid's clone.** `$XDG_CACHE_HOME/fid/backup/<key>/`, by default
`~/.cache/fid/backup/<key>/`. `<key>` is the first 32 hex digits of the
SHA-256 of the target as configured, so each target has its own clone and the
path never holds the target, nor a credential in it. The directory holds:

- `repo.git/`: a bare repository. fid builds each commit with plumbing, so
  there's no working tree or index to leave in a bad state.
- `lock`: an exclusive `flock` held for the whole backup, so backups through
  one clone, such as the loop's and a cron job's, run one at a time. A backup
  waits up to 2 minutes for it. The kernel releases it if fid dies.
- `export/`: the export while a backup runs, removed afterwards.

Each backup asks the target for `main` with `git ls-remote`, fetches it into
`refs/remotes/origin/main` unless the clone already holds that tip, builds
the new tree on it and pushes the commit to `refs/heads/main`. The target is
passed to git on the command line and never written into the clone's config.
A failed or rejected push leaves only unreferenced objects, so the next backup
starts again from the target's tip; a push that another commit beat to the
target is rejected the same way, and the next backup builds on that commit.
Deleting the directory is safe: the next backup makes it again.

Each git network command (`ls-remote`, `fetch`, `push` or `clone`) has a
two-minute timeout, shared by backup and restore. A timeout stops the git
process group, including transport and credential helpers, and bounds the
wait for inherited output pipes. A backup timeout with successful cleanup
reports retryable `repository-unavailable` with reason `backup-timeout` and
the timeout in its detail, records `timeout` and releases the clone lock.
If process cleanup fails, backup retains the `target-unreachable` failure.
Restore reports its existing unreachable-target failure with the timeout in
its detail and writes no backup record. Local git plumbing uses no network
deadline.

Plumbing commands don't trigger git's automatic packing. After fetching and
before exporting, fid counts the clone's loose objects. At 256 or more it
runs `git repack -A -d` and `git prune-packed` in the foreground, under the
clone lock. This packs reachable history and removes its loose duplicates;
unreachable objects from failed pushes are kept. User settings such as
`gc.auto=0` cannot disable this packing. A packing failure is recorded as an
internal failure before fid makes or pushes a new backup commit. Thus a
hundred successful changed backups keep their history in packs, leaving only
the recent loose tail. Unreachable objects from failures can remain loose
beyond the threshold; this maintenance doesn't discard them.

fid runs git with the user's environment and git config, so the user's own
credential helpers, SSH keys, `url.<base>.insteadOf` rules and proxies
apply. fid never embeds, stores or asks for credentials: it sets
`GIT_TERMINAL_PROMPT=0`, so a backup run by the loop or cron fails rather than
waiting for a password. It overrides what could stop a backup or run code:
hooks (`core.hooksPath=/dev/null`), commit signing (`--no-gpg-sign`),
attribute filters on export members (content on stdin has no path), init
templates
(`--template=`), detached garbage collection, an inherited commit identity
or date (every `GIT_AUTHOR_*` and `GIT_COMMITTER_*` variable) or
`GIT_TERMINAL_PROMPT`, and inherited variables that name
another repository (`GIT_DIR`, `GIT_INDEX_FILE` and the rest of `git
rev-parse --local-env-vars`, plus `GIT_QUARANTINE_PATH` and
`GIT_NAMESPACE`). A local-path target should be absolute: git resolves a
relative one from fid's clone.

A backup reads the ledger without its write lock, so it never holds up
fid's writes. A write that lands while the export is read can make that
export fail validation; the failure is recorded and the next backup retries.

**The record.** `<ledger>/backups.jsonl` gets one line for every attempt that
found the ledger, successful or not, except a build-acceptance refusal. fid
appends and syncs each line while it holds an exclusive `flock` on the record, and, where the attempt reached
fid's clone, while the backup still holds the clone, so lines are in the
order attempts finished. A write cut short, by a full disk or a killed
process, can leave the record without its final newline; the attempt that
wrote it reports that recording failed. Before appending, fid repairs such a
tail under the record's lock: a whole record missing only its newline gets
the newline, and any other fragment is cut back to the last complete line,
since no reader can use it. Every line before the new one is then a complete
record, though a reader may still find a torn last line between attempts.
Each line is a JSON object. The original keys are always present, and
the validation keys are optional so older records remain readable:

| Key | Value |
|---|---|
| `schema` | `fid.backup-record.v1` |
| `started_at`, `finished_at` | UTC RFC 3339 times |
| `outcome` | `pushed`, `unchanged` or `failed` |
| `project_id` | the ID in `.fid.toml`; null when it's missing, invalid or not the ledger's |
| `commit` | the target's `main` once the backup is done; null on failure |
| `archive_digest`, `event_count`, `terminal_event_hash` | the export's; null on failure |
| `failure` | null, or `{kind, message}` |
| `validation` | `full` or `incremental` when Event validation ran |
| `validation_checkpoint` | SHA-256 of the reusable private replay checkpoint, when saved |

The checkpoint lives in fid's locked cache of the backup target, per
ledger location, and contains its last full validation time, running
executable digest, validated Event count and prefix digest, and the
private replay projection. The recorded checkpoint digest covers that
whole file. If a backup cannot save the checkpoint, it can still succeed.
The next backup uses complete validation when the checkpoint cannot
be confirmed from the record. Neither the checkpoint nor the backup
record is sent to the backup repository.

`kind` is one of `no-target`, `user-config`, `project-identity`,
`lock-unavailable`, `target-unreachable`, `timeout`, `push-rejected`,
`different-ledger`, `export-failed` and `internal`, matching the CLI failures
in the CLI spec. `pushed` and
`unchanged` are both successful backups: the target holds the ledger as
exported during that attempt. `fid status` reads the record, without its
lock, to judge how current the backup is (CLI spec section 3); it skips a
line that isn't a whole record, such as a torn last line. The
record is not part of the journal: export and rebuild ignore it, and a
restored ledger starts without one.

**Restore.** `fid restore` (CLI spec section 3) reads what a backup wrote,
into a repository that has no ledger. It checks that first, then reads
`.fid.toml` from the working tree and the target from user config, as a
backup does. It fetches into a private (`0700`)
`<git-common-dir>/fid-restore-*` directory, holding a bare repository made
with `--template=`, and deletes it
afterwards, whatever the outcome; it never uses fid's clone. Fetching takes
no lock. It asks the target for `main` with `git ls-remote` and fetches only
its tip (`git fetch --depth=1`), so a restore's time doesn't grow with the
backup history. Git runs as it does for a backup: with the user's
credentials and transport, `GIT_TERMINAL_PROMPT=0`, hooks off and inherited
repository variables dropped. From that tip, restore reads
`<project-id>/backup.json` and checks that its `project_id` is this
project's. The export's own `manifest.json` must name the same project. It
checks both manifest sizes before buffering them, using export's 64 MiB
non-Artifact ceiling. Before creating the ZIP, streamed Git tree metadata
must fit export's existing ceilings: 64 MiB per non-Artifact member, 1 GiB
per Artifact, 8 GiB of members in total and one million entries. The backup
wrapper is outside the export's member count and total. An excess is an
`archive-invalid` refusal with a `resource-limit` check. Restore then turns
a `fid.backup.v2` folder into the archive to import: it streams
the export members directly from git into a `0600` ZIP file in that private
directory, using export's sorted names, deflate, `0644` member modes and
1980-01-01 UTC timestamps. Before streaming or hashing any declared member,
restore refuses duplicate manifest paths with a `duplicate-entry` check
naming the path. Before writing the ZIP, restore checks every member
against the export manifest's size and SHA-256 digest and refuses missing
or extra members. `manifest.json` is checked against the project identity;
import validates its structure and the journal's semantics. `archive_digest`
remains the original ZIP's recorded digest and is reported by restore, but
is not compared with the rebuilt ZIP: compressor and ZIP-header changes
across toolchains cannot invalidate member contents. Missing, malformed or
mismatched manifests and unsupported folder schemas are refused as damaged. Scratch is beside the
ledger rather than under `$TMPDIR`, which may be memory-backed; import
also holds its own archive snapshot beside the ledger. Restore needs disk
space for both archives, the fetched repository and staged ledger. It
imports the archive as `fid export import` does, accepting supported older
projection schemas and rebuilding the projection from the journal with the
running fid. An unknown manifest schema or a projection schema higher than
the running fid's is refused with an `archive-from-newer-fid` check naming
both versions and asking the user to upgrade fid. Kernel history remains
unsupported (ADR-0014). Import uses the idempotency key
`fid-restore:<commit>`, into `<git-common-dir>/fid`, the ledger every
worktree shares. Import briefly holds an exclusive lock on the target
repository directory; a concurrent restore that loses it refuses with the
retryable `lock-unavailable`, naming that directory as `lock_path`.
Restore reads the genesis hash from the archive before importing, so it
needs no journal read after installation. The backup wrapper's event count
and genesis hash aren't compared at run time; V8's test checks them.

The restored journal is the export's numbered pieces (`00000001.jsonl`
onwards, at most 64 MiB each), holding the backed-up Events byte for byte
and in order; later Events go in dated files after them. The ledger gains
`import.marker.json`, which records the import and the pieces it installed.
A restore writes no backup record, so the ledger starts without
`backups.jsonl`. It keeps the genesis Event, so its first backup finds its
own folder and, if nothing changed, is `unchanged` at the restored commit.

## 3. Cross-Product Configuration

Phase 22 adopts an explicit interpretation of the section 2.3
rejection rule (CF-035, DEC-182): any operation that consumes project config
validates the whole closed file before using a value or writing state.
Config-independent help, archive validation, and diagnostics remain available.
Human accepted this under DEC-188 with the Phase 22 pack; it does not authorize
global validation middleware. Current `.fid.toml` policy reads validate the
whole file; working-tree identity reads follow section 2.1's project-only
rule. Task 11 and VAL-047 prove both consuming and
non-consuming behavior. No new config key is proposed.

| Value | Owner and transport |
|---|---|
| Risk lanes, roles, routing, protected Decisions, Work Envelope policy | Project/kit configuration; compiled into approved Envelopes |
| Gate Definitions | Project-owned machine values under kit schema; transferred through Kit Activation into immutable fid registrations |
| Provider projections and tools | Kit package and project overlay |
| Repository roots/worktrees and allowed/protected paths | Approved Envelope and registration binding |
| fid storage safety ceilings | The ledger's `config.toml` |

There is no live `gates.toml` registry in the ledger. fid never reads a
mutable authored gate file at execution time. Standalone clients use the same
registration API.

## 4. Artifact Storage

- The journal and Receipt retain bounded sanitized excerpts, hashes, byte
  counts, truncation/redaction flags, and opaque Artifact identity.
- Full logs are written only when the active registration names the path and
  permits retention. Phase 21 accepts only regular, symlink-resolved paths
  contained by the exact execution cwd and configured Artifact root.
- Artifact content and output are redacted before framing, hashing, retention,
  error detail, Human rendering, or export and are stored by SHA-256 content
  identity through atomic publication.
- Phase 21 availability is `available` or `missing`; verified loss changes
  availability but never deletes its Evidence Record or digest. Expiry policy
  is deferred with retention automation.
- Pruning is an explicit maintenance operation and cannot remove material still
  required by a `full-material-required` active Obligation.

## 5. Initialization And Reset

`fid init` validates the target, writes into a staging directory beside the
ledger (`<git-common-dir>/fid-staging-*`), initializes the supported schema,
appends the project-initialized Event, verifies rebuild, and atomically
renames the staging directory's ledger to `<git-common-dir>/fid/`. Failure
leaves no partially initialized ledger. Init from any worktree of a
repository creates the one ledger they share; once it exists, init from any
of them refuses with `project-already-initialized`.

For the final Phase 21 schema, that Event is the exact role-free Event-v2
fixture in the slice contract: service Actor, project sequence 1, null
repository/idempotency, and no domain Effects. Migrations own reference
workflow seeds. Init and rebuild never require or recreate a `roles` table.

Before first dogfood, existing development workspaces may be deleted and
reinitialized. No automatic migration from pre-ADR-0011 schema or journal
events is a product requirement.

## 6. Secrets

No secret belongs in committed fid configuration, journal Events, Receipts,
exports, or Human projections. A backup target is used as configured; fid
stores no credential for it, and the user's own git credential setup supplies
any it needs (section 2.4). Gate registration may name an approved
credential policy or allowlisted variable names, but never stores secret
values. Execution receives secrets only through the trusted runtime mechanism
authorized by that policy.

The closed Phase 21 environment is assembled from activated Gate Definition
entries whose source is `literal`, approved `inherit`, or `credential` name.
The ambient environment is not inherited wholesale. Credential values exist
only in process memory long enough to execute and redact output.

*Last updated: 2026-11-09 (`pricing.toml` removed)*
