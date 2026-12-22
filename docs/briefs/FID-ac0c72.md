# Brief: FID-ac0c72, install jig's skills in fid

jig's skills are installed in kauri, but fid's own repo never got them:
RESET 3.4–3.6 cover kauri, hearth and yoyu only. Mark asked for the install
on 2026-12-23.

One task, FID-610eb0 (Standard): run jig v0.1.2's `install.sh` on fid and
commit what it copies. The orchestrator runs it, because Codex's sandbox
keeps `.agents` and `.codex` read-only.

- `loops/` stays fid's own. The installer skips a `loops/` that exists, and
  FID-c07753 ports jig v0.1.2's loop changes separately.
- fid's `.gitignore` has `build/`, which would hide `.agents/skills/build/`.
  Exempt that folder, so later updates show new files there too.
- `AGENTS.md` points to the skills, and `RESET.md` records the install.

The epic needs no validation of its own: its one task's criteria can be
checked by comparing the installed files with jig's tag.
