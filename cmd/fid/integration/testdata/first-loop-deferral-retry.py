"""Inject one deferral refusal and perform a real plan change during backoff."""
import json
import os
from pathlib import Path
import pty
import runpy
import subprocess
import sys
import time
from unittest.mock import patch

state = Path(os.environ["FIRST_LOOP_STATE"])
loop_script = Path(os.environ["FIRST_LOOP_SCRIPT"])
fid = os.environ["LOOP_FID"]
task = os.environ["FIRST_LOOP_TASK"]
backlog = os.environ["LOOP_BACKLOG_EPIC"]
run = subprocess.run
sleep = time.sleep
refused = False
backoff = False


def execute(argv, *args, **kwargs):
    global refused
    # The loop snapshots the configured executable at launch. Inject into
    # its active fid command while keeping the operator's original path for
    # the independent person's actions during backoff.
    if argv[:4] == [os.environ["LOOP_FID"], "--json", "finding", "defer"] and not refused:
        refused = True
        error = {"contract_version": "fid-cli.v2", "operation": "finding.defer",
                 "ok": False, "error": {"code": "lock-unavailable", "retryable": True}}
        return subprocess.CompletedProcess(argv, 4, "", json.dumps(error))
    return run(argv, *args, **kwargs)


def wait(delay):
    global backoff
    if refused and not backoff:
        backoff = True
        assert delay == 1, delay
        (state / "deferral-backoff").touch()
        if os.environ["FIRST_LOOP_RETRY_MOVE"] == "move":
            run([fid, "--json", "issue", "move", task, "--epic", backlog,
                 "--actor", "human:mark", "--reason", "Regroup during backoff",
                 "--idempotency-key", "move-during-backoff"], check=True, capture_output=True)
            master, slave = pty.openpty()
            try:
                os.write(master, (backlog + "\n").encode())
                run([fid, "--json", "epic", "approve", backlog,
                     "--actor", "human:mark", "--reason", "Approve moved work",
                     "--idempotency-key", "approve-during-backoff"],
                    stdin=slave, stderr=slave, stdout=subprocess.PIPE, check=True, timeout=10)
            finally:
                os.close(slave)
                os.close(master)
            shown = run([fid, "--json", "show", backlog], check=True, capture_output=True, text=True)
            approval = json.loads(shown.stdout)["result"]["epic_approval"]
            assert approval["state"] == "current", approval
            (state / "moved-approval").write_text(approval["decision_id"])
        return
    sleep(delay)


sys.path.insert(0, str(loop_script.parent))
with patch.object(subprocess, "run", execute), patch.object(time, "sleep", wait):
    runpy.run_path(str(loop_script), run_name="__main__")
