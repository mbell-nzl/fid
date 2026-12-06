"""V9: exercise the process boundary with isolated git, fid, gh and agents."""
import json
import os
from pathlib import Path
import shlex
import subprocess
import sys
import tempfile
import unittest
from unittest import mock
import contextlib
import io
import loop

SOURCE = Path(__file__).resolve().parent
ANSWER_SCENARIOS = ("answers-missing", "answers-invalid", "answer-refused", "answer-wrong-operation", "answer-missing-field", "answer-before-check", "answer-other-actor")
DISPOSITION_SCENARIOS = ("review-mixed", "review-closed", "review-open", "review-empty", "review-omitted", "review-unknown")
JUDGE_SCENARIOS = ("judge", "judge-pr-failure", "judge-pr-invalid")
READY_TASKS = {
    "FID-in-merge": ("merge", "FID-epic", True),
    "FID-in-approval": ("approval", "FID-epic", True),
    "FID-out-merge": ("merge", "FID-other", True),
    "FID-out-approval": ("approval", "FID-other", True),
    "FID-no-epic": ("merge", None, True),
    "FID-reviewed": ("review", "FID-epic", True),
    "FID-already-ready": ("merge", "FID-epic", False),
}
JUDGE_PR = {
    "url": "https://github.com/test/project/pull/17", "title": "Judge PR fixture",
    "body": "PR body with `evidence`\nSecond line.",
    "comments": [{"author": {"login": "mark"}, "body": "PR comment: check the evidence."}],
    "reviews": [{"author": {"login": "reviewer"}, "body": "PR review: verified.", "state": "APPROVED"}],
    "headRefName": "reset-test-task", "headRefOid": "a" * 40,
    "baseRefName": "main", "baseRefOid": "b" * 40,
}


def reviewer_input(scenario):
    dispositions = [{"finding_id": finding_id, "disposition": disposition, "reason": "Verified `" + finding_id + "`."}
                    for finding_id, disposition in (("RND-123abc-1", "resolved"),
                                                    ("RND-123abc-2", "not-applicable"),
                                                    ("RND-123abc-3", "open"),
                                                    ("RND-123abc-4", "resolved"),
                                                    ("RND-123abc-5", "not-applicable"),
                                                    ("RND-123abc-6", "open"))]
    selected = {"review-mixed": dispositions, "review-closed": dispositions[:3],
                "review-open": dispositions[3:], "review-empty": [], "review-omitted": [],
                "review-unknown": [{"finding_id": "RND-ffffff-1", "disposition": "resolved", "reason": "Unknown finding."}]}
    result = {"reviewer": {"actor": "agent:sol-reviewer", "model": "openai/gpt-6.1-sol", "session_id": "test"},
              "stream": "primary", "profiles": ["code"], "verdict": "APPROVE", "purpose": "Test dispositions",
              "verification": "Focused tests passed.", "findings": [
                  {"profile": "code", "severity": "minor", "summary": "New finding", "location": None,
                   "evidence": "New evidence", "fix": "New fix"}]}
    if scenario != "review-omitted":
        result["dispositions"] = selected[scenario]
    return result


def stub(name):
    root = Path(os.environ["STUB_ROOT"])
    scenario = os.environ["STUB_SCENARIO"]
    args = sys.argv[2:]
    with (root / "calls").open("a") as log:
        log.write(json.dumps([name, str(Path.cwd()), args]) + "\n")
    if name == "agent":
        if args == ["--version"]:
            if os.getenv("STUB_VERSION_FAILURE") == "1":
                sys.exit(2)
            print("codex-cli 0.172.0")
            return
        assert os.environ["LOOP_FID"], "agent needs the loop's fid executable"
        print(json.dumps({"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":2,"reasoning_output_tokens":0}}), flush=True)
        print("stderr diagnostic", file=sys.stderr)
        if scenario == "judge":
            context=json.loads(Path(os.environ["LOOP_CONTEXT"]).read_text())
            assert os.environ["LOOP_ACTOR"]=="agent:sol-judge"
            assert context["receipts"]["issue"]["id"]=="FID-123abc"
            assert context["pr"] == {**JUDGE_PR, "headRefOid": context["work"]["review"]["handoff"]["head"]}
            assert json.dumps(context) in sys.stdin.read(), "judge needs the PR snapshot in its prompt too"
            assert "judge sentinel" not in Path(os.environ["LOOP_CONTEXT"]).read_text()
            Path(os.environ["LOOP_REVIEW"]).write_text(json.dumps({"stream":"judge","verdict":"HOLD"}))
            return
        if scenario in DISPOSITION_SCENARIOS:
            Path(os.environ["LOOP_REVIEW"]).write_text(json.dumps(reviewer_input(scenario)))
            (root / "review-output").touch()
            return
        import time
        if scenario == "slow-heartbeat":
            deadline = time.monotonic() + 3
            while not (root / "renewing").exists() and time.monotonic() < deadline:
                time.sleep(0.01)
            assert (root / "renewing").exists(), "renewal did not start"
            sys.exit(42)
        time.sleep(0.2)
        Path(os.environ["LOOP_REPORT"]).write_text("Report\n")
        if scenario in ANSWER_SCENARIOS and scenario != "answers-missing":
            Path(os.environ["LOOP_ANSWERS"]).write_text("{bad-json" if scenario == "answers-invalid" else
                json.dumps([{"finding_id": "RND-123abc-1", "answer": "Fixed in `abc123`."}]))
        return
    if name == "gh":
        if scenario.startswith("ready-"):
            task = args[2].rsplit("/", 1)[1]
            marker = root / ("ready-" + task)
            if args[:2] == ["pr", "view"]:
                print(json.dumps({"isDraft": READY_TASKS[task][2] and not marker.exists()}))
            elif args[:2] == ["pr", "ready"]:
                assert READY_TASKS[task][2] and not marker.exists(), "PR is already ready"
                marker.touch()
            else:
                raise AssertionError(args)
            return
        if scenario in JUDGE_SCENARIOS:
            assert args[:6] == ["pr", "view", JUDGE_PR["url"], "--repo", "test/project", "--json"], args
            assert set(args[6].split(",")) == set(JUDGE_PR), args
            if scenario == "judge-pr-failure":
                print("PR snapshot unavailable", file=sys.stderr)
                sys.exit(1)
            if scenario == "judge-pr-invalid":
                print("{bad-json")
                return
            head = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
            print(json.dumps({**JUDGE_PR, "headRefOid": head}))
            return
        print("https://github.com/test/project/pull/1")
        return
    assert args.pop(0) == "--json", args
    command = args[0]
    operation = {"next": "next.claim" if "--claim" in args else "next.get",
                 "done": "task.done", "start": "task.start", "epic":"epic.validation.verify",
                 "heartbeat": "hold.heartbeat", "park": "hold.park",
                 "show": "issue.show", "status": "project.status", "backup": "project.backup",
                 "review": "review." + (args[1] if command == "review" else ""), "usage": "usage.record", "finding": "finding." + (args[1] if command == "finding" else ""), "check": "check.execute"}[command]
    result = {}
    if command == "next":
        kind = "new" if scenario in ("heartbeat", "missing-nested", "slow-heartbeat", "claim-no-hold", "work-no-task", "park-failure", "backup-failure", "initial-heartbeat") else "none"
        if scenario in ANSWER_SCENARIOS and Path.cwd().name == "build":
            kind = "rework"
        if scenario in JUDGE_SCENARIOS and Path.cwd().name != "build" and not (root / "judged").exists():
            kind="judge"
        if scenario in DISPOSITION_SCENARIOS and Path.cwd().name != "build" and not (root / "reviewed").exists():
            kind = "review"
        if scenario == "role-change":
            kind = "new" if "--claim" in args or Path.cwd().name == "build" else "review"
        result = {"kind": kind, "task": {"id": "FID-123abc"} if kind in ("new", "rework") else None,
                  "hold": {"id": "HLD-123abc"} if kind in ("new", "rework") and "--claim" in args else None,
                  "waiting": {"kind": "waiting-for-you"} if kind == "none" else None, "answer": None}
        if kind in ("review", "judge"):
            result["task"] = {"id": "FID-123abc"}
            result["review"] = {"handoff": {"id": "HOF-123abc", "head": "unused", "base": "unused", "pr": "unused"},
                                "stream": "judge" if kind=="judge" else "primary", "required_profiles": ["merge"] if kind=="judge" else ["code"]}
            if kind=="judge" or scenario in DISPOSITION_SCENARIOS:
                result["review"]["handoff"]["head"]=subprocess.check_output(["git","rev-parse","HEAD"],text=True).strip()
                result["review"]["handoff"]["pr"]=JUDGE_PR["url"]
                if "--claim" in args:result["hold"]={"id":"RCL-123abc"}
        if scenario == "none-task":
            result["task"] = {"id": "FID-123abc"}
        if scenario == "none-hold":
            result["hold"] = {"id": "HLD-123abc"}
        if scenario == "work-no-task":
            result["task"] = None
        if scenario == "claim-no-hold" and "--claim" in args:
            result["hold"] = None
        if scenario == "unknown":
            result["kind"] = "future-work"
        if scenario == "unknown-wait":
            result["waiting"] = {"kind": "future-wait"}
        if scenario == "missing":
            del result["answer"]
        if scenario == "missing-nested":
            result["task"] = {}
    if command == "done":
        result = {"outcomes": [{"task_id": "FID-123abc", "status": "waiting", "refusal": {"code": "done-not-merged"}},
                               {"task_id": "FID-456abc", "status": "completed", "completion": {"task_id": "FID-456abc"}},
                               {"task_id": "FID-789abc", "status": "refused", "refusal": {"code": "done-open-major"}},
                               {"task_id": "FID-abcdef", "status": "github-unavailable", "refusal": {"code": "github-unavailable"}}]}
        if scenario == "unknown-done":
            result["outcomes"][0]["status"] = "future-outcome"
    if command == "show":
        result = {"issue": {"id": "FID-123abc", "parent_id": None, "title": "Test task", "spec_md_path": None, "acceptance_criteria": []}, "handoff": None,
                  "checks": [{"name": "test", "required": True, "satisfied": False}]}
        if scenario.startswith("ready-"):
            task = args[1]
            result["issue"].update(id=task, parent_id=READY_TASKS[task][1])
            result["handoff"] = {"pr": "https://github.com/test/project/pull/" + task}
    if command == "status":
        result = {"needs_you": []}
        if scenario == "epic-verify":
            result["needs_you"] = [{"kind":"epic-validation-verify","subject":{"type":"epic","id":epic}} for epic in ("FID-epic","FID-epic","FID-other")]
        if scenario.startswith("ready-"):
            result["needs_you"] = [{"kind": kind, "subject": {"type": "task", "id": task}}
                                   for task, (kind, _, _) in READY_TASKS.items()]
    if command == "epic":
        result = {"epic_id":args[3],"checks":[{"id":"EVR-123abc","validation_id":"V1","outcome":"failed","commit":"a"*40}]}
    if command == "review":
        result = {"task_id": "FID-123abc", "rounds": []}
        if scenario in DISPOSITION_SCENARIOS:
            # These findings close after context is read, while the reviewer runs.
            findings = [{"id": f"RND-123abc-{i}", "profile": "code", "severity": "minor", "summary": "Earlier finding",
                         "location": None, "evidence": "Evidence", "fix": "Fix", "open": i > 3 or not (root / "review-output").exists()}
                        for i in range(1, 7)]
            result["rounds"] = [{"id": "RND-123abc", "handoff_id": "HOF-123abc", "stream": "primary", "profiles": ["code"],
                                 "verdict": "APPROVE", "current": False, "findings": findings}]
        if scenario in ANSWER_SCENARIOS:
            finding = {"id": "RND-123abc-1", "profile": "code", "severity": "major", "summary": "Retry", "location": None,
                       "evidence": "Missing retry", "fix": "Cover retry", "open": True}
            if scenario == "answer-other-actor":
                finding["responses"] = [{"actor": "human:mark", "text": "Please fix this."}]
            result["rounds"] = [{"id": "RND-123abc", "handoff_id": "HOF-123abc", "stream": "primary", "profiles": ["code"],
                                 "verdict": "CHANGES", "current": True, "findings": [finding]}]
        if args[1]=="record":
            assert scenario == "judge" or scenario in DISPOSITION_SCENARIOS
            review_input = json.loads(Path(args[args.index("--input") + 1]).read_text())
            with (root / "calls").open("a") as log:
                log.write(json.dumps(["review-input", str(Path.cwd()), review_input]) + "\n")
            if scenario in DISPOSITION_SCENARIOS:
                known = {f["id"]: f for f in findings}
                if any(d["finding_id"] not in known or not known[d["finding_id"]]["open"] for d in review_input.get("dispositions", [])):
                    print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                                      "error": {"code": "invalid-argument", "retryable": False}}), file=sys.stderr)
                    sys.exit(2)
            (root / ("judged" if scenario == "judge" else "reviewed")).touch()
            result={"round":{"id":"RND-456def","task_id":"FID-123abc","handoff_id":"HOF-123abc","stream":review_input["stream"],"profiles":["merge"] if scenario=="judge" else ["code"],"verdict":"","findings":[],"sealed":True}}
    if command == "finding":
        result = {"response": {"id": "FRS-123abc", "finding_id": "RND-123abc-1", "task_id": "FID-123abc", "handoff_id": "HOF-123abc",
                               "actor": "agent:sol-builder", "text": "Fixed in `abc123`.", "at": "2026-11-28T00:00:00Z"}}
        if scenario == "answer-wrong-operation":
            operation = "finding.defer"
        if scenario == "answer-missing-field":
            del result["response"]["text"]
    if command == "check" or command == "finding" and scenario == "answer-refused":
        print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                          "error": {"code": "check-probe-stopped" if command == "check" else "invalid-argument", "retryable": False}}), file=sys.stderr)
        sys.exit(4)
    if command == "usage":
        if os.getenv("STUB_USAGE_FAILURE") == "1":
            print(json.dumps({"contract_version":"fid-cli.v2", "operation":operation, "ok":False, "error":{"code":"invalid-argument", "retryable":False}}), file=sys.stderr)
            sys.exit(2)
        stdout = Path(args[args.index("--tool-output") + 1]).read_text()
        assert "stderr diagnostic" not in stdout
        assert json.loads(stdout)["type"] == "turn.completed"
        if os.getenv("STUB_VERSION_FAILURE") != "1":
            assert args[args.index("--tool-version") + 1] == "codex-cli 0.172.0"
        result = {"usage": {"id":"USG-123abc", "task_id":"FID-123abc", "hold_id":"HLD-123abc", "actor":"agent:sol-builder", "model":"openai/sol", "role":"build", "stream":"", "format":"codex", "counts":{"uncached_input":10,"cache_read":0,"cache_write":0,"output":2,"reasoning":0,"total":12}, "models":{}, "reported":[], "input_digest":"sha256:"+"a"*64, "parser_revision":"codex/1", "tool_version":"codex-cli 0.172.0", "version_source":"caller", "recorded_at":"2026-11-25T00:00:00Z"}}
    if command == "start":
        result = {"task_id": "FID-123abc", "hold_id": "HLD-123abc", "status": "in_progress"}
    if command == "park":
        result = {"task_id": "FID-123abc", "hold_id": "HLD-123abc", "mode": "interrupted", "kept_for_worktree": True, "reason": "failure"}
    if command == "backup":
        result = {"backup": {"outcome": "pushed"}}
    if (scenario in ("park-failure", "backup-failure") and command == "heartbeat" or
            scenario == "park-failure" and command == "park" or
            scenario == "backup-failure" and command == "backup"):
        print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                          "error": {"code": command + "-probe-failed", "retryable": False}}), file=sys.stderr)
        sys.exit(4)
    if command == "heartbeat":
        count = root / "heartbeats"
        if count.exists() and scenario == "slow-heartbeat":
            import time
            (root / "renewing").touch()
            time.sleep(0.3)
            with (root / "calls").open("a") as log:
                log.write(json.dumps(["heartbeat-finished", str(Path.cwd()), []]) + "\n")
        elif count.exists():
            print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                              "error": {"code": "hold-not-current", "retryable": False}}), file=sys.stderr)
            sys.exit(4)
        count.touch()
        result = {"task_id": "FID-123abc", "hold_id": "HLD-123abc", "last_heartbeat_at": "2026-11-25T00:00:00Z",
                  "expires_at": "2026-11-25T01:00:00Z", "heartbeat_interval_seconds": 300 if scenario in ANSWER_SCENARIOS or scenario in DISPOSITION_SCENARIOS or scenario in JUDGE_SCENARIOS else 0.01}
    if command == "next" and scenario in ("empty", "malformed"):
        print("" if scenario == "empty" else "{bad-json")
        return
    if command == "next" and scenario == "wrong-operation" and "--claim" not in args:
        operation = "next.claim"
    if command == "done" and scenario == "empty-done":
        return
    if scenario == "nonzero":
        print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                          "error": {"code": "internal-error", "retryable": False}}), file=sys.stderr)
        sys.exit(7)
    if command == "next" and scenario == "result-null":
        result = None
    reply = {"contract_version": "fid-cli.future" if scenario == "version" else "fid-cli.v2",
             "ok": scenario != "false-ok", "operation": operation, "result": result}
    print(json.dumps(reply), file=sys.stderr if scenario == "nonzero-success" else sys.stdout)
    if scenario == "nonzero-success":
        sys.exit(7)


class Selftest(unittest.TestCase):
    def test_review_dispositions(self):
        for scenario in DISPOSITION_SCENARIOS:
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario, usage="none")
                expected = reviewer_input(scenario)
                dropped = [d["finding_id"] for d in expected.get("dispositions", [])
                           if d["finding_id"] in ("RND-123abc-1", "RND-123abc-2", "RND-123abc-3")]
                if dropped:
                    expected["dispositions"] = [d for d in expected["dispositions"] if d["finding_id"] not in dropped]
                recorded = [c[2] for c in calls if c[0] == "review-input"]
                self.assertEqual(recorded, [expected], result.stderr)
                if scenario == "review-unknown":
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn("invalid-argument", result.stderr)
                else:
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertIn("none:", result.stdout)
                self.assertEqual([line for line in result.stdout.splitlines() if line.startswith("dropped disposition")],
                                 [f"dropped disposition of closed finding: {finding_id}" for finding_id in dropped])

    def test_review_context_findings(self):
        findings = []
        for finding_id, severity, opened in (("RND-123abc-1", "major", False),
                                             ("RND-123abc-2", "minor", True),
                                             ("RND-123abc-3", "major", True),
                                             ("RND-456def-1", "nit", False),
                                             ("RND-123abc-4", "minor", False),
                                             ("RND-123abc-5", "nit", True),
                                             ("RND-123abc-6", "nit", False)):
            findings.append({"id": finding_id, "profile": "code", "severity": severity, "open": opened,
                             "summary": "summary:" + finding_id, "location": None,
                             "evidence": "evidence:" + finding_id, "fix": "fix:" + finding_id,
                             "responses": [{"actor": "agent:builder", "text": "response:" + finding_id}]})
        reviews = {"task_id": "FID-123abc", "rounds": [
            {"id": "RND-123abc", "stream": "primary", "current": False,
             "purpose": "primary round sentinel", "findings": [f for f in findings if f["id"].startswith("RND-123abc-")]},
            {"id": "RND-456def", "stream": "separate", "current": False,
             "purpose": "separate round sentinel", "findings": [findings[3]]}]}
        reply = {"kind": "review", "task": {"id": "FID-123abc"}, "hold": {"id": "RCL-123abc"},
                 "review": {"stream": "primary", "required_profiles": ["code"], "findings": findings,
                            "handoff": {"id": "HOF-123abc", "head": "unused", "base": "unused", "pr": "unused"}}}
        shown = {"issue": {"id": "FID-123abc", "spec_md_path": None}, "handoff": None}
        def fid_reply(cwd, command, *args):
            return json.loads(json.dumps({"show": shown, "review": reviews,
                                          "heartbeat": {"heartbeat_interval_seconds": 300}}[command]))
        real_run = loop.run
        def run_reply(cwd, *args):
            if args[0] == "gh":
                self.assertEqual(role, "judge")
                self.assertEqual(args[:3], ("gh", "pr", "view"))
                self.assertEqual(args[3], work["review"]["handoff"]["pr"])
                return json.dumps(JUDGE_PR)
            return real_run(cwd, *args)

        with tempfile.TemporaryDirectory(prefix="fid-loop-context-") as tmp:
            root = Path(tmp)
            isolated = {"XDG_CONFIG_HOME": str(root / "config"), "XDG_CACHE_HOME": str(root / "cache")}
            subprocess.run(["git", "init", "-q", "--template=", "-b", "main", str(root)],
                           env={**os.environ, **isolated}, check=True)
            child = root / "agent.py"
            child.write_text('import os, pathlib, sys\n'
                             'if sys.argv[1:] == ["--version"]: print("stub-agent 1")\n'
                             'else: pathlib.Path(os.environ["LOOP_REPORT"]).write_text(sys.stdin.read())\n')
            for role, stream in (("reviewer", "separate"), ("reviewer", "primary"),
                                 ("judge", "judge"), ("builder", "primary")):
                with self.subTest(role=role, stream=stream):
                    work = json.loads(json.dumps(reply))
                    work["review"]["stream"] = stream
                    work["kind"] = "judge" if role == "judge" else "rework" if role == "builder" else "review"
                    output = root / (role + "-" + stream)
                    output.mkdir()
                    env = {"LOOP_" + role.upper() + "_COMMAND": shlex.join([sys.executable, str(child)]),
                           "LOOP_" + role.upper() + "_USAGE": "none", **isolated}
                    original_work = json.dumps(work)
                    with mock.patch.object(loop, "fid", side_effect=fid_reply), mock.patch.object(loop, "run", side_effect=run_reply), mock.patch.dict(os.environ, env):
                        context = loop.agent(root, role, "agent:test", "openai/test", work, output)
                    saved = json.loads((output / "context.json").read_text())
                    prompt = (output / "prompt.md").read_text()
                    self.assertEqual(context, saved)
                    self.assertEqual(prompt, (output / "report.md").read_text())
                    self.assertIn(json.dumps(saved), prompt)
                    self.assertEqual(json.dumps(work), original_work, "context must not mutate the next reply")
                    expected = [findings[2], findings[3]] if stream == "separate" else findings
                    self.assertEqual(saved["work"]["review"]["findings"], expected)
                    for finding in findings:
                        for value in (finding["summary"], finding["evidence"], finding["fix"], finding["responses"][0]["text"]):
                            if finding in expected:
                                self.assertIn(value, prompt)
                            else:
                                self.assertNotIn(value, prompt)
                    if stream == "separate":
                        self.assertEqual(saved["reviews"]["rounds"], [reviews["rounds"][1]])
                        self.assertNotIn("primary round sentinel", prompt)
                    else:
                        self.assertEqual(saved["reviews"], reviews)
                        self.assertEqual(saved["work"], work)
                    if role == "judge":
                        self.assertEqual(saved["receipts"], shown)
                        self.assertEqual(saved["pr"], JUDGE_PR)
                    else:
                        self.assertNotIn("pr", saved)

    def test_retryable_refusals(self):
        failure = {"contract_version":"fid-cli.v2", "operation":"task.start", "ok":False,
                   "error":{"code":"lock-unavailable", "retryable":True}}
        success = {"contract_version":"fid-cli.v2", "operation":"task.start", "ok":True,
                   "result":{"task_id":"FID-123abc", "hold_id":"HLD-123abc", "status":"in_progress"}}
        args = ("start", "--hold", "HLD-123abc", "--idempotency-key", "same-key")
        malformed_errors = {"missing-code": {"retryable": True},
                            "missing-retryable": {"code": "lock-unavailable"},
                            "null-error": None, "string-error": "lock-unavailable",
                            "list-error": [], "boolean-error": True, "number-error": 4}
        for field, values in (("code", (None, 4, True, [], {})),
                              ("retryable", (None, 0, 1, "true", [], {}))):
            for value in values:
                malformed_errors[f"{field}={value!r}"] = {**failure["error"], field: value}
        for scenario in ("success", "persistent", "nonretryable", "wrong-contract", "wrong-operation",
                         "missing-error", *malformed_errors):
            with self.subTest(scenario=scenario):
                envelope = json.loads(json.dumps(failure))
                if scenario == "nonretryable": envelope["error"]["retryable"] = False
                if scenario == "wrong-contract": envelope["contract_version"] = "fid-cli.future"
                if scenario == "wrong-operation": envelope["operation"] = "task.done"
                if scenario == "missing-error": del envelope["error"]
                if scenario in malformed_errors: envelope["error"] = malformed_errors[scenario]
                now, delays, calls = [0], [], []
                def execute(argv, **kwargs):
                    calls.append(argv)
                    self.assertLessEqual(len(calls), 16, "retry stop bound")
                    ok = scenario != "persistent" and len(calls) == (4 if scenario == "success" else 2)
                    return subprocess.CompletedProcess(argv, 0 if ok else 4,
                        json.dumps(success) if ok else "", "" if ok else json.dumps(envelope))
                def sleep(delay):
                    delays.append(delay)
                    now[0] += delay
                output = io.StringIO()
                with mock.patch.object(loop.sp, "run", side_effect=execute), mock.patch.object(loop.time, "monotonic", side_effect=lambda:now[0]), mock.patch.object(loop.time, "sleep", side_effect=sleep), contextlib.redirect_stderr(output):
                    if scenario == "success":
                        self.assertEqual(loop.fid(".", *args), success["result"])
                    else:
                        with self.assertRaisesRegex(RuntimeError, "fid .*start"):
                            loop.fid(".", *args)
                if scenario == "success":
                    self.assertEqual(delays, [1,2,4])
                elif scenario == "persistent":
                    self.assertEqual(delays, [1,2,4,8,16,30,30,30,30,29])
                    self.assertEqual(sum(delays), 180)
                    self.assertIn("retry budget exhausted", output.getvalue())
                else:
                    self.assertEqual(delays, [])
                    self.assertEqual(len(calls), 1)
                self.assertTrue(all(call == calls[0] for call in calls))
                self.assertEqual(output.getvalue().count("retrying"), len(delays))

    def test_judge_role(self):
        result,calls=self.run_loop("judge",usage="none")
        self.assertEqual(result.returncode,0,result.stderr)
        claims=[c[2] for c in calls if c[0]=="fid" and "--claim" in c[2]]
        self.assertIn("agent:sol-judge",claims[0])
        pr_read = next(i for i, call in enumerate(calls) if call[0] == "gh")
        agent_launch = next(i for i, call in enumerate(calls) if call[0] == "agent")
        self.assertLess(pr_read, agent_launch)
        self.assertTrue(any(c[0]=="fid" and c[2][1:3]==["review","record"] for c in calls))
        self.assertFalse(any(c[0]=="fid" and c[2][1] in ("check","handoff","start","park") for c in calls))

    def test_judge_pr_failure(self):
        for scenario, diagnostic in (("judge-pr-failure", "PR snapshot unavailable"),
                                     ("judge-pr-invalid", "Expecting property name")):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario, usage="none")
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(diagnostic, result.stderr)
                self.assertTrue(any(c[0] == "gh" for c in calls))
                self.assertFalse(any(c[0] == "agent" for c in calls))
                self.assertFalse(any(c[0] == "fid" and c[2][1:3] == ["review", "record"] for c in calls))

    def test_judge_markdown_guidance(self):
        prompt = " ".join((SOURCE / "prompts/judge.md").read_text().split())
        for instruction in ("GitHub Markdown", "in every text field", "`backticks`", "whole diff", "MERGE", "HOLD", "shadow", "LOOP_REVIEW",
                            "context.pr", "GitHub is not reachable from your sandbox"):
            with self.subTest(instruction=instruction):
                self.assertIn(instruction, prompt)

    def test_reviewer_markdown_guidance(self):
        prompt = " ".join((SOURCE / "prompts/reviewer.md").read_text().split())
        for instruction in ("GitHub Markdown", "in every text field", "commands, file paths, test names, flags, identifiers and literal output",
                            "`backticks`", "short Markdown list", "one command per item with its result", "concise evidence"):
            with self.subTest(instruction=instruction):
                self.assertIn(instruction, prompt)

    def test_builder_check_guidance(self):
        prompt = " ".join((SOURCE / "prompts/builder.md").read_text().split())
        for instruction in ('targeted tests only', 'go test -run', 'internal/journal', 'cmd/fid', 'internal/export',
                            'Never run full suites', 'after the last commit',
                            '"$LOOP_FID" --json check --hold "$LOOP_HOLD" --actor "$LOOP_ACTOR"',
                            '--idempotency-key "$LOOP_SESSION-check-<n>"', 'attempts from 1',
                            'fix, commit and run it again', "each check's name, outcome and last output line",
                            'outside the task', 'exit nonzero', 'live ledger', 'own hold', 'waiting park'):
            with self.subTest(instruction=instruction):
                self.assertIn(instruction, prompt)
        self.assertNotIn("Run the repository's required checks", prompt)

    def test_builder_fid_default(self):
        result, calls = self.run_loop("answer-before-check", usage="none", default_fid=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("check-probe-stopped", result.stderr)
        self.assertTrue(any(c[0] == "fid" and c[2][1] == "check" for c in calls))

    def test_show_check_contract_guards(self):
        check = {"name": "test", "required": True, "satisfied": False}
        for missing in ("checks", "name", "required", "satisfied"):
            with self.subTest(missing=missing):
                result = {"issue": None, "handoff": None, "checks": [dict(check)]}
                if missing == "checks": del result[missing]
                else: del result["checks"][0][missing]
                reply = {"contract_version": "fid-cli.v2", "operation": "issue.show", "ok": True, "result": result}
                with mock.patch.object(loop.sp, "run", return_value=subprocess.CompletedProcess([], 0, json.dumps(reply), "")):
                    with self.assertRaisesRegex(RuntimeError, missing):
                        loop.fid(".", "show", "FID-123abc")

    def test_codex_usage_requires_json_at_startup(self):
        for role in ("BUILDER", "REVIEWER", "JUDGE"):
            for usage in ("codex", None):
                for command in ("agent", "agent --json=false", "agent --json-output", 'agent "text --json"'):
                    with self.subTest(role=role, usage=usage, command=command):
                        result, calls = self.run_loop("none", settings={
                            "LOOP_" + role + "_COMMAND": command,
                            "LOOP_" + role + "_USAGE": usage})
                        self.assertNotEqual(result.returncode, 0, result.stdout)
                        self.assertIn("loop stopped:", result.stderr)
                        self.assertIn("LOOP_" + role + "_COMMAND", result.stderr)
                        self.assertIn("LOOP_" + role + "_USAGE=codex", result.stderr)
                        self.assertIn("--json", result.stderr)
                        self.assertEqual(calls, [], "invalid settings must fail before fid, gh or agents run")

    def test_agent_usage_configuration_accepts_valid_commands(self):
        for role in ("BUILDER", "REVIEWER", "JUDGE"):
            for usage, command in (("codex", None), (None, None), ("codex", 'agent "--json"'),
                                   ("none", "agent"), ("claude", "agent --output-format json")):
                with self.subTest(role=role, usage=usage, command=command):
                    result, calls = self.run_loop("none", settings={
                        "LOOP_" + role + "_COMMAND": command,
                        "LOOP_" + role + "_USAGE": usage})
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertTrue(any(c[0] == "fid" and c[2][1] == "next" for c in calls))

    def run_loop(self, scenario, usage="codex", version_failure=False, usage_failure=False, default_fid=False, settings=None):
        with tempfile.TemporaryDirectory(prefix="fid-loop-selftest-") as tmp:
            root = Path(tmp) / "build"
            root.mkdir()
            subprocess.run(["git", "init", "-q", "--template=", "-b", "main", str(root)], check=True)
            subprocess.run(["git", "-C", str(root), "-c", "user.name=fid test", "-c", "user.email=fid@example.test",
                            "commit", "-qm", "fixture", "--allow-empty"], check=True)
            subprocess.run(["git", "-C", str(root), "update-ref", "refs/remotes/origin/main", "HEAD"], check=True)
            subprocess.run(["git", "-C", str(root), "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main"], check=True)
            if scenario in ANSWER_SCENARIOS:
                subprocess.run(["git", "-C", str(root), "switch", "-qc", "reset-test-task"], check=True)
            bin_dir = root / ".git" / "stubs"
            bin_dir.mkdir()
            for name in ("fid", "gh", "agent", "codex", "claude"):
                script = bin_dir / name
                script.write_text(f'#!/bin/sh\nexec python3 "{Path(__file__).resolve()}" {name} "$@"\n')
                script.chmod(0o700)
            env = {**os.environ, "PATH": str(bin_dir) + os.pathsep + os.environ["PATH"],
                   "STUB_ROOT": str(root / ".git"),
                   "LOOP_JUDGE_ACTOR": "agent:sol-judge", "LOOP_JUDGE_MODEL": "openai/gpt-6.1-sol",
                   "LOOP_BUILDER_USAGE": usage, "LOOP_REVIEWER_USAGE": usage, "LOOP_JUDGE_USAGE": "none",
                   "STUB_VERSION_FAILURE": str(int(version_failure)), "STUB_USAGE_FAILURE": str(int(usage_failure)), "STUB_SCENARIO": scenario, "LOOP_FID": str(bin_dir / "fid"),
                   "LOOP_BUILDER_COMMAND": shlex.join([str(bin_dir / "agent"), "--json"]), "LOOP_REVIEWER_COMMAND": shlex.join([str(bin_dir / "agent"), "--json"]), "LOOP_JUDGE_COMMAND": shlex.join([str(bin_dir / "agent"), "--json"]),
                   "LOOP_GH_REPO": "test/project", "XDG_CONFIG_HOME": str(root / "config")}
            env["LOOP_EPIC"] = ""
            if default_fid:
                del env["LOOP_FID"]
            if scenario == "same-actors":
                env["LOOP_REVIEWER_ACTOR"] = env["LOOP_BUILDER_ACTOR"] = "agent:same"
            if scenario == "epic":
                env["LOOP_EPIC"] = "FID-abcdef"
            if scenario in ("epic-verify", "ready-scoped"):
                env["LOOP_EPIC"] = "FID-epic"
            for key, value in (settings or {}).items():
                if value is None:
                    env.pop(key, None)
                else:
                    env[key] = value
            result = subprocess.run(["python3", str(SOURCE / "loop.py")], cwd=root, env=env,
                                    capture_output=True, text=True, timeout=15)
            calls_path = root / ".git" / "calls"
            calls = [json.loads(line) for line in calls_path.read_text().splitlines()] if calls_path.exists() else []
            return result, calls

    def test_finding_recording_guards(self):
        for scenario, diagnostic in (("answers-missing", "answers.json"), ("answers-invalid", "answers.json"),
                                     ("answer-refused", "invalid-argument"), ("answer-wrong-operation", "unexpected operation"),
                                     ("answer-missing-field", "text"), ("answer-before-check", "check-probe-stopped"),
                                     ("answer-other-actor", "check-probe-stopped")):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario, usage="none")
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(diagnostic, result.stderr)
                commands = [c[2][1] for c in calls if c[0] == "fid"]
                if scenario in ("answer-before-check", "answer-other-actor"):
                    self.assertLess(commands.index("finding"), commands.index("check"))
                else:
                    self.assertNotIn("check", commands)
                self.assertEqual(commands[-2:], ["park", "backup"])

    def test_guards(self):
        for scenario, diagnostic in (("version", "fid-cli.future"), ("unknown", "future-work"),
                                     ("unknown-wait", "future-wait"), ("empty", "empty"),
                                     ("malformed", "{bad-json"), ("missing", "answer"),
                                     ("wrong-operation", "operation"),
                                     ("missing-nested", "id"), ("empty-done", "empty"),
                                     ("nonzero", "internal-error"),
                                     ("heartbeat", "hold-not-current")):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn(diagnostic, result.stderr)
                if scenario == "heartbeat":
                    self.assertGreaterEqual(sum(c[0] == "fid" and "heartbeat" in c[2] for c in calls), 2)
                else:
                    self.assertFalse(any(c[0] == "agent" for c in calls))
                    if scenario != "empty-done":
                        self.assertEqual([c[2][1] for c in calls if c[0] == "fid"], ["next"])

    def test_usage_is_attempted_after_failed_agent_before_park(self):
        result, calls = self.run_loop("slow-heartbeat")
        self.assertNotEqual(result.returncode, 0)
        commands = [c[2][1] for c in calls if c[0] == "fid"]
        self.assertIn("usage", commands)
        self.assertLess(commands.index("usage"), commands.index("park"))
        usage = next(c[2] for c in calls if c[0] == "fid" and c[2][1] == "usage")
        self.assertEqual(usage[2], "record")
        self.assertIn("usage:", result.stdout)
        self.assertNotIn("usage record failed", result.stderr)
        self.assertEqual(usage[usage.index("--tool-version") + 1], "codex-cli 0.172.0")
        self.assertEqual(usage[usage.index("--hold") + 1], "HLD-123abc")
        self.assertEqual(usage[usage.index("--tool") + 1], "codex")

    def test_usage_none_version_failure_and_record_failure(self):
        result, calls = self.run_loop("slow-heartbeat", usage="none")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any(c[0] == "fid" and c[2][1] == "usage" for c in calls))
        result, calls = self.run_loop("slow-heartbeat", version_failure=True)
        usage = next(c[2] for c in calls if c[0] == "fid" and c[2][1] == "usage")
        self.assertNotIn("--tool-version", usage)
        self.assertIn("usage:", result.stdout)
        result, calls = self.run_loop("slow-heartbeat", usage_failure=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("usage record failed", result.stderr)
        self.assertIn("agent failed", result.stderr)
        self.assertEqual([c[2][1] for c in calls if c[0] == "fid"][-2:], ["park", "backup"])

    def test_epic_verify_once_and_in_scope(self):
        result, calls = self.run_loop("epic-verify")
        self.assertEqual(result.returncode, 0, result.stderr)
        attempts = [c for c in calls if c[0] == "fid" and "epic" in c[2]]
        self.assertEqual(len(attempts), 1, attempts)
        self.assertIn("FID-epic", attempts[0][2])
        self.assertIn("agent:sol-builder", attempts[0][2])
        self.assertIn("failed", result.stdout)

    def test_none_and_every_done_outcome(self):
        result, calls = self.run_loop("none")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("waiting-for-you", result.stdout)
        for status in ("waiting", "completed", "refused", "github-unavailable"):
            self.assertIn(status, result.stdout)
        self.assertEqual(sum(c[0] == "fid" and "done" in c[2] for c in calls), 2)
        self.assertFalse(any(c[0] == "agent" for c in calls))

    def test_transport_and_selection_guards(self):
        for scenario, diagnostic in (("nonzero-success", "exit 7"), ("false-ok", "command failure"),
                                     ("result-null", "result must be an object"),
                                     ("none-task", "missing task/hold"), ("none-hold", "missing task/hold"),
                                     ("work-no-task", "missing task/hold"), ("claim-no-hold", "missing task/hold"),
                                     ("unknown-done", "unknown done outcome"),
                                     ("same-actors", "actors must differ"), ("role-change", "work selection changed roles")):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn(diagnostic, result.stderr)
                self.assertFalse(any(c[0] == "agent" for c in calls))
                if scenario in ("nonzero-success", "false-ok", "result-null", "none-task", "none-hold", "work-no-task"):
                    self.assertIn("reply=", result.stderr)

    def test_epic_scopes_every_selection(self):
        result, calls = self.run_loop("epic")
        self.assertEqual(result.returncode, 0, result.stderr)
        selections = [c for c in calls if c[0] == "fid" and c[2][1] == "next"]
        self.assertEqual(len(selections), 4)
        self.assertEqual(len({c[1] for c in selections}), 2)
        for _, _, args in selections:
            self.assertIn("--epic", args)
            self.assertEqual(args[args.index("--epic") + 1], "FID-abcdef")

    def test_draft_readiness_scope_at_startup_and_idle(self):
        for scenario in ("ready-scoped", "ready-unscoped"):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario)
                self.assertEqual(result.returncode, 0, result.stderr)
                batches = [[]]
                for name, _, args in calls:
                    if name == "fid" and args[1] == "status":
                        batches.append([])
                    elif name == "gh":
                        batches[-1].append(args)
                expected = {task for task, (kind, epic, _) in READY_TASKS.items()
                            if kind in ("merge", "approval") and (scenario == "ready-unscoped" or epic == "FID-epic")}
                self.assertEqual(len(batches), 3, "startup and idle must both reconcile")
                for batch in batches[1:]:
                    viewed = {args[2].rsplit("/", 1)[1] for args in batch if args[:2] == ["pr", "view"]}
                    self.assertEqual(viewed, expected)
                    self.assertTrue(all(args[3:5] == ["--repo", "test/project"] for args in batch))
                readied = [args[2].rsplit("/", 1)[1] for args in batches[1] if args[:2] == ["pr", "ready"]]
                self.assertCountEqual(readied, expected - {"FID-already-ready"})
                self.assertFalse(any(args[:2] == ["pr", "ready"] for args in batches[2]), "idle must leave ready PRs alone")

    def test_heartbeat_finishes_before_parking(self):
        result, calls = self.run_loop("slow-heartbeat")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("agent failed", result.stderr)
        finished = next((i for i, c in enumerate(calls) if c[0] == "heartbeat-finished"), None)
        park = next((i for i, c in enumerate(calls) if c[0] == "fid" and c[2][1] == "park"), None)
        self.assertIsNotNone(finished, calls)
        self.assertIsNotNone(park, calls)
        self.assertLess(finished, park, calls)

    def test_failure_cleanup_reports_errors_and_attempts_backup(self):
        for scenario in ("park-failure", "backup-failure"):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("park/backup failed", result.stderr)
                self.assertIn(scenario.split("-")[0] + "-probe-failed", result.stderr)
                self.assertEqual([c[2][1] for c in calls if c[0] == "fid"][-2:], ["park", "backup"])

    def test_initial_heartbeat_precedes_agent(self):
        result, calls = self.run_loop("initial-heartbeat")
        names = [c[2][1] if c[0] == "fid" else c[0] for c in calls]
        self.assertIn("heartbeat", names)
        self.assertIn("agent", names)
        self.assertLess(names.index("heartbeat"), names.index("agent"), calls)


if __name__ == "__main__":
    if len(sys.argv) > 1 and sys.argv[1] in ("fid", "gh", "agent", "codex", "claude"):
        stub(sys.argv[1])
    else:
        unittest.main()
