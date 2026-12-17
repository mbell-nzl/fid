# Brief: FID-48ab73, refuse a sequence the epic's scheduling forbids before writing (Standard)

The orchestrator found this on 2026-12-18 while filing epic FID-78f082, the
CLI polish epic, and added it there. Mark approves it with that epic. The
task has no RESET row, so commits use the footer `Refs: RESET FID-48ab73`.
fid's loop builds and reviews it. Where this brief and the repo disagree,
park with the question rather than guess.

## Why

The orchestrator ran, under a prioritised epic:

```sh
fid --json issue create --kind task --epic FID-78f082 --sequence 1 \
  --priority 2 --lane standard --title "…" --idempotency-key <key> \
  --actor agent:orchestrator
```

fid refused, but with the database trigger's text:

```json
{"category":"invalid-input","code":"invalid-argument",
 "details":{"allowed":["accepted issue.create input"],"argument":"request","value":null},
 "message":"project event \"EVT-20261217-000008\": insert into issues: constraint failed: issues: task under prioritised epic must not have sequence (1811)"}
```

Nothing was written: the journal has no such event. The rule is right. The
refusal should name the argument, say why and say what to do.

## What to build

- **Check before writing.** `fid issue create` checks the sequence against
  the epic's scheduling before it writes, for both cases the trigger in
  `migrations/0046_baseline.up.sql` refuses: a task under a prioritised
  epic, and a task outside any epic. It refuses with `invalid-argument`,
  argument `sequence`, the value given, and a message such as "a task under
  prioritised epic FID-… takes a priority, not a sequence; drop --sequence"
  or "a task outside an epic has no sequence; drop --sequence or add
  --epic". Text and JSON follow the existing refusal conventions.
- **Other writes.** Find any other write that can reach the same trigger,
  for example `fid issue move` taking a sequenced task into a prioritised
  epic. Make each refuse the same way before writing. If fid offers no way
  for the caller to comply, say so in the PR and park with the question
  before building.
- **Tests.** Run this reproduction and check the new refusal in text and
  JSON, and that the journal gains no event.

## Leave alone

Migrations, including the trigger, which stays as the backstop. No Assured
path changes.
