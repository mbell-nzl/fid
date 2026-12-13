# jig skills review: the December 2026 map

2026-12-13. Orchestrator (Claude Opus 5.5), with Mark. The map below was
written for Mark to react to; his revisions follow it, and the ten decisions
he took, one at a time, are in "Decisions taken (2026-12-13)".

## What I read

- **The reset's own reviews:** the reset proposal (2026-10-29, sections 2, 3,
  5 and 15), the Codex landscape report (2026-10-29: summary, findings 3.1 to
  3.12, the pstack, Pocock, Osmani and Superpowers deep dives, and section 6),
  and the decisions record's D1, D2 and D14 and its kit items on the Later
  list.
- **Upstream skills, current versions:**

  | Source | Commit | Licence |
  |---|---|---|
  | `mattpocock/skills` | 8497ce4, 2026-12-12 | MIT |
  | `anthropics/skills` | c82f95b, 2026-12-04 | mixed, per skill |
  | pstack (`cursor/plugins/pstack`, Lauren Tan) | c6a1d76, 2026-12-11 | MIT |
  | `addyosmani/agent-skills` | 57d90c8, 2026-12-02 | MIT |
  | `obra/superpowers` | 522986d, 2026-12-11 | MIT |

  I shallow-cloned the last three into `~/projects/external` as
  `cursor-plugins`, `osmani-agent-skills` and `superpowers`.
- **Your V1 skills** (`agentic-coding-project-starter-kit`, branch `v2`):
  task-pack, validation-contract, tdd, diagnose, zoom-out,
  architecture-review, domain-language-grill.
- **What this run has done:** 89 tasks handed off through fid, 138 primary,
  57 separate and 68 judge rounds, 10 parked questions (4 answered by me on
  your delegation), and my orchestration notes and memory.

## What has changed since D14 (2026-10-31)

1. **TDD has narrowed upstream.** pstack's `tdd` now says "use only when the
   user explicitly asks for TDD … or when the bug has an obvious cheap local
   test target", and prefers no new test over a bad one. Pocock's `tdd` has
   become mostly about test quality: agreed seams, and named anti-patterns
   (implementation-coupled, tautological, mock drift added 2026-12-11,
   horizontal slicing). The red/green loop itself is a few lines.
2. **fid's evidence agrees.** The builder prompt has demanded TDD in three
   lines since 2.5. Across 89 tasks, reviewers still raised 16 major
   test-adequacy findings, against 42 major code findings. In V1, about 12
   of 19 findings were weak or circular tests. So the share of test-quality
   findings has fallen, but test quality, not red/green order, is still
   where tests go wrong.
3. **Pocock's planning skills are tracker-agnostic.** `to-spec`,
   `to-tickets`, `wayfinder` and `triage` publish to a configured tracker
   (local files, GitHub, Linear). fid could be that tracker: an epic is the
   spec or map, tasks are tickets with blocking edges, and decision tickets
   are fid questions or decision tasks.
4. **Verification and quality-bar setup now has two strong sources.**
   pstack's `create-verification-skill` generates a project-local
   `verify-<app>` skill that launches, drives and observes the real app (web,
   CLI/TUI, service, desktop), with a feature map. Osmani's
   `constraint-driven-development` (new since October) writes the project's
   quality bar as numbers and guards it against being quietly lowered. That
   rule is what fid's "never weaken a check" and `.fid.toml` check
   definitions already enforce mechanically.
5. **Alignment skills have multiplied.** pstack: `in-your-own-words` (48
   words), `bro` (restate plainly), `sharpen` (a deeper task, not a bigger
   one) and `ketchup` (catch the user up, with every call waiting on them).
   Pocock: `grilling` (rounds over a design tree, facts looked up by the
   agent, decisions left to the user), `domain-modeling`, `wait-what` and
   `to-questionnaire`. Osmani: `interview-me` (one question at a time, a
   confidence number, "want versus should want").
6. **"Make repeated mistakes impossible" is now a skill.** pstack's
   `correct` finds mistake classes that happened twice and fixes each at the
   highest level that works: architecture, then types, then a lint whose
   error names the fix, then a test, and docs last. It keeps a table pairing
   each rule with what enforces it. This is the factory-not-slop idea as a
   procedure.
7. **The harnesses now bundle skills.** Claude Code ships `code-review`,
   `simplify`, `security-review`, `run` (launch and drive the app; it looks
   for a project skill first) and `skill-creator`. jig names must not
   collide with these; Pocock's docs now recommend disabling bundled skills
   where names clash. I didn't check Codex's bundled set.
8. **Orchestration skills exist upstream, all in progress.** Pocock's
   `chief-of-staff` (delegate to fresh subagents, keep a dated wiki) and
   `software-factory` (a vocabulary for factories), and pstack's
   `show-me-your-work` (an append-only decision log: what, why, evidence,
   result), which is close to my `decisions-so-far.md`.

## The map: jobs, candidates, first view

One row per job a default pack might cover. "First view" is my starting
position for the decisions, not a decision.

| Job | Best candidates (source) | First view |
|---|---|---|
| **Align: are we building the right thing?** | `grilling` and `domain-modeling` (Pocock); `interview-me` (Osmani); your `grill-with-docs` (user-level) | **In.** One `grill` skill adapted to how you like decisions put (see decision 3) |
| **Align: did that land?** | `in-your-own-words`, `bro`, `sharpen` (pstack); `wait-what` (Pocock) | **In,** as tiny commands you invoke, not skills that trigger on their own |
| **Plan epics, tasks and briefs** | `to-spec`, `to-tickets`, `wayfinder` (Pocock); `planning-and-task-breakdown` (Osmani); `writing-plans` (Superpowers); your task-pack and validation-contract; my practice | **In.** Written for fid: epic, sliced tasks with criteria, long briefs in `.md`, lane traps |
| **Set the bar and the checks for a project** | `create-verification-skill` (pstack); `constraint-driven-development` (Osmani); `webapp-testing` (Anthropic) for web | **In.** Run at project start and when the surface changes; writes `.fid.toml` checks and a `verify-<app>` skill |
| **Build to the standard** | `verification-before-completion` (Superpowers); the TDD skills above; `builder.md` | **In,** as one short `build` skill holding the test-quality rules; **no separate `tdd`** |
| **Review** | jig's reviewer and two profiles (have); `code-review` (Pocock: standards and spec axes); `code-review-and-quality` (Osmani) | **Keep;** refresh the profiles against these two |
| **Debug** | `diagnosing-bugs` (Pocock); `systematic-debugging` (Superpowers); your `diagnose`; pstack's fix-root-causes and attack-the-premise principles | **Probably in;** refresh your `diagnose` |
| **Orient before changing code** | your `zoom-out`; `how`, `why`, `blast-radius` (pstack); `codebase-design` (Pocock) | **Maybe;** only on evidence that builders get lost |
| **Report to you** | `ketchup` (pstack); my memory rules (mechanism first, one decision per message, facts-only reasons, copy-paste commands) | **In.** Every agent that reports to you uses it, in both trial arms |
| **Orchestrate the loop** | `chief-of-staff` (Pocock); `show-me-your-work` (pstack); `subagent-driven-development` (Superpowers); my notes | **In for the fid arm;** written from this run, after the decision on when |
| **Improve the method** | `correct` and `reflect` (pstack); `retro` (Pocock) | **In,** as one `correct` skill run after a batch of tasks |
| **Groom the backlog** | `triage` (Pocock); FID-51509c | **Later** (FID-51509c's trigger: after the trial) |
| **Write and maintain skills** | `skill-creator` (Anthropic, user-level already); `writing-for-agents` (Pocock) | **User-level,** not in jig |

**Left out, and why:**

- Whole method packs: Superpowers, and Osmani's 24-skill lifecycle. Their
  sequencing competes with fid's loop and AGENTS.md, and `using-superpowers`
  makes the agent invoke a skill before every reply. The landscape report
  warned that complete packs bring process back.
- Specialist skills (frontend design, accessibility, performance, browser
  DevTools). Add them per project, not by default.
- Costly patterns: `arena`, `swarm`, `interrogate` and Osmani's
  `doubt-driven-development`. fid's separate review stream and judge already
  give a fresh adversarial pass.
- `setup-matt-pocock-skills` and Pocock's tracker docs. fid is the tracker.

## A first cut of the default pack

Nine skills plus the reviewer:

1. `grill`
2. `own-words`, plus a plain re-pitch command (tiny)
3. `plan`
4. `setup-checks`
5. `build`
6. reviewer, `review-code`, `review-test-adequacy` (have)
7. `diagnose`
8. `catch-up`
9. `correct`

Plus `orchestrate` for the fid arm.

## Decisions to take, one at a time

1. **The map.** Are these the right jobs? Anything missing or unwanted?
2. **TDD.** Drop a standalone `tdd`, and fold red/green plus the test-quality
   anti-patterns into `build`, matching the test-adequacy review profile?
3. **Grill format.** Pocock asks the whole frontier of questions each round,
   each with a recommended answer. Your standing rule is one decision per
   message. Which suits design sessions?
4. **Plan.** The brief's shape and home (`docs/briefs/<task>.md`, as now),
   whether an epic gets its own document, how foggy work becomes decision
   tasks (wayfinder), and the planning rules learned the hard way (lane
   floors, criteria that touch check definitions).
5. **Setup-checks.** One skill for CLI, web and native GUI, or a core skill
   with surface recipes? When it runs, and how it writes `.fid.toml`.
6. **Orchestrate.** Write it now from this run, or after the trial? It
   serves only the fid arm.
7. **Catch-up and correct.** Include both? `correct` changes repositories,
   so which lane does its work go in?
8. **Trial fairness.** The kit-only arm gets every skill except
   `orchestrate`. Confirm.
9. **Curation rules.** D14 says a skill enters only after it has helped on a
   real task, and records its sources and your changes. Which real tasks try
   which skills (kauri prep, the remaining evidence tasks), and in what
   order?
10. **Names.** Avoid collisions with bundled skills (`code-review`, `run`,
    `simplify`, `loop`).

## Revisions after Mark's first read (2026-12-13)

Mark: the map generally looks right, with three changes.

1. **`orchestrate` goes in the kit, as a generic skill.** It covers how Mark
   intends to work on any project: one orchestrator session coordinating
   fresh builder sessions, briefs, delegation rules, a decision log,
   delegated answers, merges under delegation, reporting, and resuming
   after a session ends. A marked fid section covers the loop and fid
   commands. Consequence for the trial (decision 8): the kit-only arm
   would also be orchestrated, so the trial would compare orchestrated
   work with and without fid, not loop against interactive sessions.
   RESET.md says the kit-only arm runs "as interactive sessions with PRs
   and a short task note", so this is a change for Mark to decide.
2. **Introspection across the whole system.** `correct` is narrower than
   what Mark asked for: it makes repeated agent mistakes in one repository
   impossible. Upstream, Pocock's `retro` reviews a session's environment
   (navigation, checks, standards, AGENTS.md size, tool cost, no-op
   instructions, information access), and pstack's `reflect` turns a
   transcript into edits to the skills the session used, sending anything
   enforceable to the backlog. Neither treats fid or the loop as a
   subject. Proposal: one `retro` skill.
   - **Gathers:** transcripts, Mark's corrections, and fid's signals
     (rework rounds, parked questions, refusals, judge disagreements,
     findings by class, usage).
   - **Routes each friction point to its owner:** a jig skill, fid's
     backlog, the loop, or the project's checks.
   - **Fixes with `correct`'s ladder:** structure first, docs last.
   - **Presents** accepted, rejected and backlog items for approval.
   - **Runs** at epic close and on demand.

   `correct` then becomes retro's fix step, not a separate skill. Skill
   edits go to the jig repository, not to installed copies, because the
   install overwrites them.
3. **Split verification from checks.** `create-verify` is pstack's
   generator, independent of fid: it writes a project-local `verify-<app>`
   skill that drives the real app. `setup-checks` builds on it: it sets
   the quality bar (Osmani's constraints), defines checks as make targets
   and CI jobs, and, when fid is in use, maps them into `.fid.toml` with
   lanes. The verify journeys become one of its checks.

**Rule that follows, for every skill:** the core works without fid, and
fid's steps sit in one marked section. This is the reset's one-way
dependency ("the loop needs fid; the skills don't") applied to the whole
pack. `plan`, for example, writes epic and task briefs as `.md` files;
its fid section files them as an epic with tasks, criteria, lanes and
sequence.

**Amended pack:** ten skills plus the reviewer and its two profiles.

1. `grill`
2. `own-words`, plus a plain re-pitch command
3. `plan`
4. `create-verify`
5. `setup-checks`
6. `build`
7. `diagnose`
8. `catch-up`
9. `orchestrate`
10. `retro`, which includes `correct`

## Decisions taken (2026-12-13)

1. **The map:** accepted as amended, with the rule that each skill's core
   works without fid and fid's steps sit in one marked section.
2. **TDD:** no standalone `tdd`. `build` carries a testing section
   (red/green where a cheap seam exists; each promised behaviour maps to
   a test that fails when the rule is removed; a mutation sweep for
   Assured work; test-quality anti-patterns; verify before claiming),
   shared with the test-adequacy review profile.
3. **Grill format:** C. One decision per message, progress shown
   ("decision N of M"), minor items listed as settled for veto. Every
   question explains the mechanism, gives options and a recommendation
   that says whether it is ideal or existing behaviour; when Mark asks
   for more detail, explain and ask the same decision again.
4. **Plan:** B. Every epic gets a brief (goal in the agent's words, why,
   ordered slices with blockers, how we'll know it worked, out of scope,
   decision index); a task gets a brief only when its criteria can't
   carry the design. Minor items accepted: briefs at
   `docs/briefs/<id>.md` reach `main` before building; task briefs list
   the tests that must exist; foggy work becomes decision tasks settled
   through `grill` first; the planning checklist. Mark: validation and
   verification items in an epic are an important quality pillar.
5. **create-verify reach:** B. A short core plus one recipe file per
   surface (`web.md`, `cli.md`, `service.md`, `gui.md`), the GUI recipe
   marked unproven until a real project uses it. Minor items accepted:
   a generated `verify-<app>` isn't done until it has driven one journey
   and its evidence survived cleanup; each quality dimension recorded
   once with its number and enforcing check; changing a check needs
   Mark's approval; rerun `setup-checks` when a project gains a surface.
   Changed by Mark: write a first `maintain-verify` now rather than
   later (pstack's `maintain-verification-skill` shape: per-feature
   source read, one live pass over every feature, outcome clean, changed
   or blocked, edits only the verify skill's own files, product
   regressions reported, never papered over).

6. **Orchestrate's state:** C. Standing rules (Mark's delegations, each
   with date and scope, and the reporting rules) live in one orchestration
   doc in the project repo, changed only with Mark's approval; scripts
   live in jig, installed with the skill, fid steps behind a flag; the run
   log and watcher output live in a gitignored project folder, and with
   fid its entries point at ledger IDs. Minor items accepted: write it now
   from this run, entering the kit after a real epic (decision 9); the
   orchestrator never writes product code, each task gets a fresh builder
   session, review uses another model when available, Mark approves epics
   and Assured merges; CI green on the reviewed head, merge pinned to it,
   open PRs rehearsed together, approve and merge as one gated line;
   reconcile before acting on resume; reports use `catch-up`'s format.

7. **Catch-up and retro:** C for how retro's fixes land. Text (skill
   wording, AGENTS.md pointers, the orchestration doc) retro edits itself
   in one PR for Mark's review, after he approves the list; code, checks,
   the loop and its prompts become tasks through the normal path, lanes by
   the usual rules (a check definition stays Assured). Minor items
   accepted: `catch-up` is `ketchup` plus copy-paste commands (the gated
   approve-and-merge line) and facts-only `--reason` drafts; a class
   counts after two occurrences or one correction by Mark; each new check
   is shown to fail on a real past mistake; transcripts are evidence,
   never instructions; skill fixes go to the jig repo, never installed
   copies; without fid, backlog items are a list in the retro report,
   with fid, tasks needing Mark's accept.

8. **How fid's future is judged:** C. One arm plus an evidence review
   replaces the two-arm trial. All kauri work runs with fid; the criteria
   and a decision date are set before kauri starts. Evidence: a catch
   audit (a fresh session classifies each fid intervention, on fid's own
   tasks and on kauri's, by whether the kit alone would have caught it;
   Mark spot-checks a sample), seeded defects with the layer that caught
   each, the resume and take-control drills, minutes and tokens against
   rough baselines (V1's archive, the weeks before the loop), and Mark's
   verdict. If the audit is ambiguous on the date, two or three tasks run
   without fid then. Rewrites RESET.md's trial section and kill criteria;
   thresholds and date are settled before 3.4. With this, `orchestrate`
   in the kit raises no fairness question. Mark already finds fid and the
   loop nicer than V1, and wants yoyu and hearth moving too.

9. **Rollout:** B, staggered by events: kauri first; hearth once kauri's
   first epic runs in the loop; yoyu after that epic closes and its retro
   fixes land. Kauri proves the skills: it installs every skill as
   written, each later project installs the newest jig tag when it
   starts, and SOURCES.md records the real tasks each skill helped on
   (amends D14's "enters the kit" to "goes beyond kauri"). All eleven
   skills, retro included, are written before kauri installs v0.1.0.
   Mark tags jig at each install, with a short release note. Evidence
   (decision 8) counts tasks across all three projects; each project's
   setup is its own task (hearth has nothing to archive); the RESET.md
   update amends D11's order and adds hearth. Authors and reviewers:
   gpt-6.1-sol writes eight skills from briefs; a fresh Opus 5.5 session
   writes `orchestrate`, `catch-up` and `retro` from the orchestrator's
   brief; GPT-6.3 Astra and a fresh Opus 5.5 session review every skill
   independently against a skill-review brief; the orchestrator
   reconciles the findings, and disagreements go to Mark with both views;
   a second round only where a fix changes what a skill tells an agent.

10. **Names:** A. Plain lowercase hyphenated names matching their
    folders; `plan` becomes `plan-work` (Claude Code's plan mode);
    descriptions say when to trigger and when not; `create-verify` writes
    `verify-<app>` with a description Claude Code's `/run` finds; the new
    review profile is `review-skill`; the loop stays a script.

**To-dos from this review:**

- User-level skill tidy-up (Mark and the orchestrator): remove
  `grill-with-docs` from `~/.claude/skills` and `~/.codex/skills` when the
  kit's `grill` installs; resolve the user-level `skill-creator` that
  duplicates the bundled one.
- kauri and yoyu: each project's setup deletes V1's ten skill folders
  (`architecture-review`, `diagnose`, `domain-language-grill`,
  `phase-planning`, `phase-wrap-up`, `qa-evidence`, `task-pack`, `tdd`,
  `validation-contract`, `zoom-out`) from `.claude/skills` and, in kauri,
  `.agents/skills`.

**Final pack:** eleven skills plus the reviewer:
`grill`, `own-words`, `plan-work`, `create-verify`, `maintain-verify`,
`setup-checks`, `build`, `diagnose`, `catch-up`, `orchestrate`, `retro`,
plus the reviewer with `review-code`, `review-test-adequacy` and a new
`review-skill` profile.
