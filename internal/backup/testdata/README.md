# Historical restore fixture

`schema-44.zip` is an unmodified export created and validated by fid built
at `21dccc00244f451529eef0e63f56122ba1b5c127` (projection schema 44), one
migration before the task's running schema 45. It holds three Events:
project initialization, a person's task creation and a label addition.
The archive SHA-256 is
`c9988a13a05910c827d0e8ff605a859df748605eb33c2225862933673ab215a8`.
It was generated with `go1.26.2 linux/amd64` on 2026-12-01.

To remake the fixture, run this from the repository root. Only temporary
repositories, user configuration and caches are given to the older binary;
it never opens this checkout's ledger or a backup target. Go continues to
use the caller's configured build and module caches. `-buildvcs=false` is
needed because `git archive` produces source without Git metadata.

```python
import json
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile

destination = Path.cwd() / "internal/backup/testdata/schema-44.zip"
pin = "21dccc00244f451529eef0e63f56122ba1b5c127"
with tempfile.TemporaryDirectory(prefix="fid-old-fixture-") as directory:
    base = Path(directory)
    source, project = base / "source", base / "project"
    source.mkdir()
    project.mkdir()
    tar_path = base / "source.tar"
    with tar_path.open("wb") as output:
        subprocess.run(["git", "archive", pin], stdout=output, check=True)
    with tarfile.open(tar_path) as archive:
        archive.extractall(source, filter="data")
    env = {key: value for key, value in os.environ.items()
           if not key.startswith("GIT_")}
    env.update(HOME=str(base / "home"),
               XDG_CONFIG_HOME=str(base / "config"),
               XDG_CACHE_HOME=str(base / "cache"),
               GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL="/dev/null")
    binary = base / "fid-old"
    subprocess.run(["go", "build", "-buildvcs=false", "-o", str(binary),
                    "./cmd/fid"], cwd=source, env=env, check=True)
    subprocess.run(["git", "init", "-q", "--template=", str(project)],
                   env=env, check=True)

    def fid(*args):
        return json.loads(subprocess.check_output(
            [str(binary), "--json", *args], cwd=project, env=env))

    for args in [
        ["init", "--prefix", "OLD"],
        ["issue", "create", "--kind", "task", "--title",
         "Written before epic validations", "--actor", "human:fixture",
         "--idempotency-key", "older-task"],
        ["label", "add", "restore", "--actor", "human:fixture",
         "--idempotency-key", "older-label"],
        ["export", "create", str(destination)],
        ["export", "validate", str(destination)],
    ]:
        result = fid(*args)
        if args[:2] == ["issue", "create"]:
            task_id = result["result"]["issue"]["id"]

    # A second real archive exposes the cap/replay compatibility conflict.
    with (project / ".fid.toml").open("a") as output:
        output.write("\n[checks.keep]\nrun=['true']\ntimeout='1m'\n"
                     "artifacts=['large']\n\n[lanes.standard]\nchecks=['keep']\n")
    (project / ".gitignore").write_text("large\n")

    def git(*args):
        subprocess.run(["git", *args], cwd=project, env=env, check=True)

    git("add", ".fid.toml", ".gitignore")
    git("-c", "user.name=fid fixture", "-c", "user.email=fixture@fid.invalid",
        "-c", "commit.gpgsign=false", "commit", "-qm", "Fixture policy")
    git("branch", "-M", "main")
    git("init", "--bare", "-q", "--template=", str(base / "policy.git"))
    git("remote", "add", "origin", str(base / "policy.git"))
    git("push", "-u", "origin", "main")  # Local temporary bare repository.
    git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
    with (project / "large").open("wb") as output:
        output.truncate((50 << 20) + 1)
    fid("issue", "update", task_id, "--lane", "standard", "--actor",
        "human:fixture", "--idempotency-key", "older-lane")
    claimed = fid("next", "--claim", "--actor", "agent:fixture",
                  "--model", "openai/fixture")
    hold_id = claimed["result"]["hold"]["id"]
    fid("start", "--hold", hold_id, "--actor", "agent:fixture",
        "--idempotency-key", "older-start")
    fid("check", "keep", "--hold", hold_id, "--actor", "agent:fixture",
        "--idempotency-key", "older-large-check")
    large_archive = destination.with_name("schema-44-large-artifact.zip")
    fid("export", "create", str(large_archive))
    fid("export", "validate", str(large_archive))
```

Remaking it generates fresh IDs and timestamps, so the ZIP digest changes.
The tests assert schema, Event count, historical task and replay behavior
instead of pinning those incidental bytes. Restore tests construct the v2
backup wrapper around these original members in local bare repositories.

`schema-44-large-artifact.zip` extends the original ledger with a standard
lane, policy snapshot, hold, task start and a successful check that kept a
52,428,801-byte sparse file. The older binary accepted and validated all
11 Events under schema 44's 64 MiB limit. Its archive SHA-256 is
`7125bc9e721d36cfe73cdd59aa6f0e344b160ff85dd8035e45da7ff28a079fd1`.
The compressed fixture is about 55 KiB.
`TestOlderArchiveKeepsHistoricallyValidArtifactOverNewRetentionCap` protects
its import, rebuild and re-export under today's schema. Capture now keeps
at most 50 MiB; canonical admission retains the historical 64 MiB ceiling
(answer `PDN-ad786d`).

## Immediately before the migration baseline

`schema-45.zip` was created and validated by fid built from the unmodified
commit `d07f036f6e4a025163ca00ae504b32c5ea34e8e6`, before RESET 3.2b,
with `go1.26.2 linux/amd64` on 2026-12-01. Its SHA-256 is
`b177fc7713fab0b3db841c0141e1557d588d603f2af44aedb689814959b20553`.
It has three Events: initialization, a person's task creation, and a label.

Use the temporary source/project and isolated environment recipe above,
with this pin and these commands to remake it:

```sh
fid-old --json init --prefix OLD
fid-old --json issue create --kind task --title 'Before the migration baseline' \
  --actor human:fixture --idempotency-key baseline-task
fid-old --json label add baseline --actor human:fixture --idempotency-key baseline-label
fid-old --json export create /absolute/temporary/schema-45.zip
fid-old --json export validate /absolute/temporary/schema-45.zip
```

Run each command in the temporary project, never in fid's checkout.
`TestRestorePreBaseline45BackupRebuildsAtBaseline` restores these original
members through a local temporary backup repository. The export upgrade
matrix also imports both schema 44 and schema 45 and checks a fresh rebuild.
The journal's committed projections and the larger public-journey fixture
are documented in `internal/journal/testdata/BASELINE.md` and
`internal/export/testdata/README.md`.
