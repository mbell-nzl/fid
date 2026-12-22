# Epic: quality layers — mixed models, wider test review, rules that match practice

Status: approved by Mark in fid, 2026-12-22T07:43:22Z. This file is the spec
for the epic's new tasks.

## Goal

Close the gaps found while mapping fid's quality layers on 2026-12-22, without
adding a gate.

## Why

- The builder, both reviewers and the judge all run on `gpt-6.1-sol`, so they
  share blind spots. Once #257 lands, the judge is the last reader before a
  Routine or Standard merge.
- Test-adequacy review runs only when test files change, so code changed with
  no test gets no dedicated pass.
- RESET.md says Mark reads Assured diffs in full (he seldom does), and the
  decisions record describes an agent hook that isn't in the Claude or Codex
  settings checked on 2026-12-22.
- 3 of 23 closed epics had a validation.

## Tasks

| Task | What | Lane |
|---|---|---|
| FID-e81d1f | Rules match practice, and the recipe for reviewing the first ten automatic merges | Standard (Routine paths, raised: it changes how work is done) |
| FID-3ad9d1 | Test-adequacy review for production code; the loop, its merge gate and its prompts become Assured paths (Mark, 2026-12-22) | Assured (`.fid.toml`) |
| FID-c07753 | Port jig v0.1.2's separate-reviewer settings (existing task; Mark moved it here) | Assured (raised: it changes the loop) |
| FID-9e866e | The map in fid's docs; blocked by FID-e81d1f and FID-3ad9d1, and built after #257 merges | Standard (raised) |

## Models (approved by Mark with the epic, 2026-12-22; he added the builder change the same day)

| Role | Today | New | Fallback |
|---|---|---|---|
| Builder and fixer | `openai/gpt-6.1-sol` | `openai/gpt-6.2-sol` | `openai/gpt-6.1-sol` |
| Primary review | `openai/gpt-6.1-sol` | `openai/gpt-6.3-astra`, effort high as in kauri | `openai/gpt-6.1-sol` |
| Separate review | `openai/gpt-6.1-sol` | `openai/gpt-6.2-sol` | `openai/gpt-6.1-sol` |
| Judge | `openai/gpt-6.1-sol` | `claude/claude-opus-5-6` | `openai/gpt-6.3-astra` |

- Until FID-c07753 merges, both review streams share `LOOP_REVIEWER_*`.
- `gpt-6.2-sol` had two reviews of 1.9b flagged by OpenAI's filter on
  2026-11-21. A flagged run, build or review, falls back to `gpt-6.1-sol`.
- The builder and the separate reviewer share a model. Mark chose to keep it that
  way for now (2026-12-22).
- This replaces Mark's 2026-12-16 rule (no Opus sessions besides the
  orchestrator) for the judge only.

## The orchestrator's steps (not builder tasks)

1. Trial the Claude judge before using it live, on an isolated ledger copy.
   Prove that it can read the whole diff, run a focused probe, write
   `LOOP_REVIEW` outside the worktree, leave the tree clean, and have its
   round and usage recorded. `loops/README.md`'s example has no permission flags
   and an old model, so expect to add them. Claude won't have the network-free
   Codex sandbox, so deny `gh`, `git push` and web tools in the command. Put the
   proven command in this brief before FID-e81d1f is built.
2. Set `LOOP_JUDGE_COMMAND`, `_MODEL`, `_ACTOR` (`agent:opus-judge`) and `_USAGE`
   in `loop-run.sh` while no review or judge hold is live. Do it before the
   first Routine or Standard task that could merge automatically.
3. Set `LOOP_BUILDER_MODEL` between tasks, with no build hold live or kept for
   rework. Set the primary and separate reviewers once FID-c07753 is on main and the
   loop is restarted.
4. Read each of the first ten automatic merges and log it (validation V2).

## The Claude judge's command (proven 2026-12-22)

The orchestrator's trial ran the live `loops/loop.py` on an isolated clone, with
the ledger restored to just before FID-e3a6c9's judge call and `gh` stubbed.
Opus read the whole diff, ran Go and Python probes, wrote `LOOP_REVIEW`, and left
the head and tree unchanged. fid recorded its sealed round and its usage. It
took about two minutes and called MERGE, as the live judge had.

```sh
export LOOP_JUDGE_ACTOR='agent:opus-judge'
export LOOP_JUDGE_MODEL='claude/claude-opus-5-6'
export LOOP_JUDGE_USAGE='claude'
export LOOP_JUDGE_COMMAND='claude -p --model {model} --effort high --output-format stream-json --verbose --restricted --strict-mcp-config --disable-slash-commands --no-session-persistence --permission-mode dontAsk --tools Bash,Read,Grep,Glob --settings /path/to/judge-settings.json --add-dir {output_dir}'
```

`judge-settings.json`, with `/path/to/fid` standing for the main checkout:

```json
{
  "autoMemoryEnabled": false,
  "env": {
    "GH_TOKEN": "denied-in-judge",
    "GOFLAGS": "-mod=readonly",
    "GOPROXY": "off",
    "GOCACHE": "/path/to/fid/.gocache",
    "GOMODCACHE": "/path/to/fid/.gomodcache",
    "GOPATH": "/path/to/fid/.gopath",
    "PYTHONDONTWRITEBYTECODE": "1"
  },
  "permissions": {
    "allow": [
      "Read",
      "Grep",
      "Glob",
      "Bash"
    ],
    "deny": [
      "WebFetch",
      "WebSearch",
      "Bash(gh *)",
      "Bash(git push *)"
    ]
  },
  "sandbox": {
    "enabled": true,
    "failIfUnavailable": true,
    "allowUnsandboxedCommands": false,
    "excludedCommands": [],
    "filesystem": {
      "allowWrite": [
        "/path/to/fid/.gocache"
      ],
      "denyRead": [
        "~/.ssh",
        "~/.config/gh",
        "~/.codex",
        "~/.claude"
      ],
      "denyWrite": [
        "/path/to/fid/.git/fid",
        "/path/to/fid/.git/refs",
        "/path/to/fid/.git/objects",
        "/path/to/fid/.git/hooks",
        "/path/to/fid/.git/logs",
        "/path/to/fid/.git/config",
        "/path/to/fid/.git/packed-refs",
        "/path/to/fid/.git/HEAD",
        "/path/to/fid/.git/index"
      ]
    },
    "network": {
      "allowedDomains": [],
      "strictAllowlist": true
    }
  }
}
```

What the trial showed:

- Command deny rules are only a first layer: `git -C . push` got past
  `Bash(git push *)`. The sandbox's network block is what stopped a push and
  `gh` from reaching GitHub.
- On Linux and WSL2 the sandbox needs `bubblewrap` and `socat`.
  `failIfUnavailable` stops the judge if either is missing, so it never runs
  unsandboxed.
- In a linked worktree, Claude's sandbox makes the shared `.git` directory
  writable, including fid's ledger. `denyWrite` closes that.
- `--restricted` ignores user and project settings and refuses the Write tool
  inside `.git`, where the loop keeps `LOOP_REVIEW`. The judge writes that file
  from the shell instead, so Write is left out of `--tools`.
- The full trial kept the Write tool and had no `denyWrite` list. Both changes
  were then checked with a small model in a throwaway linked worktree.

## How we'll know it worked

- V1, `check:loop-selftest`: the loop refuses unsafe merges.
- V2, human, `docs/recipes/automatic-merge-review.md` (written by FID-e81d1f): ten
  automatic merges read, none with a serious defect. The epic stays open until then.

This also covers the auto-merge epic, FID-9e21d6, which has no validation of
its own. Its approval is left alone.

## Out of scope

- A gate before automatic merges, an agent hook, or a fid refusal for epics
  without validations.
- Running integration tests in CI. #157's cause (missing `when_changed` paths) is fixed.
- jig and kauri.

## Diagram source for FID-9e866e

As the flow will be once #257 has merged; check it against main when building.

```mermaid
flowchart TD
  idea([Idea]) --> grill[Grill: settle the design]
  grill --> plan[Plan: tasks, acceptance criteria, lanes, epic validations]
  plan --> epic{{MARK: approve the epic}}
  epic --> build[Builder: test first, one task, one PR]
  build -. blocked .-> ask{{MARK or orchestrator: answer the question}}
  ask -.-> build
  build --> check[fid check: format, lint, test, build, integration]
  check --> lane{Lane, raised by changed paths}
  lane -->|Routine, tests changed| ta[Test-adequacy review]
  lane -->|Routine, docs only| judge
  lane -->|Standard| code[Code and test-adequacy review]
  lane -->|Assured| acode[Code and test-adequacy review]
  acode --> sep[Separate review]
  ta --> judge[Merge judge: MERGE or HOLD]
  code --> judge
  sep --> judge
  ta -. changes .-> build
  code -. changes .-> build
  acode -. changes .-> build
  sep -. changes .-> build
  judge --> ci[GitHub CI: quality]
  ci -->|Routine, Standard| merge[Loop merges if fid allows it, the judge says MERGE and CI is green]
  ci -->|Assured| orch[Orchestrator's look and short report]
  orch -. sends back .-> build
  orch --> approve{{MARK: approve and merge}}
  merge --> done[Main CI, then fid done]
  approve --> done
  done --> close{{MARK: run validations, close the epic}}
  close --> retro[Retro]
  classDef mark fill:#f7e463,stroke:#151a00,color:#151a00
  class epic,ask,approve,close mark
```
