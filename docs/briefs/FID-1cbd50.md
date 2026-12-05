# Brief: FID-1cbd50, epic validation survives a stray .git above its checkout (Standard)

Task agreed by Mark, 2026-12-06: the sixth of eight in epic FID-655d2e
(hardening: loop and refusals). The orchestrator wrote this brief. It has no
RESET row, so commits use the footer `Refs: RESET FID-1cbd50`. fid's loop
builds and reviews it. Where this brief and the repo disagree, park with the
question instead of guessing.

## Why

`fid epic validation verify` checks out the verified commit into a
temporary linked worktree (`internal/epicwork/verify.go`: `os.MkdirTemp("",
"fid-epic-verify-")`, then `git worktree add --detach`) and runs each check
there.

A check that builds a Go main package uses Go's VCS stamping. Every named
integration test does this: its `TestMain` runs `go build ./cmd/fid`. Go
finds the repository by looking for a `.git` *directory* in the build
directory and each parent. It doesn't recognise a linked worktree's `.git`
file, so it walks up from `/tmp/fid-epic-verify-*/checkout`:
- with no `.git` above, the build is unstamped;
- with one, Go runs `git status` there.

While a Codex command runs, Codex's Linux sandbox (bwrap) creates an empty
`/tmp/.git` on the host as a mount target, along with `/tmp/.agents`,
`/tmp/.codex` and `/tmp/.aws`. On 2026-12-05 that failed FID-d17fa9 V1
twice, with `error obtaining VCS status: exit status 128`. It passed once no
Codex session was running. Any Go project's checks would hit the same
thing, not just fid's own tests.

Read first: `internal/epicwork/verify.go`, the check-slot call in it
(FID-7f7dec), `cmd/fid/integration/main_test.go`, and the epic validation
sections of the CLI spec.

## Design

- **The rule.** Epic validation of a check that builds a Go main package
  passes when an empty `.git` directory sits in any parent of fid's
  temporary directory.
- **What stays.**
  - Checks run on a clean checkout of the verified commit.
  - The check definition's environment allowlist is unchanged. Don't add
    `GOFLAGS` or `-buildvcs=false` through it.
  - Epic checks share the ledger's check slots with task checks.
- **Prefer fixing verify itself**, since any project's checks hit this,
  over changing fid's own test build. One way: give the verification
  checkout its own `.git` directory, for example a shared clone
  (`git clone --shared`) at the verified commit, so Go stamps that commit.
  Slot acquisition must then still use the workspace's ledger.
- If the fix needs a change under an Assured path (`internal/checkrun/**`
  holds the slots), or can't keep slot sharing, park with the trade-off
  instead.

## Required work and evidence

1. TDD, an integration journey on a temporary repository with a tiny Go
   main package and a check that builds it. With `TMPDIR` pointing at a
   temporary directory that contains an empty `.git` directory, epic
   validation passes, and the check record names the verified commit's
   tree. It fails on today's code.
2. Tests that still hold, or are added: slot sharing with a waiting task
   check, and the verification checkout's removal after the run, including
   after a failed check.
3. Mutations, each caught by a test: the old checkout placement; slot
   acquisition against the checkout instead of the workspace ledger; no
   removal.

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

The report (at `LOOP_REPORT`) covers what changed and why, the lane,
failing-first evidence, the mutation table, each check with its last output
line, decisions and deviations, and anything left over. Commit with
Conventional Commits and the footer above, without a co-author line, and
leave the worktree clean.
