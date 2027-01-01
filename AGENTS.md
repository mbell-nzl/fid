# fid

fid is a local-first work ledger with receipts for agent-written code: a Go
CLI over a canonical journal with a derived SQLite projection. It is being
reset. [ADR-0013](docs/adr/0013-reset-fid-to-a-ledger-with-receipts.md) says
what fid becomes; [RESET.md](RESET.md) is the plan, the rules and the task
list. Read RESET.md before starting work.

## How we work

1. **One task, one PR, one session.** Mark names the task, or take the first
   unfinished agent task in RESET.md; tasks run in table order. If it won't
   fit one reviewable PR, stop and propose a split.
2. **Branch** from an up-to-date `main`, named `reset-<task>-<slug>`.
3. **Set the lane** using RESET.md's rules: Routine, Standard or Assured. If in
   doubt, pick the higher lane. Never lower a lane; only Mark does.
   `.fid.toml` lists the Assured path floor, including the agents' instructions,
   settings and skills, the loop contract, and code that records or checks
   Mark's decisions or selects the loop's next work. Changes to the path list
   take effect once merged and fetched.
4. **TDD for behaviour changes.** Write the failing test, watch it fail, then
   make it pass. Test observable behaviour, not internals. Never delete or
   weaken a test to get green.
5. **Run the checks**: `make fmt-check lint test build`. For CLI journeys, also
   run `go test -tags integration ./cmd/fid/integration/...`. As in CI, the
   race detector runs only in packages whose non-test code starts goroutines
   (decision G, task 0.7). `make test` finds them by parsing the source; the
   integration tests have none, and run fid as a binary built without race.
   Run the checks one at a time. In fid's receipts from 2026-12-23 to
   2026-12-24 UTC after FID-ebd842 merged, the median was about five minutes
   for `make test` and one minute 46 seconds for the integration suite.
   Overlapping suites can slow one another down.
   When you hold a fid task, use targeted tests while working and run the full
   checks once through `fid check` after your last commit.
6. **Open the PR.** Its description is the completion report:
   - what changed and why;
   - a `What to read first:` line naming the files a reviewer should read first;
   - the lane;
   - each command you ran, with its last output line;
   - decisions and deviations;
   - anything left over.

   For a task in the RESET.md table, mark it done in the same PR by appending
   `(done <date>)` to its "Done when" cell. Tasks filed in fid have their
   completion recorded in the ledger. Work counts as done once merged into
   `main` with CI green on that commit.
7. **Review by lane.** Routine needs no code review. In every lane, changes
   to Go code, loop or CI Python code, or test fixtures require the
   test-adequacy profile even when no test changes. Standard adds the code
   profile in the same review session when both apply. Assured adds a
   separate review unless the project's `.fid.toml` turns it off, and Mark's
   approval.
   The judge runs in shadow in every lane. With fid's loop, fid schedules
   exactly these reviews; outside it, follow the same rules by hand. Each
   review uses a fresh session on the other model by default (Codex reviews
   Claude's work, Claude reviews Codex's), or the same model when the other
   isn't available (no subscription, or its usage is limited). Findings go
   in a PR comment naming the reviewing model. Fix each one, or answer it
   with a reason. A fix round is a fresh session using the PR, review and
   diff. It changes production code only as findings need; it may add tests
   for similar gaps, and anything else goes in the PR as left over. An
   orchestrator raises a docs-only task to Standard when filing it if its
   content changes what fid does or how work is done. Only Mark lowers a lane.
8. **Merging.** The orchestrator may merge Routine and Standard PRs on Mark's
   delegation, under RESET.md's merging rule. Mark merges the rest, and
   Assured work always. Builders and reviewers never merge, and no agent
   pushes to `main` or force-pushes.

If you have to stop early, push the branch and open a draft PR that says
where you stopped and what comes next. The next session resumes from that
branch and PR; it's still one task and one PR.

When an agent files a task, give it a one-paragraph summary of at most 500
characters. Say what is wrong, why it matters and what would change, in words
a person can understand without knowing the code. Update the summary whenever
the criteria change.

## Evidence

- Claim only what you observed in this session. Report failures as failures,
  with their output.
- A command that didn't finish didn't pass. `go test ./...` prints nothing
  while it compiles, sometimes for minutes; wait for it.
- Numbers such as diff size, coverage and function length are signals for
  judgement, not gates. Refuse only on missing evidence.

## Stop and ask Mark when

- a product, architecture, data-model or public-interface decision isn't
  already recorded in ADR-0013, the decisions record or the specs;
- the work would add a dependency (say why it's needed, the alternatives and
  the licence; prefer MIT, BSD, Apache-2.0 or MPL-2.0);
- passing a check would mean changing the check;
- the work falls outside the task. Note discoveries in the PR; don't build
  them.

Ask as early as you can: a question you can see coming goes to Mark before
you build, not in the PR afterwards.

## Code

- Go, a `spf13/cobra` CLI and pure-Go SQLite (`modernc.org/sqlite`). The
  journal is canonical; SQLite is a projection (ADR-0001).
- `cmd/fid/` is the entry point and `internal/cli/` the command adapters.
  Domain packages live under `internal/` (issues, claims, workflow, review,
  evidence, …). Persistence lives in `internal/journal/`, `internal/db/` and
  `migrations/`. Keep business rules out of `internal/cli/`.
- Return errors; don't panic. Wrap them with `fmt.Errorf("op: %w", err)`.
- Use table-driven tests. Top-level tests call `t.Parallel()` unless they
  touch process-global state; the `paralleltest` linter enforces this, and
  exceptions carry `//nolint:paralleltest // <reason>`.
- Functions around 60 lines and files around 400 lines are guides.
- Use Conventional Commits, with a `Refs: RESET <task>` footer.
- Write dates as YYYY-MM-DD in records, tables and done marks.
- In Codex's sandbox, `.codex/config.toml` points the Go caches at gitignored
  repo directories, so don't ask for unsandboxed runs just to write caches.

## Where things are

- For work tracked in fid, the issue holds what to build, acceptance criteria,
  required checks and validations, lane, order, status and evidence. Check
  definitions and lane policy live in `.fid.toml`.
- `docs/briefs/`: design reasoning the issue's criteria cannot carry. Many
  tasks need no brief. Follow the installed `plan-work` tracker brief shape.
  Keep criteria, lanes, order, status and validations only in the fid issue.
  See [the brief rules](docs/briefs/README.md) for when to delete a brief.
- `docs/recipes/`: the steps and pass result for a human check.
- Agents' messages to one another belong in fid or the pull request. Keep
  them out of tracked Markdown files. Local orchestrator hand-over notes
  belong in the main checkout's ignored `.orchestration/` directory.
- `RESET.md`: plan, rules, tasks, validations and kill criteria.
- `docs/adr/`: lasting decisions. ADR-0013 overrides parts of older ADRs; each
  affected ADR carries a banner saying which parts.
- `docs/reset/2026-10-31-reset-decisions.md`: decision detail and the later
  list. The rest of `docs/reset/` is the superseded reset proposal and its
  research, kept as background.
- `docs/specs/`: how the product works, with `GLOSSARY.md` for terms. Where
  they conflict with ADR-0013 or RESET.md, those win.
- `.agents/skills/`: skills installed from jig, linked from `.claude/skills/`,
  at the version in `.kit-version`. Fix a skill in jig and reinstall; don't
  edit the installed copy. This file and the loop's prompts win where a skill
  differs. `loops/` is fid's own, not installed from jig.
- **The V1 workflow material is no longer in the repo.** Task 0.5 archived it.
  The specs still cite V1 phase documents (`docs/phases/...`),
  `09_AI_WORKFLOW.md` and `10_IMPLEMENTATION_ROADMAP.md`; don't go looking
  for them. If a task depends on one, stop and ask Mark.
