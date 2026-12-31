"""Admission for the loop and its agents' direct fid calls."""
import contextlib
import fcntl
import json
import os
import re
from pathlib import Path
import select
import shlex
import sys
import tempfile
import threading
import uuid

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
    # Cobra accepts both persistent and check-specific flags before the command.
    remaining = iter(args)
    for arg in remaining:
        flag, equals, _ = arg.partition("=")
        if flag in ("--project", "--hold", "--actor", "--idempotency-key"):
            if not equals:
                next(remaining, None)
        elif flag in ("--json", "--help", "-h"):
            continue
        elif arg == "--":
            return next(remaining, None) == "check"
        else:
            return arg == "check"
    return False


def check_ordinary_history(journal):
    # An unverified executable is allowed only for ordinary history. Read
    # canonical event types for every invocation, including agent calls and
    # retries, in case an approval was recorded during the loop's lifetime.
    refusal = "a pre-approved epic requires an accepted fid executable; inspect the installation record"
    try:
        files = [path for path in Path(journal).iterdir()
                 if re.fullmatch(r"(?:[0-9]{4}-[0-9]{2}-[0-9]{2}|[0-9]{8}|[+-][0-9]{7})\.jsonl", path.name)
                 and not path.is_dir()]
        seen_event = False
        for path in files:
            with path.open(encoding="utf-8") as source:
                for line in source:
                    if not line.strip():
                        continue
                    event_type = json.loads(line)["event_type"]
                    if not isinstance(event_type, str) or not event_type:
                        raise ValueError("missing event type")
                    seen_event = True
                    if event_type == "epic.pre-approve":
                        # Even a withdrawn run can have an unfinished merge.
                        # Leave interpretation of run history to accepted fid.
                        raise RuntimeError(refusal)
        if not seen_event:
            raise ValueError("no journal events")
    except (OSError, ValueError, KeyError, TypeError) as error:
        raise RuntimeError(f"{refusal}; cannot establish ordinary journal history: {error}") from error


@contextlib.contextmanager
def builder_fid(launch, executable, settings, *, base, ordinary_journal=None):
    # Snapshot the running loop's guard into the private launch checkout.
    # Task edits cannot change this session's guard.
    helper = launch / ".git/fid-disk-space.py"
    helper.write_bytes(GUARD_SOURCE)
    launcher = launch / ".git/guarded-fid"
    # Allocate the channel before starting the agent, in the launch
    # directory but outside its sandbox-protected .git. FIFO traffic uses
    # kernel buffers, so a depleted filesystem cannot erase a refusal.
    with tempfile.TemporaryDirectory(prefix="fid-disk-", dir=launch) as directory:
        requests, replies = (Path(directory) / name for name in ("requests", "replies"))
        os.mkfifo(requests, 0o600)
        os.mkfifo(replies, 0o600)
        command = [sys.executable, "-E", "-s", str(helper), executable, str(requests), str(replies),
                   str(ordinary_journal) if ordinary_journal is not None else ""]
        launcher.write_text("#!/bin/sh\nexec " + shlex.join(command) + ' "$@"\n', encoding="utf-8")
        launcher.chmod(0o700)
        with disk_check_server(requests, replies, settings, base):
            yield str(launcher)


@contextlib.contextmanager
def disk_check_server(requests, replies, settings, base):
    with contextlib.ExitStack() as stack:
        # Keep both ends open until the agent exits. No child inherits
        # descriptors, so the agent may launch checks from a fresh shell.
        request_pipe = stack.enter_context(
            os.fdopen(os.open(requests, os.O_RDWR | os.O_NONBLOCK), "rb", buffering=0))
        reply_pipe = stack.enter_context(
            os.fdopen(os.open(replies, os.O_RDWR | os.O_NONBLOCK), "wb", buffering=0))
        finished, failures = threading.Event(), []
        thread = threading.Thread(target=serve_disk_checks,
                                  args=(request_pipe, reply_pipe, settings, base, finished, failures))
        thread.start()
        try:
            yield
        finally:
            finished.set()
            thread.join()
            if failures:
                # Even a builder that ignores a refusal and returns success
                # must take the loop's interruption path.
                raise failures[0]


def serve_disk_checks(request_pipe, reply_pipe, settings, base, finished, failures):
    request_fd, reply_fd = request_pipe.fileno(), reply_pipe.fileno()
    try:
        while not finished.is_set():
            if not select.select([request_fd], [], [], 0.1)[0]:
                continue
            # Each request is one atomic write of a 32-byte UUID.
            request = os.read(request_fd, 32).decode("ascii")
            if not failures:
                try:
                    check_disk_space(settings, base=base)
                except LowDiskSpace as error:
                    failures.append(error)
            reason = str(failures[0]) if failures else ""
            reply = json.dumps([request, reason]).encode("ascii") + b"\n"
            # A caller may exit without reading its reply. Keep shutdown
            # interruptible even if such a reply fills the pipe.
            while reply and not finished.is_set():
                if select.select([], [reply_fd], [], 0.1)[1]:
                    reply = reply[os.write(reply_fd, reply):]
    except Exception as error:
        failures.append(RuntimeError(f"builder disk-space guard failed: {error}"))
    finally:
        # Closing the reply writer wakes a caller even if the server fails.
        request_pipe.close()
        reply_pipe.close()


def request_disk_check(requests, replies):
    with contextlib.ExitStack() as stack:
        request_fd = os.open(requests, os.O_WRONLY | os.O_NONBLOCK)
        stack.callback(os.close, request_fd)
        # Concurrent checks must not read each other's replies. A dead
        # caller releases its lock; its abandoned reply carries its own ID.
        fcntl.flock(request_fd, fcntl.LOCK_EX)
        reply_fd = os.open(replies, os.O_RDONLY | os.O_NONBLOCK)
        os.set_blocking(reply_fd, True)
        response = stack.enter_context(os.fdopen(reply_fd, "rb"))
        request = uuid.uuid4().hex
        os.write(request_fd, request.encode("ascii"))
        for line in response:
            try:
                identity, reason = json.loads(line)
            except (ValueError, TypeError):
                # A dead caller may have read only part of its reply.
                continue
            if identity == request:
                return reason
        raise RuntimeError("builder disk-space guard closed before replying")


def guarded_fid(executable, requests, replies, ordinary_journal, *args):
    if is_check(args):
        try:
            reason = request_disk_check(requests, replies)
        except (OSError, RuntimeError) as error:
            sys.exit(f"builder disk-space guard unavailable: {error}")
        if reason:
            sys.exit(reason)
    if ordinary_journal:
        try:
            check_ordinary_history(ordinary_journal)
        except RuntimeError as error:
            sys.exit(str(error))
    os.execvp(executable, [executable, *args])


if __name__ == "__main__":
    guarded_fid(*sys.argv[1:])
