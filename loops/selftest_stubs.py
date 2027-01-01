"""Small process stubs for the loop self-test; no test framework at startup."""
import json
import os
from pathlib import Path
import subprocess
import sys

ANSWER_SCENARIOS = ("answers-missing", "answers-invalid", "answer-refused", "answer-wrong-operation", "answer-missing-field", "answer-before-check", "answer-other-actor")
DISPOSITION_SCENARIOS = ("review-mixed", "review-closed", "review-open", "review-empty", "review-omitted", "review-unknown")
HEARTBEAT_SCENARIOS = ("heartbeat", "slow-heartbeat", "initial-heartbeat")
JUDGE_SCENARIOS = ("judge", "judge-pr-failure", "judge-pr-invalid", "ordinary-approval-during-judge",
                   "judge-swap-task", "judge-swap-handoff", "judge-swap-none", "judge-held",
                   "judge-wrong-actor", "judge-wrong-model", "judge-missing-actor", "judge-missing-model", "judge-missing-attribution")
REVIEW_SCENARIOS = ("review-streams", "review-held-primary", "review-held-separate", "ordinary-approval-during-review",
                    "review-swap-task", "review-swap-handoff", "review-swap-stream", "review-swap-to-primary", "review-swap-none",
                    "review-wrong-primary-actor", "review-wrong-primary-model", "review-wrong-separate-actor", "review-wrong-separate-model",
                    "review-missing-primary-actor", "review-missing-primary-model", "review-missing-primary-attribution",
                    "review-missing-separate-actor", "review-missing-separate-model", "review-missing-separate-attribution")
READY_TASKS = {
    "FID-in-merge": ("merge", "FID-epic", True),
    "FID-in-approval": ("approval", "FID-epic", True),
    "FID-out-merge": ("merge", "FID-other", True),
    "FID-out-approval": ("approval", "FID-other", True),
    "FID-no-epic": ("merge", None, True),
    "FID-reviewed": ("review", "FID-epic", True),
    "FID-already-ready": ("merge", "FID-epic", False),
}
MERGE_MISSING = ("automatic-merges-stopped", "assured-lane", "lane-changed", "policy-unavailable",
                 "auto-merge-disabled", "github-checks-not-configured", "reviews-not-approved",
                 "judge-not-merge", "merge-held", "base-not-current")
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


def log_event(root, name):
    with (root / "calls").open("a") as log:
        log.write(json.dumps([name, str(Path.cwd()), []]) + "\n")


def stub(name):
    root = Path(os.environ["STUB_ROOT"])
    scenario = os.environ["STUB_SCENARIO"]
    update_case = scenario.replace("-resume", "")
    late_merge_ci = scenario.startswith("ci-return-merge-gate")
    unchanged_rework = scenario.startswith("unchanged-rework-")
    rework_case = scenario.removeprefix("unchanged-rework-")
    args = sys.argv[2:]
    with (root / "calls").open("a") as log:
        log.write(json.dumps([name, str(Path.cwd()), args]) + "\n")
    if name == "git":
        if args[:1] == ["push"]:
            assert scenario.startswith(("default-behind", "ci-return", "unchanged-rework")), "tests never push"
            return
        if args[:2] == ["merge", "--no-edit"] and update_case == "default-behind-conflict":
            print("Merge conflict", file=sys.stderr)
            sys.exit(1)
        if args[:1] == ["fetch"] and scenario == "merge-fetch-failed":
            print("fetch unavailable", file=sys.stderr)
            sys.exit(1)
        os.execv(os.environ["STUB_GIT"], [os.environ["STUB_GIT"], *args])
    if name == "agent":
        assert Path.cwd() == Path(os.environ["LOOP_INSTRUCTIONS"]), "agent must start with the approved instructions"
        if args == ["--version"]:
            if os.getenv("STUB_VERSION_FAILURE") == "1":
                sys.exit(2)
            print("codex-cli 0.172.0")
            return
        os.chdir(os.environ["LOOP_WORKTREE"])
        assert os.environ["LOOP_FID"], "agent needs the loop's fid executable"
        if scenario.startswith("ordinary-approval-during-"):
            with (root / "fid/journal/2026-12-26.jsonl").open("a") as journal:
                journal.write('{"event_type":"epic.pre-approve"}\n')
            log_event(root, "approval-recorded")
            for command in (["show", "FID-123abc"], ["check", "--hold", os.environ["LOOP_HOLD"]]):
                reply = subprocess.run([os.environ["LOOP_FID"], "--json", *command], capture_output=True, text=True)
                with (root / "calls").open("a") as log:
                    log.write(json.dumps(["agent-fid-reply", str(Path.cwd()),
                                          {"exit": reply.returncode, "stderr": reply.stderr}]) + "\n")
            sys.exit(1)
        context = json.loads(Path(os.environ["LOOP_CONTEXT"]).read_text()) if scenario in REVIEW_SCENARIOS else None
        stream = context["work"]["review"]["stream"] if context else None
        usage_format = os.environ["LOOP_REVIEWER_USAGE"]
        if stream == "separate":
            usage_format = os.getenv("LOOP_SEPARATE_REVIEWER_USAGE", usage_format)
        elif scenario in JUDGE_SCENARIOS:
            usage_format = os.environ["LOOP_JUDGE_USAGE"]
        if (context or scenario in JUDGE_SCENARIOS) and usage_format == "claude":
            settings = json.loads(Path(os.environ["LOOP_CLAUDE_SETTINGS"]).read_text())
            assert settings["permissions"]["additionalDirectories"] == [str(Path.cwd())]
            assert settings["claudeMdExcludes"] == [str(Path.cwd()) + "/**"]
            assert os.environ["CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD"] == "0"
        print(json.dumps({"type": "result", "usage": {"input_tokens": 10, "cache_read_input_tokens": 0, "cache_creation_input_tokens": 0, "output_tokens": 2}}) if (context or scenario in JUDGE_SCENARIOS) and usage_format == "claude" else
              json.dumps({"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":2,"reasoning_output_tokens":0}}), flush=True)
        print("stderr diagnostic", file=sys.stderr)
        if (root / "stub-review.json").exists():
            review_path = Path(os.environ["LOOP_REVIEW"])
            review_path.write_bytes((root / "stub-review.json").read_bytes())
            input_path = review_path.with_name("review-input.json")
            if os.getenv("STUB_REVIEW_INPUT_LINK") == "hard":
                os.link(review_path, input_path)
            elif os.getenv("STUB_REVIEW_INPUT_LINK") == "symlink":
                input_path.symlink_to(review_path.name)
            (root / "review-output").touch()
            return
        if context:
            reviewer = {"actor": os.environ["LOOP_ACTOR"], "model": os.environ["LOOP_MODEL"], "session_id": os.environ["LOOP_SESSION"]}
            prompt = sys.stdin.read()
            assert "Review the task's whole change in the detached review worktree at LOOP_WORKTREE" in prompt
            assert json.dumps(context) in prompt
            with (root / "calls").open("a") as log:
                log.write(json.dumps(["review-launch", str(Path.cwd()), {**reviewer, "hold": os.environ["LOOP_HOLD"], "stream": stream, "args": args}]) + "\n")
            if scenario.startswith("review-wrong-" + stream + "-"):
                field = scenario.rsplit("-", 1)[1]
                prefix = "LOOP_REVIEWER" if stream == "separate" else "LOOP_SEPARATE_REVIEWER"
                reviewer[field] = os.environ[prefix + "_" + field.upper()]
            if scenario.startswith("review-missing-" + stream + "-"):
                field = scenario.rsplit("-", 1)[1]
                for missing in ("actor", "model") if field == "attribution" else (field,):
                    del reviewer[missing]
            review = {"reviewer": reviewer, "stream": stream, "profiles": ["code"], "verdict": "APPROVE",
                      "purpose": "Review streams", "verification": "Stub review", "findings": []}
            with (root / "calls").open("a") as log:
                log.write(json.dumps(["agent-review", str(Path.cwd()), review]) + "\n")
            Path(os.environ["LOOP_REVIEW"]).write_text(json.dumps(review))
            return
        if scenario in JUDGE_SCENARIOS:
            context=json.loads(Path(os.environ["LOOP_CONTEXT"]).read_text())
            assert os.environ["LOOP_ACTOR"] == os.environ["LOOP_JUDGE_ACTOR"]
            if usage_format == "claude":
                assert args == [os.environ["LOOP_MODEL"].split("/", 1)[1], str(Path(os.environ["LOOP_REVIEW"]).parent)]
            assert context["receipts"]["issue"]["id"]=="FID-123abc"
            assert context["pr"] == {**JUDGE_PR, "headRefOid": context["work"]["review"]["handoff"]["head"]}
            assert json.dumps(context) in sys.stdin.read(), "judge needs the PR snapshot in its prompt too"
            assert "judge sentinel" not in Path(os.environ["LOOP_CONTEXT"]).read_text()
            reviewer = {"actor": os.environ["LOOP_ACTOR"], "model": os.environ["LOOP_MODEL"], "session_id": os.environ["LOOP_SESSION"], "effort": "xhigh"}
            if scenario.startswith("judge-wrong-"):
                field = scenario.rsplit("-", 1)[1]
                reviewer[field] = "agent:wrong-judge" if field == "actor" else "openai/wrong-model"
            if scenario.startswith("judge-missing-"):
                field = scenario.rsplit("-", 1)[1]
                for missing in ("actor", "model") if field == "attribution" else (field,):
                    del reviewer[missing]
            review = {"reviewer": reviewer, "stream": "judge", "profiles": ["merge"], "verdict": "HOLD",
                      "reason": "Required merge evidence is incomplete.", "purpose": "Judge the hand-off's readiness to merge.",
                      "verification": "Stub PR and receipt inspection.", "findings": [],
                      "lane_raise": {"lane": "assured", "reason": "The change needs an independent review."}}
            with (root / "calls").open("a") as log:
                log.write(json.dumps(["agent-review", str(Path.cwd()), review]) + "\n")
            Path(os.environ["LOOP_REVIEW"]).write_text(json.dumps(review))
            return
        if scenario in DISPOSITION_SCENARIOS:
            Path(os.environ["LOOP_REVIEW"]).write_text(json.dumps(reviewer_input(scenario)))
            (root / "review-output").touch()
            return
        if scenario in HEARTBEAT_SCENARIOS:
            log_event(root, "agent-ready")
            (root / "agent-ready").write_text("ready")
            # A failed renewal must kill an agent that is still waiting. A
            # successful slow renewal explicitly releases it to fail instead.
            (root / "renewing").read_text()
            log_event(root, "agent-exiting")
            # Leave this FIFO descriptor open until process exit. The renewal
            # reads EOF only once the agent really exited, independent of load.
            os.open(root / "agent-exit", os.O_WRONLY)
            os._exit(42)
        Path(os.environ["LOOP_REPORT"]).write_text("Report\n")
        if scenario.startswith("ci-return"):
            context = json.loads(Path(os.environ["LOOP_CONTEXT"]).read_text())
            failure = context["work"]["ci_failure"]
            assert failure == {"handoff_id": "HOF-123abc", "head": (root / "ci-head").read_text(),
                               "check": "quality", "run_id": 123, "attempt": 2,
                               "url": "https://github.com/test/project/actions/runs/123/job/456"}
            assert context["reviews"]["rounds"] == []
            (Path.cwd() / "task.txt").write_text("Fixed failed CI\n")
            subprocess.run([os.environ["STUB_GIT"], "add", "task.txt"], check=True)
            subprocess.run([os.environ["STUB_GIT"], "commit", "-qm", "Fix CI"], check=True)
            Path(os.environ["LOOP_ANSWERS"]).write_text("[]")
            log_event(root, "agent-ci-fix")
        if scenario.startswith("default-behind"):
            context = json.loads(Path(os.environ["LOOP_CONTEXT"]).read_text())
            assert context["work"]["rework"]["cause"] == "default-behind"
            if update_case != "default-behind-conflict":
                assert (Path.cwd() / "default.txt").read_text() == "New default commit\n"
            assert not subprocess.check_output([os.environ["STUB_GIT"], "status", "--porcelain"], text=True)
            Path(os.environ["LOOP_ANSWERS"]).write_text("[]")
            if os.getenv("STUB_BUILDER_CHECK"):
                # Follow the builder prompt, including its fresh-key capture retry.
                for attempt in (1, 2):
                    reply = subprocess.run([os.environ["LOOP_FID"], "--json", "check",
                        "--hold", os.environ["LOOP_HOLD"], "--actor", os.environ["LOOP_ACTOR"],
                        "--idempotency-key", os.environ["LOOP_SESSION"] + f"-check-{attempt}"],
                        capture_output=True, text=True)
                    with (root / "calls").open("a") as log:
                        log.write(json.dumps(["builder-check-reply", str(Path.cwd()),
                            {"exit": reply.returncode, "stdout": reply.stdout, "stderr": reply.stderr}]) + "\n")
                    if reply.returncode == 0:
                        break
                    try:
                        error = json.loads(reply.stderr)["error"]
                    except (ValueError, KeyError):
                        if os.getenv("STUB_BUILDER_CHECK") == "continue":
                            continue
                        sys.exit(reply.returncode)
                    if not (error["code"] == "repository-unavailable" and error["retryable"]
                            and error["details"]["reason"] == "changed-during-capture"):
                        sys.exit(reply.returncode)
                else:
                    if os.getenv("STUB_BUILDER_CHECK") != "continue":
                        sys.exit(1)
        if scenario in ANSWER_SCENARIOS or unchanged_rework and rework_case in ("changed", "changed-back", "publication-changed-back", "nonzero"):
            subprocess.run([os.environ["STUB_GIT"], "commit", "--allow-empty", "-qm", "Fix finding"], check=True)
        if unchanged_rework:
            Path(os.environ["LOOP_REPORT"]).write_text("Builder could not reproduce the finding.\n")
            entries = [{"finding_id": "RND-123abc-1", "answer": "New evidence one"},
                       {"finding_id": "RND-123abc-2", "answer": "New evidence two"}]
            if rework_case in ("empty", "no-open-majors", "resume-empty", "changed", "changed-back", "publication-changed-back", "dirty"): entries = []
            if rework_case == "partial": entries = entries[:1]
            if rework_case == "repeated": entries[0]["answer"] = "Old evidence"
            Path(os.environ["LOOP_ANSWERS"]).write_text(json.dumps(entries))
            if rework_case == "dirty": Path("unfinished.txt").write_text("Uncommitted work\n")
            if rework_case == "nonzero": sys.exit(1)
        if scenario in ANSWER_SCENARIOS and scenario != "answers-missing":
            Path(os.environ["LOOP_ANSWERS"]).write_text("{bad-json" if scenario == "answers-invalid" else
                json.dumps([{"finding_id": "RND-123abc-1", "answer": "Fixed in `abc123`."}]))
        log_event(root, "agent-completed")
        return
    if name == "gh":
        if scenario.startswith("ci-return"):
            head = (root / "ci-head").read_text()
            if args[:2] == ["pr", "list"]:
                print(json.dumps([{"url": JUDGE_PR["url"]}]))
            elif args[:2] == ["pr", "edit"]:
                pass
            elif late_merge_ci and args[:2] == ["pr", "view"]:
                print(json.dumps({"isDraft": False, "headRefName": "task", "headRefOid": head, "baseRefName": "main",
                                  "state": "OPEN", "number": 17}))
            elif args[:2] == ["api", "repos/test/project/pulls/17"]:
                print(json.dumps({"number": 17, "html_url": JUDGE_PR["url"], "state": "open", "head": {"sha": head}}))
            elif args[:2] == ["api", f"repos/test/project/commits/{head}/check-runs?filter=all&per_page=100"]:
                failed = not (root / "handed-off").exists() and (scenario == "ci-return" or (root / "none-claimed").exists())
                check = {"id": 42, "name": "quality", "head_sha": head, "status": "completed",
                         "conclusion": "failure" if failed else "success", "completed_at": "2026-12-28T08:00:00Z",
                         "details_url": "https://github.com/test/project/actions/runs/123/job/456"}
                if late_merge_ci and not (root / "handed-off").exists():
                    counter = root / "ci-check-reads"
                    count = int(counter.read_text()) + 1 if counter.exists() else 1
                    counter.write_text(str(count))
                    # Startup observation and merge gate, then the idle
                    # observation: CI is still running for all three reads.
                    if count <= 3:
                        check.update(status="in_progress", conclusion=None, completed_at=None)
                    elif scenario == "ci-return-merge-gate-recovered" and count >= 6:
                        check["conclusion"] = "success"
                    else:
                        check["conclusion"] = "failure"
                    log_event(root, "ci-check-" + (check["conclusion"] or "running"))
                checks = [{**check, **item} for item in json.loads(os.getenv("STUB_CI_CHECK_RUNS", "[{}]"))]
                print(json.dumps([{"check_runs": [item]} for item in checks]))
            elif args[:2] == ["api", "repos/test/project/actions/runs/123"]:
                print(json.dumps({"id": 123, "head_sha": head, "run_attempt": 2}))
            elif args[:2] == ["api", "repos/test/project/actions/runs/123/attempts/2/jobs?per_page=100"]:
                print(json.dumps([{"jobs": [{"id": 456, "run_id": 123, "name": "quality", "head_sha": head, "status": "completed",
                                            "conclusion": "failure", "check_run_url": "https://api.github.com/repos/test/project/check-runs/42"}]}]))
            else:
                raise AssertionError(args)
            return
        if scenario.startswith(("default-behind", "unchanged-rework")):
            if args[:2] == ["pr", "list"]:
                print(json.dumps([{"url": JUDGE_PR["url"]}]))
            else:
                assert args[:2] == ["pr", "edit"], args
                if rework_case == "publication-changed-back":
                    subprocess.run([os.environ["STUB_GIT"], "reset", "--hard", (root / "prior-head").read_text()], check=True, capture_output=True)
            return
        if scenario.startswith("merge-"):
            head = subprocess.check_output([os.environ["STUB_GIT"], "rev-parse", "HEAD"], text=True).strip()
            if args[:2] == ["pr", "view"]:
                if scenario == "merge-pr-failed":
                    print("PR unavailable", file=sys.stderr)
                    sys.exit(1)
                if scenario == "merge-pr-invalid":
                    print("{bad-json")
                    return
                print(json.dumps({"isDraft": False, "headRefName": "task", "headRefOid": "a" * 40 if scenario == "merge-head-moved" else head,
                                  "baseRefName": "release" if scenario == "merge-wrong-base" else "main",
                                  "state": "CLOSED" if scenario == "merge-closed" else "OPEN", "number": 17}))
            elif args[:2] == ["api", "repos/test/project/pulls/17/merge"]:
                assert args[2:] == ["--hostname", "github.com", "--method", "PUT", "--include", "--raw-field", f"sha={head}",
                                    "--raw-field", "merge_method=merge"], args
                if scenario in ("merge-failed", "merge-head-race"):
                    status = 409 if scenario == "merge-head-race" else 405
                    print(f"HTTP/2.0 {status} Error\n\n" + json.dumps({"message": "head changed" if status == 409 else "merge failed"}))
                    sys.exit(1)
                (root / "merged").touch()
                if scenario == "merge-lost-reply":
                    sys.exit(1)
                if scenario == "merge-server-error":
                    print("HTTP/2.0 500 Internal Server Error\n\n{}")
                    sys.exit(1)
                if scenario == "merge-bad-merge-reply":
                    print("HTTP/2.0 200 OK\n\n{bad-json")
                    return
                if scenario == "merge-missing-message":
                    print("HTTP/2.0 200 OK\n\n" + json.dumps({"merged": True, "sha": "b" * 40}))
                    return
                message = "Pull Request is already merged" if scenario == "merge-already-merged" else "Pull Request successfully merged"
                print("HTTP/2.0 200 OK\n\n" + json.dumps({"merged": True, "sha": "b" * 40, "message": message}))
            elif args[:1] == ["api"]:
                assert f"/commits/{head}/" in args[1], args
                assert "--paginate" in args and "--slurp" in args, args
                if scenario == "merge-api-failed":
                    print("API unavailable", file=sys.stderr)
                    sys.exit(1)
                if scenario == "merge-api-invalid":
                    print("{bad-json")
                    return
                if "/check-runs?" in args[1]:
                    check = {"id": 2, "name": "quality", "head_sha": head, "status": "completed", "conclusion": "success",
                             "started_at": "2026-12-21T01:00:00Z", "completed_at": "2026-12-21T01:01:00Z"}
                    conclusions = {"merge-red": "failure", "merge-skipped": "skipped", "merge-neutral": "neutral",
                                   "merge-cancelled": "cancelled", "merge-timed-out": "timed_out"}
                    if scenario in conclusions: check["conclusion"] = conclusions[scenario]
                    if scenario in ("merge-pending", "merge-queued"):
                        check.update(status="queued" if scenario == "merge-queued" else "in_progress", conclusion=None, completed_at=None)
                    if scenario == "merge-wrong-check-head": check["head_sha"] = "b" * 40
                    checks = [] if scenario == "merge-status-success" else [check]
                    if scenario == "merge-missing-check": checks[0]["name"] = "unrelated"
                    extra = []
                    if scenario == "merge-skipped-success":
                        extra = [{**check, "id": 1, "conclusion": "skipped", "completed_at": "2026-12-21T00:01:00Z"}]
                    if scenario in ("merge-later-failure", "merge-later-skipped", "merge-earlier-pending", "merge-extra-red"):
                        extra = [{**check, "id": 3, "conclusion": "skipped" if scenario == "merge-later-skipped" else "failure",
                                  "completed_at": "2026-12-21T02:01:00Z"}]
                        if scenario == "merge-earlier-pending": extra[0].update(id=1, status="in_progress", conclusion=None, completed_at=None)
                        if scenario == "merge-extra-red": extra[0]["name"] = "extra"
                    # Split duplicates across pages and put older evidence last.
                    if os.getenv("STUB_CHECK_RUNS"):
                        checks = [{**check, **item, "id": index} for index, item in enumerate(json.loads(os.environ["STUB_CHECK_RUNS"]), 1)]
                    print(json.dumps([{"check_runs": checks}, {"check_runs": extra}]))
                else:
                    assert "/status?" in args[1], args
                    statuses = []
                    if scenario == "merge-status-success": statuses = [{"context": "quality", "state": "success"}]
                    if scenario in ("merge-status-red", "merge-status-pending"):
                        statuses = [{"context": "legacy", "state": "failure" if scenario == "merge-status-red" else "pending"}]
                    print(json.dumps([{"sha": head, "statuses": statuses}]))
            else:
                raise AssertionError(args)
            return
        if scenario.startswith("ready-"):
            task = args[2].rsplit("/", 1)[1]
            marker = root / ("ready-" + task)
            if args[:2] == ["pr", "view"]:
                print(json.dumps({"isDraft": READY_TASKS[task][2] and not marker.exists(), "headRefName": "task"}))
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
                 "review": "review." + (args[1] if command == "review" else ""), "usage": "usage.record", "finding": "finding." + (args[1] if command == "finding" else ""), "check": "check.execute",
                 "merge": "merge." + (args[1] if command == "merge" else ""), "rework": "rework.ci-failure", "handoff": "task.handoff"}[command]
    result = {}
    if command == "next":
        kind = "new" if scenario in ("heartbeat", "missing-nested", "slow-heartbeat", "claim-no-hold", "work-no-task", "park-failure", "backup-failure", "initial-heartbeat", "ordinary-approval-during-agent") else "none"
        if scenario.startswith("ci-return") and Path.cwd().name == "build":
            if (root / "ci-returned").exists() and not (root / "handed-off").exists() and scenario != "ci-return-race-capped":
                kind = "rework"
            elif "--claim" in args:
                (root / "none-claimed").touch()
        if scenario in ANSWER_SCENARIOS and Path.cwd().name == "build":
            kind = "rework"
        if unchanged_rework and Path.cwd().name == "build" and not (root / "handed-off").exists():
            kind = "resume" if rework_case.startswith("resume-") else "rework"
        if scenario.startswith("default-behind") and scenario != "default-behind-capped" and Path.cwd().name == "build" and not (root / "handed-off").exists():
            kind = "resume" if "-resume" in scenario else "rework"
        if scenario in JUDGE_SCENARIOS and Path.cwd().name != "build" and not (root / "judged").exists():
            kind="judge"
            if scenario == "judge-held" and args[args.index("--actor") + 1] != json.loads((root / "RCL-held").read_text())["actor"]:
                kind = "none"
        if scenario in DISPOSITION_SCENARIOS and Path.cwd().name != "build" and not (root / "reviewed").exists():
            kind = "review"
        if scenario in REVIEW_SCENARIOS and Path.cwd().name != "build":
            stream = "separate" if scenario in ("review-held-separate", "review-swap-to-primary") or scenario.startswith(("review-wrong-separate-", "review-missing-separate-")) or (root / "recorded-primary").exists() else "primary"
            kind = "none" if (root / "recorded-separate").exists() else "review"
            if scenario == "review-held-" + stream and not (root / ("recorded-" + stream)).exists():
                held = json.loads((root / "RCL-held").read_text())
                if args[args.index("--actor") + 1] != held["actor"]: kind = "none"
        if scenario == "role-change":
            kind = "new" if "--claim" in args or Path.cwd().name == "build" else "review"
        if scenario in ("review-swap-none", "judge-swap-none") and "--claim" in args:
            kind = "none"
        result = {"kind": kind, "task": {"id": "FID-123abc"} if kind in ("new", "rework", "resume") else None,
                  "hold": {"id": "HLD-123abc"} if kind in ("new", "rework", "resume") and "--claim" in args else None,
                  "waiting": {"kind": "waiting-for-you"} if kind == "none" else None, "answer": None}
        if scenario.startswith("ci-return") and kind == "rework":
            result["ci_failure"] = {"handoff_id": "HOF-123abc", "head": (root / "ci-head").read_text(),
                                    "check": "quality", "run_id": 123, "attempt": 2,
                                    "url": "https://github.com/test/project/actions/runs/123/job/456"}
        if scenario == "ci-return-race-capped" and (root / "ci-returned").exists() and kind == "none":
            result["waiting"] = {"kind": "rework-cap", "task_id": "FID-123abc"}
        if scenario == "default-behind-capped":
            result["waiting"] = {"kind": "default-behind-cap", "task_id": "FID-123abc"}
        if scenario.startswith("default-behind") and kind in ("rework", "resume"):
            if update_case != "default-behind-unknown":
                result["rework_fingerprint_unchanged"] = update_case != "default-behind-edited"
            result["rework"] = {"cause": "default-behind", "default_ref": "refs/remotes/origin/main",
                                "default_commit": "b" * 40, "handoff_id": "HOF-123abc", "head": "a" * 40,
                                "conflicting_paths": []}
        if kind in ("review", "judge"):
            result["task"] = {"id": "FID-123abc"}
            result["review"] = {"handoff": {"id": "HOF-123abc", "head": "unused", "base": "unused", "pr": "unused"},
                                "stream": "judge" if kind=="judge" else "primary", "required_profiles": ["merge"] if kind=="judge" else ["code"]}
            if scenario in REVIEW_SCENARIOS:
                result["review"]["stream"] = stream
                if "--claim" in args:
                    result["hold"] = {"id": "RCL-held" if scenario == "review-held-" + stream else "RCL-" + stream}
                    if scenario == "review-swap-task": result["task"]["id"] = "FID-other"
                    if scenario == "review-swap-handoff": result["review"]["handoff"]["id"] = "HOF-other"
                    if scenario == "review-swap-stream": result["review"]["stream"] = "separate"
                    if scenario == "review-swap-to-primary": result["review"]["stream"] = "primary"
                    claim = {"actor": args[args.index("--actor") + 1], "model": args[args.index("--model") + 1],
                             "stream": result["review"]["stream"], "hold": result["hold"]["id"]}
                    claim_path = root / result["hold"]["id"]
                    if claim_path.exists():
                        stored = json.loads(claim_path.read_text())
                        assert all(stored[key] == claim[key] for key in ("actor", "stream", "hold")), "reuse the existing hold unchanged"
                        claim = stored
                    else:
                        claim_path.write_text(json.dumps(claim))
                    result["hold"]["model"] = claim["model"]
            if kind=="judge" or scenario in DISPOSITION_SCENARIOS or scenario in REVIEW_SCENARIOS:
                result["review"]["handoff"]["head"]=subprocess.check_output(["git","rev-parse","HEAD"],text=True).strip()
                result["review"]["handoff"]["pr"]=JUDGE_PR["url"]
                if "--claim" in args and scenario not in REVIEW_SCENARIOS:
                    result["hold"] = {"id": "RCL-123abc"}
            if kind == "judge" and "--claim" in args:
                if scenario == "judge-held":
                    held = json.loads((root / "RCL-held").read_text())
                    result["hold"] = {"id": held["hold"], "model": held["model"]}
                if scenario == "judge-swap-task": result["task"]["id"] = "FID-other"
                if scenario == "judge-swap-handoff": result["review"]["handoff"]["id"] = "HOF-other"
        if scenario.startswith("review-held-") and kind == "none" and not (root / "recorded-separate").exists():
            result["waiting"] = {"kind": "review", "task_id": "FID-123abc"}
        if scenario in ("review-swap-none", "judge-swap-none") and "--claim" in args:
            result["waiting"] = {"kind": "review"}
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
        if "--claim" in args:
            if result["hold"] is not None:
                if os.getenv("STUB_OMIT_HOLD_MODEL") == "1":
                    result["hold"].pop("model", None)
                else:
                    result["hold"].setdefault("model", args[args.index("--model") + 1])
            with (root / "calls").open("a") as log:
                log.write(json.dumps(["claim-reply", str(Path.cwd()), result]) + "\n")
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
        if scenario.startswith("default-behind"):
            result["handoff"] = {"id": "HOF-123abc", "pr": JUDGE_PR["url"], "head": "a" * 40, "base": "b" * 40}
            if os.getenv("STUB_BUILDER_CHECK") and (root / "checked-head").exists():
                result["checks"][0]["satisfied"] = True
        if unchanged_rework or scenario in ANSWER_SCENARIOS:
            result["handoff"] = {"id": "HOF-123abc", "pr": JUDGE_PR["url"], "head": (root / "prior-head").read_text(), "base": "b" * 40}
            if unchanged_rework and rework_case not in ("no-open-majors", "changed", "changed-back", "publication-changed-back"): result["checks"][0]["satisfied"] = True
        if scenario.startswith("ci-return") and (root / "ci-head").exists():
            result["handoff"] = {"id": "HOF-654abc" if (root / "handed-off").exists() else "HOF-123abc",
                                 "head": (root / "ci-head").read_text(), "base": (root / "base").read_text(), "pr": JUDGE_PR["url"]}
        if scenario.startswith("merge-") or late_merge_ci:
            # The hand-off names the immutable CI head; the builder's commit
            # does not change this fact until fid records the next hand-off.
            head = (root / "ci-head").read_text() if late_merge_ci else subprocess.check_output([os.environ["STUB_GIT"], "rev-parse", "HEAD"], text=True).strip()
            result["issue"].update(lane="assured" if scenario in ("merge-assured-lane", "merge-assured-ready") else
                                   "routine" if scenario == "merge-routine" else "standard", parent_id=None if late_merge_ci else "FID-epic")
            pr = "https://github.com/test/other/pull/17" if scenario == "merge-wrong-repo" else JUDGE_PR["url"]
            result["handoff"] = {"id": "HOF-123abc", "head": "b" * 40 if scenario == "merge-handoff-moved" else head,
                                 "base": (root / "base").read_text(), "pr": pr}
            missing = [scenario.removeprefix("merge-")] if scenario.removeprefix("merge-") in MERGE_MISSING else []
            if scenario != "merge-no-readiness":
                result["merge_readiness"] = {"ready": not missing, "head": head, "missing": missing,
                                             "required_github_checks": [] if scenario == "merge-empty-checks" else ["quality"]}
                if scenario == "merge-missing-second": result["merge_readiness"]["required_github_checks"].append("security")
        if scenario.startswith("ready-"):
            task = args[1]
            result["issue"].update(id=task, parent_id=READY_TASKS[task][1])
            result["handoff"] = {"id": "HOF-123abc", "head": "a" * 40, "pr": "https://github.com/test/project/pull/" + task}
    if command == "status":
        if scenario in ("ordinary-approval-after-status", "ordinary-approval-during-retry") and not (root / "approval-recorded").exists():
            (root / "approval-recorded").touch()
            with (root / "fid/journal/2026-12-26.jsonl").open("a") as journal:
                journal.write('{"event_type":"epic.pre-approve"}\n')
            log_event(root, "approval-recorded")
            if scenario == "ordinary-approval-during-retry":
                print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                                  "error": {"code": "lock-unavailable", "retryable": True}}), file=sys.stderr)
                sys.exit(4)
        result = {"needs_you": [], "backup": {"consecutive_failures": 0, "record_error": None, "latest": None}}
        state = root / "backup-state"
        if state.exists():
            result["backup"] = json.loads(state.read_text())
        if scenario.startswith("ci-return") and (not (root / "ci-returned").exists() or (root / "handed-off").exists()):
            head = subprocess.check_output([os.environ["STUB_GIT"], "rev-parse", "HEAD"], text=True).strip()
            (root / "ci-head").write_text(head)
            handoff = "HOF-654abc" if (root / "handed-off").exists() else "HOF-123abc"
            if scenario == "ci-return-merge-gate-handoff-changed" and (root / "ci-check-reads").exists() and int((root / "ci-check-reads").read_text()) >= 4:
                handoff = "HOF-654abc"
            result["ci_candidates"] = [{"task_id": "FID-123abc", "epic_id": None, "handoff_id": handoff,
                                         "head": head, "pr": JUDGE_PR["url"], "required_checks": ["quality"]}]
        if (scenario.startswith("merge-") and scenario != "merge-unlisted" and not (root / "merged").exists()
                or late_merge_ci and not (root / "ci-returned").exists() and not (root / "handed-off").exists()):
            result["needs_you"] = [{"kind": "approval" if scenario == "merge-approval" else "merge",
                                    "subject": {"type": "task", "id": "FID-123abc"}}]
        if scenario == "epic-verify":
            result["needs_you"] = [{"kind":"epic-validation-verify","subject":{"type":"epic","id":epic}} for epic in ("FID-epic","FID-epic","FID-other")]
        if scenario.startswith("ready-"):
            result["needs_you"] = [{"kind": kind, "subject": {"type": "task", "id": task}}
                                   for task, (kind, _, _) in READY_TASKS.items()]
    if command == "rework":
        assert scenario.startswith("ci-return")
        assert not (root / "ci-attempted").exists(), "retried an unchanged failure"
        (root / "ci-attempted").touch()
        # A competing observer commits the return just before this request.
        # An unchanged hand-off can also have a duplicate without rework.
        if scenario != "ci-return-duplicate":
            (root / "ci-returned").touch()
        result = {"task_id": "FID-123abc", "id": "CFR-123abc", "returned": scenario in ("ci-return", "ci-return-late", "ci-return-merge-gate")}
    if command == "merge":
        if args[1] == "record":
            if scenario == "merge-record-refused":
                print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                                  "error": {"code": "merge-not-ready", "retryable": False}}), file=sys.stderr)
                sys.exit(4)
            result = {"id": "AMI-" + args[args.index("--attempt") + 1][:6], "task_id": "FID-123abc", "handoff_id": "HOF-123abc", "head": args[args.index("--head") + 1],
                      "attempt_key": args[args.index("--attempt") + 1],
                      "actor": "agent:sol-builder", "at": "2026-12-21T00:00:00Z", "source_ref": "refs/remotes/origin/main",
                      "default_commit": (root / "base").read_text(), "policy": {}, "binding": {}}
        else:
            assert args[1] == "finish", args
            result = {"id": "AMO-123abc", "intent_id": args[2], "outcome": args[args.index("--outcome") + 1],
                      "merge_commit": args[args.index("--merge-commit") + 1] if "--merge-commit" in args else "",
                      "actor": "agent:sol-builder", "at": "2026-12-21T00:00:00Z"}
    if command == "handoff":
        if scenario.startswith("default-behind"):
            head = subprocess.check_output([os.environ["STUB_GIT"], "rev-parse", "HEAD"], text=True).strip()
            assert (root / "checked-head").read_text() == head, "handoff needs fresh checks at the merged head"
            assert "HLD-123abc" in args, "update must retain its builder hold"
        (root / "handed-off").touch()
        result = {"task_id": "FID-123abc", "status": "in_review", "handoff_id": "HOF-123abc", "pr": JUDGE_PR["url"],
                  "head": "a" * 40, "base": "b" * 40, "required_checks": [], "result_ids": []}
    capture_failure = os.getenv("STUB_CAPTURE_FAILURE")
    if command == "check" and (capture_failure == "persistent" or capture_failure == "settles" and not (root / "capture-failed").exists()):
        (root / "capture-failed").touch()
        print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                          "error": {"code": "repository-unavailable", "retryable": True,
                                    "details": {"reason": "changed-during-capture", "detail": "repository evidence changed; retry"}}}), file=sys.stderr)
        sys.exit(4)
    if command == "check" and scenario.startswith(("default-behind", "ci-return", "unchanged-rework")):
        if unchanged_rework and rework_case == "changed-back":
            subprocess.run([os.environ["STUB_GIT"], "reset", "--hard", (root / "prior-head").read_text()], check=True, capture_output=True)
        if update_case == "default-behind-check-failed" and not (root / "check-failed").exists():
            (root / "check-failed").touch()
            print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                              "error": {"code": "check-unsuccessful", "retryable": False}}), file=sys.stderr)
            sys.exit(4)
        head = subprocess.check_output([os.environ["STUB_GIT"], "rev-parse", "HEAD"], text=True).strip()
        (root / "checked-head").write_text(head)
        result = {"task_id": "FID-123abc", "hold_id": "HLD-123abc", "commit": head,
                  "checks": [{"id": "CHK-123abc", "name": "test", "outcome": "passed", "exit_code": 0, "counts": True}]}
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
        if unchanged_rework:
            findings = [{"id": f"RND-123abc-{i}", "profile": "code", "severity": "major", "summary": "Retry", "location": None,
                         "evidence": "Missing evidence", "fix": "Show evidence", "open": rework_case != "no-open-majors", "responses": []} for i in (1, 2)]
            findings[0]["responses"] = [{"id": "FRS-000001", "actor": "agent:sol-builder", "text": "Old evidence", "handoff_id": "HOF-old"}]
            if rework_case in ("resume-all", "rejected", "repeated-rejected"):
                findings[0]["responses"].append({"id": "FRS-000002", "actor": "agent:sol-builder", "text": "New evidence one", "handoff_id": "HOF-123abc"})
            if rework_case == "resume-all":
                findings[0]["answers_after_changes"] = ["FRS-000002"]
            if rework_case == "repeated-rejected":
                findings[0]["responses"].append({"id": "FRS-000003", "actor": "agent:sol-builder", "text": "New evidence one", "handoff_id": "HOF-123abc"})
                findings[0]["answers_after_changes"] = ["FRS-000003"]
            result["rounds"] = [{"id": "RND-123abc", "handoff_id": "HOF-old", "stream": "primary", "profiles": ["code"],
                                 "verdict": "CHANGES", "current": True, "findings": findings},
                                {"id": "RND-456abc", "handoff_id": "HOF-123abc", "stream": "primary", "profiles": ["code"],
                                 "verdict": "CHANGES", "current": True, "findings": []}]
        if scenario in ANSWER_SCENARIOS:
            finding = {"id": "RND-123abc-1", "profile": "code", "severity": "major", "summary": "Retry", "location": None,
                       "evidence": "Missing retry", "fix": "Cover retry", "open": True}
            if scenario == "answer-other-actor":
                finding["responses"] = [{"id": "FRS-456abc", "actor": "human:mark", "text": "Please fix this.", "handoff_id": "HOF-123abc"}]
                finding["answers_after_changes"] = ["FRS-456abc"]
            result["rounds"] = [{"id": "RND-123abc", "handoff_id": "HOF-123abc", "stream": "primary", "profiles": ["code"],
                                 "verdict": "CHANGES", "current": True, "findings": [finding]}]
        if args[1]=="record":
            assert scenario in JUDGE_SCENARIOS or scenario in DISPOSITION_SCENARIOS or scenario in REVIEW_SCENARIOS
            payload = Path(args[args.index("--input") + 1]).read_bytes()
            if len(payload) > 1_048_576:
                print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                                  "error": {"code": "invalid-argument", "retryable": False}}), file=sys.stderr)
                sys.exit(2)
            review_input = json.loads(payload)
            with (root / "calls").open("a") as log:
                log.write(json.dumps(["review-input", str(Path.cwd()), review_input]) + "\n")
            if review_input["stream"] == "judge":
                assert review_input["profiles"] == ["merge"] and review_input["verdict"] in ("MERGE", "HOLD")
                assert review_input["findings"] == [] and not review_input.get("dispositions")
                assert all(review_input[field].strip() for field in ("reason", "purpose", "verification"))
            if scenario in REVIEW_SCENARIOS:
                assert args[args.index("--actor") + 1] == review_input["reviewer"]["actor"]
                (root / ("recorded-" + review_input["stream"])).touch()
            if scenario in DISPOSITION_SCENARIOS:
                known = {f["id"]: f for f in findings}
                if any(d["finding_id"] not in known or not known[d["finding_id"]]["open"] for d in review_input.get("dispositions", [])):
                    print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                                      "error": {"code": "invalid-argument", "retryable": False}}), file=sys.stderr)
                    sys.exit(2)
            (root / ("judged" if review_input["stream"] == "judge" else "reviewed")).touch()
            result={"round":{"id":"RND-456def","task_id":"FID-123abc","handoff_id":"HOF-123abc","stream":review_input["stream"],"profiles":["merge"] if review_input["stream"]=="judge" else ["code"],"verdict":"","findings":[],"sealed":True}}
    if command == "finding":
        result = {"response": {"id": "FRS-123abc", "finding_id": "RND-123abc-1", "task_id": "FID-123abc", "handoff_id": "HOF-123abc",
                               "actor": "agent:sol-builder", "text": "Fixed in `abc123`.", "at": "2026-11-28T00:00:00Z"}}
        if scenario == "answer-wrong-operation":
            operation = "finding.defer"
        if scenario == "answer-missing-field":
            del result["response"]["text"]
    if command == "check" and not scenario.startswith(("default-behind", "ci-return", "unchanged-rework")) or command == "finding" and scenario == "answer-refused":
        print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                          "error": {"code": "check-probe-stopped" if command == "check" else "invalid-argument", "retryable": False}}), file=sys.stderr)
        sys.exit(4)
    if command == "usage":
        if os.getenv("STUB_USAGE_FAILURE") == "1":
            print(json.dumps({"contract_version":"fid-cli.v2", "operation":operation, "ok":False, "error":{"code":"invalid-argument", "retryable":False}}), file=sys.stderr)
            sys.exit(2)
        stdout = Path(args[args.index("--tool-output") + 1]).read_text()
        assert "stderr diagnostic" not in stdout
        parsed = json.loads(stdout)
        if (scenario in REVIEW_SCENARIOS or scenario in JUDGE_SCENARIOS) and args[args.index("--tool") + 1] == "claude":
            assert parsed["type"] == "result"
            assert parsed["usage"] == {"input_tokens": 10, "cache_read_input_tokens": 0, "cache_creation_input_tokens": 0, "output_tokens": 2}
        else:
            assert parsed["type"] == "turn.completed"
        if scenario in REVIEW_SCENARIOS:
            claim = json.loads((root / args[args.index("--hold") + 1]).read_text())
            assert claim["actor"] == args[args.index("--actor") + 1]
            with (root / "calls").open("a") as log:
                log.write(json.dumps(["review-usage", str(Path.cwd()), {**claim, "format": args[args.index("--tool") + 1]}]) + "\n")
        if os.getenv("STUB_VERSION_FAILURE") != "1":
            assert args[args.index("--tool-version") + 1] == "codex-cli 0.172.0"
        result = {"usage": {"id":"USG-123abc", "task_id":"FID-123abc", "hold_id":"HLD-123abc", "actor":"agent:sol-builder", "model":"openai/sol", "role":"build", "stream":"", "format":"codex", "counts":{"uncached_input":10,"cache_read":0,"cache_write":0,"output":2,"reasoning":0,"total":12}, "models":{}, "reported":[], "input_digest":"sha256:"+"a"*64, "parser_revision":"codex/1", "tool_version":"codex-cli 0.172.0", "version_source":"caller", "recorded_at":"2026-11-25T00:00:00Z"}}
        if scenario in REVIEW_SCENARIOS:
            result["usage"].update(actor=claim["actor"], model=claim["model"], stream=claim["stream"], role="review",
                                   hold_id=claim["hold"], format=args[args.index("--tool") + 1])
    if command == "start":
        result = {"task_id": "FID-123abc", "hold_id": "HLD-123abc", "status": "in_progress"}
    if command == "park":
        result = {"task_id": "FID-123abc", "hold_id": "HLD-123abc", "mode": "interrupted", "kept_for_worktree": True, "reason": "failure"}
    if command == "backup":
        result = {"backup": {"outcome": "pushed"}}
        if os.getenv("STUB_BACKUP_OUTCOMES"):
            outcomes = os.environ["STUB_BACKUP_OUTCOMES"].split(",")
            attempts = root / "backup-attempts"
            index = int(attempts.read_text()) if attempts.exists() else 0
            attempts.write_text(str(index + 1))
            outcome = outcomes[index] if index < len(outcomes) else "pushed"
            state = root / "backup-state"
            previous = json.loads(state.read_text())["consecutive_failures"] if state.exists() else int(os.getenv("STUB_BACKUP_PREVIOUS_FAILURES", "0"))
            timeout = outcome.startswith("timeout")
            if outcome != "timeout-unrecorded":
                state.write_text(json.dumps({"consecutive_failures": previous + 1 if timeout else 0,
                                             "record_error": None, "latest": {"outcome": "failed" if timeout else "pushed",
                                                 "failure": {"kind": "timeout"} if timeout else None}}))
            if outcome in ("timeout-recovered-pushed", "timeout-recovered-unchanged"):
                # Another backup finishes after this timeout is recorded,
                # before the loop can read its status.
                state.write_text(json.dumps({"consecutive_failures": 0, "record_error": None,
                                             "latest": {"outcome": outcome.removeprefix("timeout-recovered-"), "failure": None}}))
            if timeout:
                print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                                  "error": {"code": "repository-unavailable", "retryable": outcome != "timeout-nonretryable",
                                            "details": {"reason": "backup-timeout", "detail": "git network command timed out"}}}), file=sys.stderr)
                sys.exit(4)
    if (scenario in ("park-failure", "backup-failure") and command == "heartbeat" or
            scenario == "park-failure" and command == "park" or
            scenario == "backup-failure" and command == "backup"):
        print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                          "error": {"code": command + "-probe-failed", "retryable": False}}), file=sys.stderr)
        sys.exit(4)
    if command == "heartbeat":
        count = root / ("heartbeats-" + args[args.index("--hold") + 1] if scenario in REVIEW_SCENARIOS else "heartbeats")
        renewed = root / "renewal-finished"
        if count.exists() and scenario in HEARTBEAT_SCENARIOS and not renewed.exists():
            (root / "agent-ready").read_text()
        if count.exists() and scenario == "slow-heartbeat" and not renewed.exists():
            log_event(root, "heartbeat-started")
            (root / "renewing").write_text("renewing")
            (root / "agent-exit").read_text()
            log_event(root, "heartbeat-finished")
            renewed.touch()
        elif count.exists() and scenario != "slow-heartbeat" and not scenario.startswith("default-behind"):
            log_event(root, "heartbeat-failed")
            print(json.dumps({"contract_version": "fid-cli.v2", "ok": False, "operation": operation,
                              "error": {"code": "hold-not-current", "retryable": False}}), file=sys.stderr)
            sys.exit(4)
        count.touch()
        result = {"task_id": "FID-123abc", "hold_id": "HLD-123abc", "last_heartbeat_at": "2026-11-25T00:00:00Z",
                  "expires_at": "2026-11-25T01:00:00Z", "heartbeat_interval_seconds": 300 if scenario in ANSWER_SCENARIOS or scenario in DISPOSITION_SCENARIOS or scenario in JUDGE_SCENARIOS or scenario in REVIEW_SCENARIOS or scenario.startswith(("default-behind", "ci-return", "unchanged-rework", "ordinary-approval")) else 0.01}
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


if __name__ == "__main__":
    stub(sys.argv[1])
