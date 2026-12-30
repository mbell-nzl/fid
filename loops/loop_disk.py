"""Free-space admission for the loop and its builders' direct fid checks."""
import contextlib
import json
import os
from pathlib import Path
import shlex
import sys

# Retain the code loaded by the loop at startup for later builder sessions,
# even when the source checkout is itself a task worktree.
GUARD_SOURCE = Path(__file__).read_bytes()


class LowDiskSpace(RuntimeError):
    pass


def disk_space_settings():
    raw = os.getenv("LOOP_DISK_SPACE")
    if not raw:
        return []
    try:
        settings = json.loads(raw)
    except ValueError as error:
        raise ValueError(f"LOOP_DISK_SPACE must be a JSON array: {error}") from error
    if not isinstance(settings, list):
        raise ValueError("LOOP_DISK_SPACE must be a JSON array")
    for index, setting in enumerate(settings, 1):
        if (not isinstance(setting, dict) or set(setting) != {"path", "warn_gib", "stop_gib"}
                or not isinstance(setting["path"], str) or not setting["path"] or "\0" in setting["path"]):
            raise ValueError(f"LOOP_DISK_SPACE entry {index} needs a nonempty path, warn_gib and stop_gib")
        warn, stop = setting["warn_gib"], setting["stop_gib"]
        if type(warn) is not int or type(stop) is not int or not 0 <= stop <= warn:
            raise ValueError(f"LOOP_DISK_SPACE entry {index} needs integer GiB levels with 0 <= stop_gib <= warn_gib")
    return settings


def check_disk_space(settings=None, *, base=None):
    gib = 2**30
    stops = []
    if settings is None:
        settings = disk_space_settings()
    for setting in settings:
        path, warn, stop = setting["path"], setting["warn_gib"], setting["stop_gib"]
        try:
            stat = os.statvfs(path if base is None else os.path.join(base, path))
        except OSError as error:
            print(f"disk space unreadable: {path!r}: {error}", file=sys.stderr, flush=True)
            continue
        free = stat.f_bavail * stat.f_frsize
        available = f"{free / gib:.2f} GiB ({free:,} bytes) free"
        if free < stop * gib:
            stops.append(f"{path!r}: {available}, below stop level {stop} GiB")
        elif free < warn * gib:
            print(f"disk space warning: {path!r}: {available}, below warning level {warn} GiB",
                  file=sys.stderr, flush=True)
    if stops:
        raise LowDiskSpace("low disk space: " + ". ".join(stops) + ". Free space and restart the loop.")


def is_check(args):
    # fid accepts its persistent flags before or after the command.
    remaining = iter(args)
    for arg in remaining:
        if arg == "--project":
            next(remaining, None)
        elif arg == "--json" or arg.startswith(("--json=", "--project=")):
            continue
        elif arg == "--":
            return next(remaining, None) == "check"
        else:
            return arg == "check"
    return False


def builder_fid(launch, output, executable, settings, *, base):
    # Snapshot the running loop's guard into the private launch checkout
    # before starting the agent. Task edits cannot change this session's guard.
    helper = launch / ".git/fid-disk-space.py"
    helper.write_bytes(GUARD_SOURCE)
    (output / "disk-diagnostics").touch()
    launcher = launch / ".git/guarded-fid"
    command = [sys.executable, str(helper), executable, str(base),
               str(output), json.dumps(settings)]
    launcher.write_text("#!/bin/sh\nexec " + shlex.join(command) + ' "$@"\n', encoding="utf-8")
    launcher.chmod(0o700)
    return str(launcher)


def guarded_fid(executable, base, output, settings, *args):
    if is_check(args):
        output = Path(output)
        stopped = output / "disk-stop"
        if stopped.exists():
            sys.exit(stopped.read_text(encoding="utf-8"))
        try:
            # Keep warnings out of fid's JSON reply, including a retryable
            # refusal on stderr. The loop relays the diagnostics to its stderr.
            with (output / "disk-diagnostics").open("a", encoding="utf-8") as diagnostics:
                with contextlib.redirect_stderr(diagnostics):
                    check_disk_space(json.loads(settings), base=base)
        except LowDiskSpace as error:
            stopped.write_text(str(error), encoding="utf-8")
            sys.exit(str(error))
    os.execvp(executable, [executable, *args])


def relay_diagnostics(diagnostics):
    if diagnostics is not None:
        messages = diagnostics.read()
        if messages:
            print(messages, end="", file=sys.stderr, flush=True)


def finish_builder_guard(output, diagnostics):
    relay_diagnostics(diagnostics)
    stopped = output / "disk-stop"
    if stopped.exists():
        # The builder may have handled the command failure itself. The
        # interruption still belongs to the loop, even on a successful exit.
        raise LowDiskSpace(stopped.read_text(encoding="utf-8"))


if __name__ == "__main__":
    guarded_fid(*sys.argv[1:])
