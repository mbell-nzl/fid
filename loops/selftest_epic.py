"""Focused process-boundary tests for the pre-approved task merge route."""
import copy
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

import loop
from loop_epic import active_run, merge_run_task, reconcile_pending, refresh_run


def startup_env(root):
    env = {k: v for k, v in os.environ.items() if not k.startswith(("LOOP_", "PYTHON", "GIT_", "STUB_"))}
    env.update(HOME=str(root / "home"), XDG_CONFIG_HOME=str(root / "config"), XDG_CACHE_HOME=str(root / "cache"),
               GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_SYSTEM=os.devnull, GIT_CONFIG_NOSYSTEM="1",
               GIT_CONFIG_COUNT="2", GIT_CONFIG_KEY_0="maintenance.auto", GIT_CONFIG_VALUE_0="false",
               GIT_CONFIG_KEY_1="gc.auto", GIT_CONFIG_VALUE_1="0")
    return env


class EpicLoopTest(unittest.TestCase):
    def setUp(self):
        ordinary = mock.patch.object(loop, "ORDINARY_JOURNAL", None)
        ordinary.start()
        self.addCleanup(ordinary.stop)
        self.epic = {"id": "EPR-run", "epic_id": "FID-epic", "state": "current", "branch": "epic/FID-epic",
                     "base": {"ref": "origin/trunk", "commit": "a"*40}, "repository": "test/project"}
        self.target = {"run_id": "EPR-run", "branch": "epic/FID-epic"}
        self.handoff = {"id": "HOF-task", "pr": "https://github.com/test/project/pull/7",
                        "head": "b"*40, "base": "a"*40}
        self.handoff["target"] = self.target
        self.task = {"id": "FID-task", "epic_id": "FID-epic", "status": "in_review",
                     "judge_rounds": [{"current": True, "handoff_id": "HOF-task", "verdict": "MERGE", "reason": "Ready"}]}
        self.status = {"epic_run": self.epic, "in_progress": {"tasks": [], "epics": [{"tasks": [self.task]}]},
                       "ci_candidates": [{"task_id": "FID-task", "handoff_id": "HOF-task", "head": "b"*40,
                                          "required_checks": ["quality"], "epic_id": "FID-epic", "pr": self.handoff["pr"]}]}
        self.pr = {"number": 7, "state": "OPEN", "isDraft": True, "headRefName": "task", "headRefOid": "b"*40,
                   "baseRefName": "epic/FID-epic", "baseRefOid": "a"*40}
        self.calls = []
        self.refuse = None
        self.pending_ci = False
        self.status_checks = []
        self.failed_shard = False
        self.quality = "success"
        env = mock.patch.dict(os.environ, {"LOOP_EPIC": "FID-epic"})
        env.start()
        self.addCleanup(env.stop)

    def fid(self, cwd, *args):
        self.calls.append(("fid", args))
        if args == ("show", "FID-task"):
            return copy.deepcopy({"target": self.target, "handoff": self.handoff})
        if args[:2] == ("merge", "epic-record"):
            expected = ("merge", "epic-record", "FID-task", "--actor", "agent:loop",
                        "--handoff", "HOF-task", "--head", "b"*40, "--base", "a"*40,
                        "--pr", self.handoff["pr"], "--run-id", "EPR-run", "--branch", "epic/FID-epic")
            self.assertEqual(args, expected)
            if self.refuse == "permission":
                raise RuntimeError("fid refused the tested tree")
            request = {"handoff_id": "HOF-task", "head": "b"*40, "base": "a"*40,
                       "pr": self.handoff["pr"], "target": self.target}
            if self.refuse == "receipt":
                request["head"] = "c"*40
            return {"id": "EMA-task", "method": "merge", "attribution": "epic-pre-approval",
                    "permit": {"request": request, "task_id": "FID-task", "repository": "test/project", "actor": "agent:loop"}}
        if args == ("merge", "epic-observe", "FID-task", "EMA-task", "--actor", "agent:loop"):
            if self.refuse == "observe":
                raise RuntimeError("GitHub has not confirmed the attempt")
            return {"attempt_id": "EMA-task", "in_epic": True, "commit": {"sha": "c"*40}}
        if args[:2] == ("rework", "ci-failure"):
            self.assertEqual(args, ("rework", "ci-failure", "FID-task", "--actor", "agent:loop",
                                    "--handoff", "HOF-task", "--head", "b"*40, "--check", "quality",
                                    "--run", "123", "--attempt", "2",
                                    "--url", "https://github.com/test/project/actions/runs/123/job/456"))
            self.task["status"] = "in_progress"
            self.status["ci_candidates"] = []
            return {"returned": True}
        if args == ("status",):
            return self.status
        if args == ("merge", "epic-verify", "FID-epic", "EPR-run", "--actor", "agent:loop"):
            return {"epic_id": "FID-epic", "run_id": "EPR-run", "update_needed": False}
        self.fail(f"unexpected fid call: {args}")

    def run_command(self, cwd, *args, allowed=(0,)):
        self.calls.append(("run", args))
        if args[:3] == ("gh", "pr", "view"):
            return json.dumps(self.pr)
        if args[:3] == ("gh", "pr", "ready"):
            self.assertEqual(args[3], self.handoff["pr"])
            self.assertTrue(self.pr["isDraft"])
            self.pr["isDraft"] = False
            return ""
        if args[:2] == ("gh", "api"):
            endpoint = args[2]
            if "/check-runs?" in endpoint:
                self.assertFalse(self.pr["isDraft"], "CI checked before publishing the task PR")
                names = ("checks", "quality", "tests (0)", "tests (1)", "tests (2)", "tests (3)")
                checks = [{"name": n, "head_sha": "b"*40, "status": "completed", "conclusion": "success",
                           "completed_at": "2026-12-25T10:00:00Z", "id": i} for i, n in enumerate(names, 1)]
                if self.pending_ci:
                    checks.pop()
                quality = checks[1]
                if self.failed_shard:
                    # GitHub may report the failed shard before the gate.
                    shard = checks.pop(2)
                    shard["conclusion"] = "failure"
                    checks.insert(0, shard)
                quality["details_url"] = "https://github.com/test/project/actions/runs/123/job/456"
                if self.quality == "missing":
                    checks.remove(quality)
                elif self.quality == "queued":
                    quality.update(status="queued", completed_at=None, conclusion=None)
                else:
                    quality["conclusion"] = self.quality
                return json.dumps([{"check_runs": checks}])
            if endpoint == "repos/test/project/pulls/7":
                return json.dumps({"number": 7, "html_url": self.handoff["pr"], "state": "open",
                                   "head": {"sha": self.handoff["head"]}})
            if endpoint == "repos/test/project/actions/runs/123":
                return json.dumps({"id": 123, "head_sha": self.handoff["head"], "run_attempt": 2})
            if endpoint == "repos/test/project/actions/runs/123/attempts/2/jobs?per_page=100":
                return json.dumps([{"jobs": [{"id": 456, "run_id": 123, "head_sha": self.handoff["head"],
                                              "name": "quality", "status": "completed", "conclusion": self.quality,
                                              "check_run_url": "https://api.github.com/repos/test/project/check-runs/2"}]}])
            if "/status?" in endpoint:
                return json.dumps([{"sha": "b"*40, "statuses": self.status_checks}])
            if endpoint.endswith("/merge"):
                self.assertIn(("fid", ("merge", "epic-record", "FID-task", "--actor", "agent:loop",
                                       "--handoff", "HOF-task", "--head", "b"*40, "--base", "a"*40,
                                       "--pr", self.handoff["pr"], "--run-id", "EPR-run", "--branch", "epic/FID-epic")), self.calls)
                self.assertEqual(endpoint, "repos/test/project/pulls/7/merge")
                self.assertIn("sha="+"b"*40, args)
                self.assertIn("merge_method=merge", args)
                raise RuntimeError("reply lost")
            if endpoint.endswith("/git/refs"):
                self.assertIn("ref=refs/heads/epic/FID-epic", args)
                self.assertIn("sha="+"a"*40, args)
                return "{}"
        if args == ("git", "symbolic-ref", "refs/remotes/origin/HEAD"):
            return "refs/remotes/origin/trunk"
        if args[:2] == ("git", "ls-remote"):
            return ""  # The remote branch has not been created.
        if args[:2] == ("git", "fetch"):
            return ""
        self.fail(f"unexpected command: {args}")

    def merge(self):
        return merge_run_task("/practice", "agent:loop", self.epic, self.status,
                              fid=self.fid, run=self.run_command, repo="test/project")

    def sent(self):
        return [args for kind, args in self.calls if kind == "run" and "--method" in args and "PUT" in args]

    def test_epic_merge_requires_a_new_exact_permission(self):
        for refusal, diagnostic in (("permission", "refused the tested tree"), ("receipt", "differs from the exact reviewed request")):
            with self.subTest(refusal=refusal):
                self.calls.clear()
                self.refuse = refusal
                self.pr["isDraft"] = True
                with self.assertRaisesRegex(RuntimeError, diagnostic):
                    self.merge()
                self.assertEqual(self.sent(), [])

    def test_epic_merge_refuses_a_receipt_for_another_proposal(self):
        cases = (("permit.request.handoff_id", "HOF-other"), ("permit.request.head", "c"*40),
                 ("permit.request.base", "c"*40), ("permit.request.pr", "https://github.com/test/project/pull/8"),
                 ("permit.request.target.run_id", "EPR-earlier"), ("permit.request.target.branch", "epic/other"),
                 ("permit.task_id", "FID-other"), ("permit.repository", "other/project"),
                 ("permit.actor", "agent:other"), ("id", ""), ("id", 123),
                 ("attribution", "person"), ("method", "squash"))
        for path, value in cases:
            with self.subTest(path=path, value=value):
                self.calls.clear()
                self.pr["isDraft"] = True
                def fid(cwd, *args):
                    result = copy.deepcopy(self.fid(cwd, *args))
                    if args[:2] == ("merge", "epic-record"):
                        *parents, field = path.split(".")
                        record = result
                        for parent in parents:
                            record = record[parent]
                        record[field] = value
                    return result
                with self.assertRaisesRegex(RuntimeError, "differs from the exact reviewed request"):
                    merge_run_task("/practice", "agent:loop", self.epic, self.status,
                                   fid=fid, run=self.run_command, repo="test/project")
                self.assertEqual(self.sent(), [])

    def test_epic_refuses_a_mismatched_pr_before_publishing(self):
        correct_pr = self.pr.copy()
        correct_url = self.handoff["pr"]
        for field, value, url in (("baseRefName", "trunk", correct_url),
                                  ("baseRefOid", "c"*40, correct_url),
                                  ("headRefOid", "c"*40, correct_url),
                                  ("state", "CLOSED", correct_url),
                                  ("number", 8, correct_url),
                                  ("number", 0, "https://github.com/test/project/pull/0"),
                                  ("number", "7", correct_url),
                                  ("number", True, correct_url),
                                  ("isDraft", "true", correct_url)):
            with self.subTest(field=field, value=value):
                self.calls.clear()
                self.pr = {**correct_pr, field: value}
                self.handoff["pr"] = url
                with self.assertRaises(Exception) as refusal:
                    self.merge()
                self.assertFalse(any(kind == "run" and args[:3] == ("gh", "pr", "ready")
                                     for kind, args in self.calls))
                self.assertFalse(any(kind == "run" and args[:2] == ("gh", "api") for kind, args in self.calls))
                self.assertFalse(any(kind == "fid" and args[:2] == ("merge", "epic-record") for kind, args in self.calls))
                self.assertEqual(self.sent(), [])
                self.assertIsInstance(refusal.exception, RuntimeError)
                self.assertIn("PR differs from the open hand-off", str(refusal.exception))

    def test_epic_refuses_a_previous_run_handoff_before_publishing(self):
        for draft in (True, False):
            for change in ("handoff target", "task target", "handoff ID", "missing handoff"):
                with self.subTest(draft=draft, change=change):
                    self.calls.clear()
                    self.pr["isDraft"] = draft
                    target, handoff = copy.deepcopy(self.target), copy.deepcopy(self.handoff)
                    if change == "handoff target":
                        self.handoff["target"] = {**self.target, "run_id": "EPR-earlier"}
                    elif change == "task target":
                        self.target = {**self.target, "run_id": "EPR-earlier"}
                    elif change == "handoff ID":
                        self.handoff["id"] = "HOF-earlier"
                    else:
                        self.handoff = None
                    try:
                        with self.assertRaises(Exception) as refusal:
                            self.merge()
                        self.assertIsInstance(refusal.exception, RuntimeError)
                        self.assertIn("target or current hand-off changed", str(refusal.exception))
                        self.assert_no_publication_or_merge()
                        self.assertFalse(any(kind == "run" for kind, _ in self.calls))
                    finally:
                        self.target, self.handoff = target, handoff

    def assert_no_publication_or_merge(self):
        self.assertFalse(any(kind == "run" and args[:3] == ("gh", "pr", "ready")
                             for kind, args in self.calls))
        self.assertFalse(any(kind == "fid" and args[:2] == ("merge", "epic-record")
                             for kind, args in self.calls))
        self.assertEqual(self.sent(), [])

    def test_epic_rechecks_publication_after_pr_read(self):
        for change in ("withdrawn", "replaced", "paused", "HOLD", "handoff", "task target",
                       "handoff target", "no current judge", "judge handoff", "run branch", "judge sealed",
                       "invalid judge", "task returned", "task moved"):
            with self.subTest(change=change):
                self.calls.clear()
                before = copy.deepcopy(self.status)
                original_handoff = copy.deepcopy(self.handoff)
                original_target = copy.deepcopy(self.target)
                self.pr["isDraft"] = True

                def observe(cwd, *args):
                    result = self.run_command(cwd, *args)
                    if args[:3] == ("gh", "pr", "view"):
                        if change == "withdrawn":
                            self.status["epic_run"] = None
                        elif change == "replaced":
                            self.status["epic_run"] = {**self.epic, "id": "EPR-new"}
                        elif change == "paused":
                            self.status["epic_run"] = {**self.epic, "state": "paused"}
                        elif change == "HOLD":
                            self.task["judge_rounds"][0].update(verdict="HOLD", reason="Stop now")
                        elif change == "handoff":
                            self.handoff["id"] = "HOF-new"
                        elif change == "task target":
                            self.target = {**self.target, "run_id": "EPR-new"}
                        elif change == "handoff target":
                            self.handoff["target"] = {**self.target, "run_id": "EPR-earlier"}
                        elif change == "no current judge":
                            self.task["judge_rounds"][0]["current"] = False
                        elif change == "judge handoff":
                            self.task["judge_rounds"][0]["handoff_id"] = "HOF-other"
                        elif change == "run branch":
                            self.status["epic_run"] = {**self.epic, "branch": "epic/other"}
                        elif change == "judge sealed":
                            self.task["judge_rounds"][0]["sealed"] = True
                        elif change == "invalid judge":
                            self.task["judge_rounds"][0]["verdict"] = "unknown"
                        elif change == "task returned":
                            self.task["status"] = "in_progress"
                        elif change == "task moved":
                            self.task["epic_id"] = "FID-other"
                    return result

                try:
                    with self.assertRaises(RuntimeError):
                        merge_run_task("/practice", "agent:loop", self.epic, before,
                                       fid=self.fid, run=observe, repo="test/project")
                    self.assert_no_publication_or_merge()
                finally:
                    self.status = before
                    self.task = self.status["in_progress"]["epics"][0]["tasks"][0]
                    self.handoff = original_handoff
                    self.target = original_target

    def test_ordinary_draft_publication_skips_recorded_run_target(self):
        self.status["needs_you"] = [{"kind": "approval", "subject": {"id": "FID-task"}}]
        self.status["ci_candidates"] = []
        for current, recorded in ((None, self.target), (self.target, None), (self.target, self.target)):
            with self.subTest(current=current, recorded=recorded):
                self.calls.clear()
                shown = {"issue": {"parent_id": "FID-epic", "id": "FID-task", "lane": "routine"},
                         "target": current, "handoff": {**self.handoff, "target": recorded},
                         "merge_readiness": {"ready": True, "missing": [], "head": "b"*40, "required_github_checks": ["quality"]}}
                with mock.patch.object(loop, "fid", return_value=shown), \
                        mock.patch.object(loop, "run", side_effect=self.run_command), \
                        mock.patch.object(loop, "REPO", "test/project"):
                    self.assertFalse(loop.done("/practice", "agent:loop", self.status))
                self.assert_no_publication_or_merge()
                self.assertFalse(any(kind == "run" for kind, _ in self.calls), "ordinary route read a run PR")
                # Also exercise the ordinary merge entry independently of done.
                with mock.patch.object(loop, "run") as run, mock.patch.object(loop, "fid") as fid:
                    loop.merge_if_ready("/practice", "agent:loop", shown, fid=fid, run=run, repo="test/project")
                    run.assert_not_called()
                    fid.assert_not_called()

    def test_ordinary_draft_rechecks_run_target_and_handoff_after_pr_read(self):
        for change in ("task target", "handoff target", "handoff ID", "missing handoff"):
            with self.subTest(change=change):
                self.calls.clear()
                self.pr["isDraft"] = True
                status = {"needs_you": [{"kind": "approval", "subject": {"id": "FID-task"}}]}
                shown = {"issue": {"parent_id": "FID-epic", "id": "FID-task"}, "handoff": {**self.handoff, "target": None}}
                latest = copy.deepcopy(shown)
                if change == "task target":
                    latest["target"] = self.target
                elif change == "handoff target":
                    latest["handoff"]["target"] = self.target
                elif change == "handoff ID":
                    latest["handoff"]["id"] = "HOF-new"
                else:
                    latest["handoff"] = None
                with mock.patch.object(loop, "fid", side_effect=(shown, latest)), \
                        mock.patch.object(loop, "run", side_effect=self.run_command), \
                        mock.patch.object(loop, "REPO", "test/project"):
                    try:
                        result = loop.done("/practice", "agent:loop", status)
                    except RuntimeError as error:
                        self.fail(f"ordinary route did not skip stale hand-off: {error}")
                    except (TypeError, AttributeError) as error:
                        self.fail(f"ordinary route crashed on stale hand-off: {error}")
                    self.assertFalse(result)
                self.assert_no_publication_or_merge()

    def test_epic_judge_hold_stops_even_after_a_prior_attempt(self):
        self.task["epic_merge"] = {"attempt": {"id": "EMA-earlier"}, "observation": {"state": "CLOSED"}}
        self.task["judge_rounds"][0].update(verdict="HOLD", reason="Hold the new hand-off")
        with self.assertRaisesRegex(RuntimeError, "judge HOLD: Hold the new hand-off"):
            self.merge()
        self.assert_no_publication_or_merge()

    def test_epic_pending_ci_waits_without_stopping(self):
        for verb in ("epic-verify", "epic-record"):
            reply = {"contract_version": "fid-cli.v2", "operation": "merge." + verb, "ok": False,
                     "error": {"code": "done-ci-waiting", "retryable": True}}
            with mock.patch.object(loop.sp, "run", return_value=subprocess.CompletedProcess([], 3, "", json.dumps(reply))) as called, \
                    mock.patch.object(loop.time, "sleep") as sleep:
                with self.assertRaises(loop.FidFailure):
                    loop.fid("/practice", "merge", verb, deadline=loop.time.monotonic())
                called.assert_called_once()
                sleep.assert_not_called()
        fault = loop.FidFailure(("merge", "epic-verify"), {"error": {"code": "done-ci-waiting", "retryable": True}}, "pending main CI")
        with mock.patch.object(loop, "reconcile_pending", return_value=False), \
                mock.patch.object(loop, "fid", return_value=self.status), \
                mock.patch.object(loop, "refresh_run", side_effect=fault), \
                mock.patch.object(loop.time, "sleep") as sleep:
            self.assertEqual(loop.epic_step("/practice", "agent:loop", self.epic["id"]), (None, None, True))
            sleep.assert_called_once_with(15)
        with mock.patch.object(loop, "merge_run_task", side_effect=fault), \
                mock.patch.object(loop.time, "sleep") as sleep:
            self.assertTrue(loop.advance_epic("/practice", "agent:loop", self.epic, self.status))
            sleep.assert_called_once_with(15)

    def test_epic_pending_ci_during_clean_update_waits(self):
        fault = loop.FidFailure(("merge", "epic-record"), {"error": {"code": "done-ci-waiting", "retryable": True}}, "pending main CI")
        with mock.patch.object(loop, "merge_run_task", return_value="none"), \
                mock.patch.object(loop, "advance_run_update", side_effect=fault), \
                mock.patch.object(loop.time, "sleep") as sleep:
            self.assertTrue(loop.advance_epic("/practice", "agent:loop", self.epic, self.status))
            sleep.assert_called_once_with(15)

    def test_epic_first_judge_hold_allows_returned_builder_to_publish(self):
        returned = {"id": "RND-first", "handoff_id": self.handoff["id"], "reason": "Fix the safety check"}
        shown = {"target": self.target, "handoff": self.handoff, "issue": {"status": "in_progress"},
                 "working": {"hold_id": "HLD-build", "here": True, "lapsed": False},
                 "judge_rounds": [{**returned, "current": True, "verdict": "HOLD"}]}
        with mock.patch.object(loop, "fid", side_effect=lambda cwd, *args: self.status if args == ("status",) else shown):
            hold = ["--hold", "HLD-build", "--actor", "agent:loop"]
            loop.require_builder_publication("/practice", self.task, self.target, self.handoff, hold, returned)
            self.epic["state"] = "paused"
            with self.assertRaisesRegex(RuntimeError, "epic run EPR-run changed"):
                loop.require_builder_publication("/practice", self.task, self.target, self.handoff, hold, returned)

    def test_epic_check_definition_return_precedes_merge(self):
        # The judge approved the hand-off before a new path restriction
        # made it eligible for a deterministic return to the builder.
        returned = {"kind": "rework", "task": self.task, "target": self.target,
                    "check_path_rework": {"handoff_id": self.handoff["id"], "reason": "check definition: work.go"}}
        claimed = {**returned, "hold": {"id": "HLD-build"}}

        class ReachedBuilder(Exception):
            pass

        with tempfile.TemporaryDirectory() as tmp:
            build = str(Path(tmp) / "build")
            review = str(Path(tmp) / "review")
            Path(review).mkdir()
            git_dir = Path(tmp) / "git"
            git_dir.mkdir()
            env = {"LOOP_EPIC": self.epic["epic_id"], "LOOP_REVIEW_WORKTREE": review}
            def run(cwd, *args):
                replies = {("git", "rev-parse", "--show-toplevel"): build,
                           ("git", "rev-parse", "--absolute-git-dir"): str(git_dir),
                           ("git", "branch", "--show-current"): "task-branch",
                           ("git", "symbolic-ref", "--short", "refs/remotes/origin/HEAD"): "origin/trunk"}
                return replies[args]

            def fid(cwd, *args):
                if args[0] == "start":
                    self.assertEqual(args[1:5], ("--hold", "HLD-build", "--actor", "agent:sol-builder"))
                    return {"target": self.target}
                if args == ("show", self.task["id"]):
                    return {"issue": self.task}
                self.fail(f"unexpected fid call: {args}")

            with mock.patch.dict(os.environ, env, clear=True), \
                    mock.patch.object(loop, "ACTIVE", None), \
                    mock.patch.object(loop, "agent_settings"), \
                    mock.patch.object(loop, "require_trusted_runtime"), \
                    mock.patch.object(loop, "run", side_effect=run), \
                    mock.patch.object(loop, "print_pending", return_value=self.status), \
                    mock.patch.object(loop, "epic_step", return_value=(self.epic, self.status, False)), \
                    mock.patch.object(loop, "next_work", side_effect=[returned, {"kind": "none"},
                                                                      {"kind": "none"}, returned, claimed]) as select, \
                    mock.patch.object(loop, "fid", side_effect=fid), \
                    mock.patch.object(loop, "advance_epic", side_effect=AssertionError("merge attempted before path return")) as advance, \
                    mock.patch.object(loop, "agent", side_effect=ReachedBuilder) as agent:
                with self.assertRaises(ReachedBuilder):
                    loop.main(self.epic["id"], accepted=True)
                advance.assert_not_called()
                select.assert_called_with(build, "agent:sol-builder", "openai/gpt-6.1-sol", True)
                agent.assert_called_once()
                self.assertEqual(agent.call_args.args[:5], (build, "builder", "agent:sol-builder",
                                                            "openai/gpt-6.1-sol", claimed))

    def test_epic_unchanged_handoff_requires_judge_return_or_open_major(self):
        # A judge can ask for an explanation without requiring a code edit.
        # Ordinary unchanged rework still needs fresh major-finding evidence.
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "answers.json"
            path.write_text("[]")
            for judge_return in (True, False):
                with self.subTest(judge_return=judge_return), \
                        mock.patch.object(loop, "fid", return_value={"rounds": []}) as fid, \
                        mock.patch.object(loop, "print_pending") as pending:
                    kwargs = {"reviewed_epic": self.epic["epic_id"], "unchanged_handoff": self.handoff["id"],
                              "judge_return": judge_return}
                    if judge_return:
                        loop.record_answers(tmp, "agent:builder", self.task["id"], path, **kwargs)
                        pending.assert_called_once_with(tmp)
                    else:
                        with self.assertRaisesRegex(RuntimeError, "unchanged rework has no open major findings"):
                            loop.record_answers(tmp, "agent:builder", self.task["id"], path, **kwargs)
                        pending.assert_not_called()
                    fid.assert_called_once_with(tmp, "review", "list", self.task["id"])

    def test_epic_builder_publication_rechecks_run_and_reservation(self):
        # Drive the builder's draft creation/update and hand-off path. A run
        # can change while the agent checks work, lists PRs or pushes a branch.
        for action, change in (("list", "withdrawn"), ("list", "replaced"),
                               ("list", "paused"), ("list", "task target"),
                               ("list", "handoff"), ("list", "HOLD"),
                               ("list", "hold"), ("list", "state"), ("list", "missing hold"),
                               ("list", "wrong worktree"), ("list", "lapsed hold"), ("push", "withdrawn"),
                               ("push", "existing PR"), ("create", "withdrawn"),
                               ("edit", "withdrawn")):
            with self.subTest(action=action, change=change):
                calls = []
                status = copy.deepcopy(self.status)
                shown = {"target": self.target, "handoff": None, "issue": {"status": "in_progress"},
                         "working": {"hold_id": "HLD-build", "here": True, "lapsed": False}}
                prior = copy.deepcopy(self.handoff) if change == "HOLD" else None
                shown["handoff"] = prior
                task = {"id": "FID-task"}
                existing = action == "edit" or change == "existing PR"
                pr_url = self.handoff["pr"]

                def change_ledger():
                    if change in ("withdrawn", "existing PR"):
                        status["epic_run"] = None
                    elif change == "replaced":
                        status["epic_run"]["id"] = "EPR-new"
                    elif change == "paused":
                        status["epic_run"]["state"] = "paused"
                    elif change == "task target":
                        shown["target"] = None
                    elif change == "handoff":
                        shown["handoff"] = {"id": "HOF-new"}
                    elif change == "HOLD":
                        shown["judge_rounds"] = [{"current": True, "verdict": "HOLD", "reason": "Stop"}]
                    elif change == "hold":
                        shown["working"]["hold_id"] = "HLD-other"
                    elif change == "state":
                        shown["issue"]["status"] = "in_review"
                    elif change == "missing hold":
                        shown["working"] = None
                    elif change == "wrong worktree":
                        shown["working"]["here"] = False
                    elif change == "lapsed hold":
                        shown["working"]["lapsed"] = True

                def run(cwd, *args):
                    if args[:3] == ("gh", "pr", "list"):
                        op, result = "list", json.dumps([{"url": pr_url}] if existing else [])
                    elif args[:3] == ("gh", "pr", "view"):
                        op, result = "view", json.dumps({"baseRefName": self.target["branch"]})
                    elif args[:2] == ("git", "push"):
                        op, result = "push", ""
                    elif args[:3] == ("gh", "pr", "create"):
                        op, result = "create", pr_url
                    elif args[:3] == ("gh", "pr", "edit"):
                        op, result = "edit", ""
                    else:
                        self.fail(f"unexpected command: {args}")
                    calls.append(op)
                    if op == action:
                        change_ledger()
                    return result

                def fid(cwd, *args):
                    if args == ("status",):
                        return copy.deepcopy(status)
                    if args == ("show", "FID-task"):
                        return copy.deepcopy(shown)
                    if args[0] == "handoff":
                        calls.append("handoff")
                        return {}
                    self.fail(f"unexpected fid call: {args}")

                with mock.patch.object(loop, "fid", side_effect=fid), \
                        mock.patch.object(loop, "run", side_effect=run), \
                        mock.patch.object(loop, "pr_title", return_value="Task"), \
                        mock.patch.object(loop, "stop_if_head_returned"), \
                        mock.patch.object(loop, "REPO", "test/project"):
                    with self.assertRaises(Exception) as refusal:
                        loop.publish_task("/practice", task, self.target, "task-branch", prior, "b"*40,
                                          Path("report.md"), Path("output"), ["--hold", "HLD-build", "--actor", "agent:loop"])
                    self.assertIsInstance(refusal.exception, RuntimeError)
                allowed = {"list": [], "push": ["push"], "create": ["push", "create"],
                           "edit": ["push", "edit"]}[action]
                self.assertEqual([op for op in calls if op not in ("list", "view")], allowed)

    def test_ordinary_default_update_rechecks_route_before_push_and_handoff(self):
        import contextlib
        for when, change in (("check", "task target"), ("check", "handoff target"),
                             ("check", "handoff ID"), ("push", "task target"), ("none", "current")):
            with self.subTest(when=when, change=change):
                calls = []
                prior = {**self.handoff, "target": None}
                shown = {"target": None, "handoff": copy.deepcopy(prior)}
                work = {"task": {"id": "FID-task"}, "rework": {"handoff_id": prior["id"], "default_ref": "origin/trunk"}}
                def change_route():
                    if change == "task target":
                        shown["target"] = self.target
                    elif change == "handoff target":
                        shown["handoff"]["target"] = self.target
                    else:
                        shown["handoff"]["id"] = "HOF-new"
                def fid(cwd, *args):
                    if args == ("show", "FID-task"):
                        return copy.deepcopy(shown)
                    if args[0] == "check":
                        if when == "check":
                            change_route()
                        return {}
                    if args[0] == "handoff":
                        calls.append("handoff")
                        self.assertEqual(args[-2:], ("--run-id", ""))
                        return {}
                    self.fail(f"unexpected fid call: {args}")
                def run(cwd, *args):
                    if args[:2] == ("git", "status"):
                        return ""
                    if args[:2] == ("git", "rev-parse"):
                        return "c"*40
                    if args[:2] == ("git", "branch"):
                        return "task-branch"
                    if args[:2] == ("git", "push"):
                        calls.append("push")
                        if when == "push":
                            change_route()
                        return ""
                    self.fail(f"unexpected command: {args}")
                with mock.patch.object(loop, "fid", side_effect=fid), \
                        mock.patch.object(loop, "run", side_effect=run), \
                        mock.patch.object(loop, "next_work", return_value={"rework_fingerprint_unchanged": True}), \
                        mock.patch.object(loop, "update_heartbeat", return_value=contextlib.nullcontext()), \
                        mock.patch.object(loop.sp, "run", return_value=subprocess.CompletedProcess([], 0, "", "")):
                    args = ("/practice", "agent:loop", "model", work,
                            ["--hold", "HLD-build", "--actor", "agent:loop"], Path("output"), "task-branch")
                    if when == "none":
                        self.assertTrue(loop.clean_default_update(*args))
                    else:
                        with self.assertRaisesRegex(RuntimeError, "target or current hand-off changed"):
                            loop.clean_default_update(*args)
                expected = ["push", "handoff"] if when == "none" else ["push"] if when == "push" else []
                self.assertEqual(calls, expected)

    def test_builder_handoff_and_review_records_name_selected_bindings(self):
        task = {"id": "FID-task"}
        shown = {"target": self.target, "handoff": None, "issue": {"status": "in_progress"},
                 "working": {"hold_id": "HLD-build", "here": True, "lapsed": False}}
        calls = []
        def fid(cwd, *args):
            if args == ("status",):
                return self.status
            if args == ("show", "FID-task"):
                return shown
            calls.append(args)
            return {}
        def run(cwd, *args):
            if args[:3] == ("gh", "pr", "list"):
                return "[]"
            if args[:2] == ("git", "push"):
                return ""
            if args[:3] == ("gh", "pr", "create"):
                return self.handoff["pr"]
            self.fail(f"unexpected command: {args}")
        with tempfile.TemporaryDirectory(prefix="fid-run-bindings-") as tmp, \
                mock.patch.object(loop, "fid", side_effect=fid), \
                mock.patch.object(loop, "run", side_effect=run), \
                mock.patch.object(loop, "pr_title", return_value="Task"), \
                mock.patch.object(loop, "stop_if_head_returned"):
            output = Path(tmp)
            loop.publish_task("/practice", task, self.target, "task-branch", None, "b"*40,
                              output / "report.md", output, ["--hold", "HLD-build", "--actor", "agent:loop"])
            path = output / "review.json"
            path.write_text(json.dumps({"stream": "primary", "reviewer": {"actor": "agent:reviewer", "model": "claude/opus-5.5"}}))
            loop.record_review("/practice", "agent:reviewer", "claude/opus-5.5", task["id"], path,
                               "primary", "review-key", self.handoff["id"])
        self.assertEqual(calls[0], ("handoff", "--hold", "HLD-build", "--actor", "agent:loop", "--pr", self.handoff["pr"],
                                    "--idempotency-key", output.name + "-handoff", "--run-id", self.target["run_id"]))
        self.assertEqual(calls[1], ("review", "record", task["id"], "--input", str(output / "review-input.json"),
                                    "--actor", "agent:reviewer", "--idempotency-key", "review-key", "--handoff", self.handoff["id"]))

    def test_epic_requires_current_ci_candidate_before_publishing(self):
        original = self.status["ci_candidates"][0]
        for candidates in ([], [{**original, "handoff_id": "HOF-earlier"}],
                           [{**original, "head": "c"*40}], [{**original, "task_id": "FID-other"}],
                           [{**original, "required_checks": []}]):
            with self.subTest(candidates=candidates):
                self.calls.clear()
                self.status["ci_candidates"] = candidates
                self.pr["isDraft"] = True
                with self.assertRaisesRegex(RuntimeError, "no current configured CI candidate"):
                    self.merge()
                self.assert_no_publication_or_merge()
                self.assertFalse(any(kind == "run" for kind, _ in self.calls))

    def test_epic_never_requests_new_permission_for_pending_attempt(self):
        self.task["epic_merge"] = {"attempt": {"id": "EMA-task"}, "observation": None}
        self.assertEqual(self.merge(), "none")
        self.assertEqual(self.calls, [])

    def test_epic_merge_waits_for_all_checks(self):
        self.pending_ci = True
        try:
            outcome = self.merge()
        except RuntimeError as error:
            self.fail(f"incomplete CI should wait, got refusal: {error}")
        self.assertEqual(outcome, "waiting")
        self.assertFalse(any(kind == "fid" and args[:2] == ("merge", "epic-record") for kind, args in self.calls))
        self.assertEqual(self.sent(), [])
        self.pending_ci = False
        self.assertEqual(self.merge(), "merged")
        self.assertEqual(len(self.sent()), 1)

    def test_epic_requires_actions_job_even_with_green_commit_status(self):
        self.pending_ci = True
        self.status_checks = [{"context": "tests (3)", "state": "success"}]
        self.assertEqual(self.merge(), "waiting")
        self.assertFalse(any(kind == "fid" and args[:2] == ("merge", "epic-record") for kind, args in self.calls))
        self.assertEqual(self.sent(), [])

    def test_epic_waits_for_quality_before_returning_failed_shard(self):
        self.failed_shard = True
        candidate = self.status["ci_candidates"][0]
        for pending in ("queued", "missing", "skipped"):
            with self.subTest(quality=pending):
                self.quality = pending
                self.calls.clear()
                self.pr["isDraft"] = True
                self.task["status"] = "in_review"
                self.status["ci_candidates"] = [candidate]
                with mock.patch.object(loop, "fid", side_effect=self.fid), \
                        mock.patch.object(loop, "run", side_effect=self.run_command), \
                        mock.patch.object(loop, "REPO", "test/project"), \
                        mock.patch.object(loop, "backup_after_step") as backup, \
                        mock.patch.object(loop.time, "sleep") as pause:
                    self.assertTrue(loop.advance_epic("/practice", "agent:loop", self.epic, self.status))
                    pause.assert_called_once_with(15)
                    backup.assert_not_called()
                    self.assertFalse(any(kind == "fid" and args[:2] == ("rework", "ci-failure")
                                         for kind, args in self.calls))
                    self.quality = "failure"
                    try:
                        self.assertTrue(loop.advance_epic("/practice", "agent:loop", self.epic, self.status))
                    except RuntimeError as error:
                        self.fail(f"confirmed quality failure should return the run task: {error}")
                    backup.assert_called_once_with("/practice")
                    self.assertFalse(loop.advance_epic("/practice", "agent:loop", self.epic, self.status))
                self.assertEqual(sum(kind == "fid" and args[:2] == ("rework", "ci-failure")
                                     for kind, args in self.calls), 1)
                self.assertFalse(any(kind == "fid" and args[:2] == ("merge", "epic-record")
                                     for kind, args in self.calls))
                self.assertEqual(self.sent(), [])

    def test_epic_failed_shard_still_blocks_merge_with_green_quality(self):
        self.failed_shard = True
        with self.assertRaisesRegex(RuntimeError, r"GitHub check tests \(0\): failure"):
            self.merge()
        self.assertFalse(any(kind == "fid" and args[:2] == ("merge", "epic-record") for kind, args in self.calls))
        self.assertEqual(self.sent(), [])

    def test_epic_current_judge_hold_stops_before_publishing(self):
        self.task["judge_rounds"][0].update(verdict="HOLD", reason="Missing evidence from the reviewed tree")
        with self.assertRaisesRegex(RuntimeError, "FID-task: judge HOLD: Missing evidence from the reviewed tree"):
            self.merge()
        self.assertFalse(any(kind == "run" and args[:3] == ("gh", "pr", "ready") for kind, args in self.calls))
        self.assertFalse(any(kind == "fid" and args[:2] == ("merge", "epic-record") for kind, args in self.calls))
        self.assertEqual(self.sent(), [])

    def test_epic_current_judge_hold_stops_before_failed_ci(self):
        self.pr["isDraft"] = False
        self.quality = "failure"
        judge = self.task["judge_rounds"][0]
        judge.update(verdict="HOLD", reason="Missing evidence from the reviewed tree")
        with mock.patch.object(loop, "fid", side_effect=self.fid), \
                mock.patch.object(loop, "run", side_effect=self.run_command), \
                mock.patch.object(loop, "REPO", "test/project"), \
                mock.patch.object(loop, "backup_after_step") as backup:
            with self.assertRaisesRegex(RuntimeError, "FID-task: judge HOLD: Missing evidence from the reviewed tree"):
                loop.epic_step("/practice", "agent:loop", self.epic["id"])
            backup.assert_not_called()
            self.assertFalse(any(kind == "fid" and args[:2] in (("rework", "ci-failure"), ("merge", "epic-record"))
                                 for kind, args in self.calls))
            self.assertEqual(self.sent(), [])
            # An earlier HOLD does not stop an otherwise authorized CI return.
            judge["current"] = False
            try:
                _, _, again = loop.epic_step("/practice", "agent:loop", self.epic["id"])
            except RuntimeError as error:
                self.fail(f"stale judge HOLD stopped a valid CI return: {error}")
            self.assertTrue(again)
            self.assertEqual(self.task["status"], "in_progress")
            self.assertEqual(sum(kind == "fid" and args[:2] == ("rework", "ci-failure")
                                 for kind, args in self.calls), 1)
            backup.assert_called_once_with("/practice")

    def test_epic_rechecks_judge_before_returning_failed_ci(self):
        self.pr["isDraft"] = False
        self.quality = "failure"
        before = copy.deepcopy(self.status)
        self.task["judge_rounds"][0].update(verdict="HOLD", reason="New judge reason")
        with mock.patch.object(loop, "fid", side_effect=self.fid), \
                mock.patch.object(loop, "run", side_effect=self.run_command), \
                mock.patch.object(loop, "REPO", "test/project"), \
                mock.patch.object(loop, "backup_after_step") as backup:
            with self.assertRaisesRegex(RuntimeError, "FID-task: judge HOLD: New judge reason"):
                loop.advance_epic("/practice", "agent:loop", self.epic, before)
            backup.assert_not_called()
        self.assertFalse(any(kind == "fid" and args[:2] in (("rework", "ci-failure"), ("merge", "epic-record"))
                             for kind, args in self.calls))
        self.assertEqual(self.sent(), [])

    def test_ordinary_ci_return_skips_run_targets(self):
        self.pr["isDraft"] = False
        self.quality = "failure"
        # The task's current route and the recorded hand-off target are
        # independent. Either identifying a run excludes ordinary returns.
        cases = ((self.target, self.target), (self.target, None), (None, self.target))
        for current, handed in cases:
            with self.subTest(current=current, handed=handed):
                self.calls.clear()
                status = {"ci_candidates": [copy.deepcopy(self.status["ci_candidates"][0])],
                          "needs_you": []}
                shown = {"target": current, "handoff": {**self.handoff, "target": handed}}
                def fid_reply(cwd, *args):
                    if args == ("show", "FID-task"):
                        return shown
                    if args[:2] == ("rework", "ci-failure"):
                        self.fail("ordinary CI return touched run work")
                    return self.fid(cwd, *args)
                with mock.patch.object(loop, "fid", side_effect=fid_reply), \
                        mock.patch.object(loop, "run", side_effect=self.run_command), \
                        mock.patch.object(loop, "REPO", "test/project"):
                    self.assertFalse(loop.done("/practice", "agent:loop", status))

    def test_epic_ci_return_requires_matching_hand_off_target(self):
        self.pr["isDraft"] = False
        self.quality = "failure"
        for target in (None, {**self.target, "run_id": "EPR-earlier"},
                       {**self.target, "branch": "epic/other"}):
            with self.subTest(target=target):
                self.handoff["target"] = target
                candidate = copy.deepcopy(self.status["ci_candidates"][0])
                def fid_reply(cwd, *args):
                    if args[:2] == ("rework", "ci-failure"):
                        self.fail("CI return touched a hand-off outside the current run")
                    return self.fid(cwd, *args)
                with mock.patch.object(loop, "fid", side_effect=fid_reply), \
                        mock.patch.object(loop, "run", side_effect=self.run_command), \
                        mock.patch.object(loop, "REPO", "test/project"), \
                        mock.patch.object(loop, "backup_after_step") as backup:
                    _, _, again = loop.epic_step("/practice", "agent:loop", self.epic["id"])
                    self.assertFalse(again)
                    backup.assert_not_called()
                self.assertEqual(self.status["ci_candidates"], [candidate])

    def test_ci_return_rechecks_handoff_identity(self):
        self.pr["isDraft"] = False
        self.quality = "failure"
        ordinary = {**self.handoff, "target": None}
        for handoff in (None, {**ordinary, "id": "HOF-new"}, {**ordinary, "head": "c"*40}):
            with self.subTest(handoff=handoff):
                shown = {"handoff": handoff}
                def fid_reply(cwd, *args):
                    if args == ("show", "FID-task"):
                        return shown
                    if args[:2] == ("rework", "ci-failure"):
                        self.fail("CI return touched a replaced hand-off")
                    return self.fid(cwd, *args)
                with mock.patch.object(loop, "fid", side_effect=fid_reply), \
                        mock.patch.object(loop, "run", side_effect=self.run_command), \
                        mock.patch.object(loop, "REPO", "test/project"):
                    self.assertEqual(loop.return_failed_ci("/practice", "agent:loop", self.status), set())

    def test_epic_ci_return_rechecks_current_run_after_ci_observation(self):
        self.pr["isDraft"] = False
        self.quality = "failure"
        original = loop.required_ci_failures
        for changed in (None, {**self.epic, "state": "paused"}, {**self.epic, "id": "EPR-new"},
                        {**self.epic, "branch": "epic/other"}):
            with self.subTest(changed=changed):
                self.status["epic_run"] = self.epic
                def observe(*args):
                    result = original(*args)
                    self.status["epic_run"] = changed
                    return result
                def fid_reply(cwd, *args):
                    if args[:2] == ("rework", "ci-failure"):
                        self.fail("CI return proceeded after the run changed")
                    return self.fid(cwd, *args)
                with mock.patch.object(loop, "fid", side_effect=fid_reply), \
                        mock.patch.object(loop, "run", side_effect=self.run_command), \
                        mock.patch.object(loop, "REPO", "test/project"), \
                        mock.patch.object(loop, "required_ci_failures", side_effect=observe), \
                        mock.patch.object(loop, "backup_after_step") as backup:
                    with self.assertRaisesRegex(RuntimeError, "epic run EPR-run changed"):
                        loop.epic_step("/practice", "agent:loop", self.epic["id"])
                    backup.assert_not_called()

    def test_epic_ci_return_rechecks_judge_after_ci_observation(self):
        self.pr["isDraft"] = False
        self.quality = "failure"
        original = loop.required_ci_failures
        def observe(*args):
            result = original(*args)
            self.task["judge_rounds"][0].update(verdict="HOLD", reason="Judge finished during CI observation")
            return result
        with mock.patch.object(loop, "fid", side_effect=self.fid), \
                mock.patch.object(loop, "run", side_effect=self.run_command), \
                mock.patch.object(loop, "REPO", "test/project"), \
                mock.patch.object(loop, "required_ci_failures", side_effect=observe), \
                mock.patch.object(loop, "backup_after_step") as backup:
            with self.assertRaisesRegex(RuntimeError, "FID-task: judge HOLD: Judge finished during CI observation"):
                loop.epic_step("/practice", "agent:loop", self.epic["id"])
            backup.assert_not_called()
        self.assertFalse(any(kind == "fid" and args[:2] == ("rework", "ci-failure")
                             for kind, args in self.calls))

    def test_epic_ci_return_refusal_rechecks_run_and_judge(self):
        self.pr["isDraft"] = False
        self.quality = "failure"
        for change in ("withdrawn", "HOLD"):
            with self.subTest(change=change):
                self.calls.clear()
                self.status["epic_run"] = self.epic
                self.task["judge_rounds"][0].update(verdict="MERGE", reason="Ready")
                def fid(cwd, *args):
                    if args[:2] == ("rework", "ci-failure"):
                        self.calls.append(("fid", args))
                        if change == "withdrawn":
                            self.status["epic_run"] = None
                        else:
                            self.task["judge_rounds"][0].update(verdict="HOLD", reason="Stop during retry")
                        raise loop.FidFailure(args, {"error": {"code": "transition-not-permitted", "retryable": False}}, "refused")
                    return self.fid(cwd, *args)
                with mock.patch.object(loop, "fid", side_effect=fid), \
                        mock.patch.object(loop, "run", side_effect=self.run_command), \
                        mock.patch.object(loop, "REPO", "test/project"), \
                        mock.patch.object(loop, "backup_after_step") as backup:
                    diagnostic = "epic run EPR-run changed" if change == "withdrawn" else "judge HOLD: Stop during retry"
                    with self.assertRaisesRegex(RuntimeError, diagnostic):
                        loop.epic_step("/practice", "agent:loop", self.epic["id"])
                    backup.assert_not_called()
                self.assertEqual(sum(kind == "fid" and args[:2] == ("rework", "ci-failure")
                                     for kind, args in self.calls), 1)
                self.assert_no_publication_or_merge()

    def test_epic_merge_observes_even_a_lost_reply(self):
        self.assertEqual(self.merge(), "merged")
        self.assertEqual(len(self.sent()), 1)
        self.assertEqual(self.calls[-1], ("fid", ("merge", "epic-observe", "FID-task", "EMA-task", "--actor", "agent:loop")))

    def test_pending_attempt_is_only_observed_on_restart(self):
        self.task["epic_merge"] = {"attempt": {"id": "EMA-task"}, "observation": None}
        # Withdrawal removes the open run but must preserve the attempt.
        del self.status["epic_run"]
        self.assertTrue(reconcile_pending("/practice", "agent:loop", self.status, fid=self.fid))
        self.assertEqual(self.calls, [("fid", ("merge", "epic-observe", "FID-task", "EMA-task", "--actor", "agent:loop"))])
        self.refuse = "observe"
        with self.assertRaisesRegex(RuntimeError, "not confirmed"):
            reconcile_pending("/practice", "agent:loop", self.status, fid=self.fid)
        self.assertEqual(self.sent(), [])

    def test_epic_branch_created_at_approved_commit_and_verified(self):
        actual = refresh_run("/practice", "agent:loop", "EPR-run", fid=self.fid, run=self.run_command, repo="test/project")
        self.assertEqual(actual, {**self.epic, "update_needed": False})
        calls = self.calls
        creation = next(i for i, (kind, args) in enumerate(calls) if kind == "run" and "POST" in args)
        fetched = calls.index(("run", ("git", "fetch", "--no-tags", "origin",
                                      "refs/heads/epic/FID-epic:refs/remotes/origin/epic/FID-epic")))
        verify_call = ("fid", ("merge", "epic-verify", "FID-epic", "EPR-run", "--actor", "agent:loop"))
        self.assertIn(verify_call, calls)
        verification = calls.index(verify_call)
        self.assertLess(creation, fetched)
        self.assertLess(fetched, verification)

    def test_epic_branch_with_attempt_cannot_be_recreated(self):
        self.task["epic_merge"] = {"attempt": {"id": "EMA-task", "permit": {"request": {"target": self.target}}},
                                   "observation": {"in_epic": True}}
        with self.assertRaisesRegex(RuntimeError, "missing after a recorded attempt"):
            refresh_run("/practice", "agent:loop", "EPR-run", fid=self.fid, run=self.run_command, repo="test/project")
        self.assertFalse(any(kind == "run" and "POST" in args for kind, args in self.calls))

    def test_epic_scope_does_not_take_other_run(self):
        with mock.patch.dict(os.environ, {"LOOP_EPIC": "FID-other"}):
            self.assertIsNone(active_run(self.status))
            self.task["epic_merge"] = {"attempt": {"id": "EMA-task"}, "observation": None}
            self.assertFalse(reconcile_pending("/practice", "agent:loop", self.status, fid=self.fid))
            self.assertEqual(self.calls, [])

    def test_accepted_executable_is_pinned_before_switching_directories(self):
        with tempfile.TemporaryDirectory(prefix="fid-accepted-loop-") as tmp:
            root = Path(tmp)
            launch = root / "launch"
            launch.mkdir()
            (launch / ".git").mkdir()
            (launch / ".git/HEAD").write_text("ref: refs/heads/main\n")
            accepted = launch / "accepted-fid"
            accepted.write_text("#!/bin/sh\nprintf accepted")
            accepted.chmod(0o700)
            config = root / "config"
            (config / "fid").mkdir(parents=True)
            record = config / "fid/accepted-build.json"
            digest = "sha256:" + hashlib.sha256(accepted.read_bytes()).hexdigest()
            record.write_text(json.dumps({"current": "a"*40, "current_digest": digest,
                                          "previous": "", "previous_digest": "",
                                          "ledgers": [], "backup_folders": []}))
            other = root / "review"
            other.mkdir()
            previous = Path.cwd()
            try:
                os.chdir(launch)
                with mock.patch.dict(os.environ, {"LOOP_FID": "./accepted-fid", "XDG_CONFIG_HOME": str(config)}), \
                        mock.patch.object(tempfile, "tempdir", str(launch)):
                    with loop.pin_fid():
                        pinned = Path(os.environ["LOOP_FID"])
                        self.assertFalse(pinned.is_relative_to(launch), "private executable was stored inside a worktree")
                        try:
                            output = subprocess.check_output([pinned], cwd=other, text=True)
                        except OSError as error:
                            self.fail(f"accepted executable unavailable from review directory: {error}")
                        self.assertEqual(output, "accepted")
                        # A build can overwrite its output even when it lives
                        # outside every checkout (as make build does in /tmp).
                        accepted.write_text("#!/bin/sh\nprintf replacement")
                        self.assertEqual(subprocess.check_output([pinned], cwd=other, text=True), "accepted")
                    self.assertFalse(pinned.exists(), "private executable survived the loop's lifetime")
                    self.assertEqual(os.environ["LOOP_FID"], "./accepted-fid")
                    # A new launcher invocation must reject the overwritten
                    # source before yielding an executable, even with the
                    # original settings and no prior private copy.
                    with self.assertRaisesRegex(RuntimeError, "LOOP_FID does not match an accepted executable"):
                        with loop.pin_fid():
                            self.fail("a restart pinned the replacement")
                    record.unlink()
                    with self.assertRaisesRegex(RuntimeError, "LOOP_FID needs an accepted-build record"):
                        with loop.pin_fid():
                            self.fail("a restart without installation evidence pinned the replacement")
            finally:
                os.chdir(previous)

    def test_accepted_executable_can_use_recorded_rollback_build(self):
        with tempfile.TemporaryDirectory(prefix="fid-accepted-rollback-") as tmp:
            root = Path(tmp)
            config = root / ".config/fid"
            config.mkdir(parents=True)
            real = root / "fid"
            real.write_text("#!/bin/sh\nprintf rollback")
            real.chmod(0o700)
            digest = "sha256:" + hashlib.sha256(real.read_bytes()).hexdigest()
            record = config / "accepted-build.json"
            record.write_text(json.dumps({"current": "a"*40, "current_digest": "sha256:" + "a"*64,
                                          "previous": "b"*40, "previous_digest": digest,
                                          "ledgers": [], "backup_folders": []}))
            with mock.patch.dict(os.environ, {"HOME": str(root), "XDG_CONFIG_HOME": "", "LOOP_FID": str(real)}):
                try:
                    with loop.pin_fid() as accepted:
                        self.assertTrue(accepted)
                        self.assertEqual(subprocess.check_output([os.environ["LOOP_FID"]], text=True), "rollback")
                except RuntimeError as error:
                    self.fail(f"recorded rollback build refused: {error}")
                record.write_text("{")
                with self.assertRaisesRegex(RuntimeError, "cannot read fid's accepted-build record"):
                    with loop.pin_fid():
                        self.fail("invalid installation evidence was accepted")
                record.unlink()
                with loop.pin_fid() as accepted:
                    self.assertFalse(accepted)
                    self.assertEqual(subprocess.check_output([os.environ["LOOP_FID"]], text=True), "rollback")

    def test_launchers_ignore_checkout_and_user_python_modules(self):
        with tempfile.TemporaryDirectory(prefix="fid-loop-imports-") as tmp:
            root = Path(tmp)
            task = root / "task"
            task.mkdir()
            env = startup_env(root)
            env["PYTHONPATH"] = "."
            subprocess.run(["git", "init", "-q", "--template=", str(task)], env=env, check=True)
            journal = task / ".git/fid/journal"
            journal.mkdir(parents=True)
            (journal / "2026-12-26.jsonl").write_text('{"event_type":"project.initialized"}\n')
            user_site = Path(subprocess.check_output(
                [sys.executable, "-E", "-s", "-c", "import site; print(site.getusersitepackages())"],
                env=env, cwd=task, text=True).strip())
            user_site.mkdir(parents=True)
            marker = root / "untrusted-import"
            (task / "uuid.py").write_text(f"from pathlib import Path\nPath({str(marker)!r}).touch()\n"
                                         "raise RuntimeError('loaded checkout module')\n")
            (user_site / "probe.pth").write_text(f"import pathlib; pathlib.Path({str(marker)!r}).touch()\n")
            stub = root / "fid"
            stub.write_text("#!/bin/sh\nprintf 'fixture fid reached' >&2\nexit 7\n")
            stub.chmod(0o700)
            env["LOOP_FID"] = str(stub)
            for role in ("BUILDER", "REVIEWER", "JUDGE", "SEPARATE_REVIEWER"):
                env[f"LOOP_{role}_COMMAND"] = str(stub)
                env[f"LOOP_{role}_USAGE"] = "none"
            launch = root / "launch"
            (launch / ".git").mkdir(parents=True)
            with loop.builder_fid(launch, str(stub), [], base=task) as helper:
                for name, command in (
                    ("launcher", [str(Path(loop.__file__).resolve())]),
                    ("helper", [helper, "--json", "show", "FID-example"]),
                ):
                    with self.subTest(name=name):
                        marker.unlink(missing_ok=True)
                        result = subprocess.run(command, cwd=task, env=env, capture_output=True, text=True)
                        self.assertFalse(marker.exists(), "loaded a module from the task checkout or user site")
                        self.assertIn("fixture fid reached", result.stderr)

            # A manual invocation without the environment-isolation flag
            # must stop before importing any of the loop's modules. User
            # site processing, which happens before the script, is disabled
            # here so this specifically probes the script's startup guard.
            marker.unlink(missing_ok=True)
            result = subprocess.run([sys.executable, "-s", str(Path(loop.__file__).resolve())],
                                    cwd=task, env=env, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(marker.exists(), "unisolated manual invocation loaded a checkout module")
            self.assertIn("python3 -E -s", result.stderr)
            self.assertNotIn("fixture fid reached", result.stderr)

    def test_preapproved_route_requires_installation_evidence(self):
        # The journal is independent of both the executable and its projection.
        # An old or missing SQLite projection cannot hide a run or its attempts.
        for state, events in (
            ("open", ["epic.pre-approve"]),
            ("pending", ["epic.pre-approve", "epic.task-merge-attempted", "epic.withdraw"]),
            ("withdrawn", ["epic.pre-approve", "epic.withdraw"]),
        ):
            for scope in ("FID-epic", "FID-other"):
                with self.subTest(state=state, scope=scope), tempfile.TemporaryDirectory() as tmp:
                    root = Path(tmp)
                    env = startup_env(root)
                    env["LOOP_EPIC"] = scope
                    subprocess.run(["git", "init", "-q", "--template=", str(root)], env=env, check=True)
                    journal = root / ".git/fid/journal"
                    journal.mkdir(parents=True)
                    (journal / "2026-12-26.jsonl").write_text("".join(
                        json.dumps({"event_type": event}) + "\n" for event in events))
                    with mock.patch.dict(os.environ, env, clear=True), \
                            mock.patch.object(Path, "cwd", return_value=root), \
                            mock.patch.object(loop, "agent_settings"), \
                            mock.patch.object(loop, "fid") as fid, \
                            mock.patch.object(loop, "launch_epic_loop") as launch:
                        with self.assertRaisesRegex(RuntimeError, "requires an accepted fid executable"):
                            loop.main(accepted=False)
                        fid.assert_not_called()
                        launch.assert_not_called()
        with mock.patch.object(loop, "agent_settings"), \
                mock.patch.object(loop, "run", return_value="/practice"), \
                mock.patch.object(loop, "fid") as fid, \
                mock.patch.object(loop, "require_trusted_runtime") as trusted:
            with self.assertRaisesRegex(RuntimeError, "requires an accepted fid executable"):
                loop.main(self.epic["id"], accepted=False)
            trusted.assert_not_called()
            fid.assert_not_called()

    def test_unaccepted_ordinary_linked_worktree_can_start(self):
        with tempfile.TemporaryDirectory(prefix="fid-loop-ordinary-") as tmp:
            root, linked = Path(tmp) / "main", Path(tmp) / "linked"
            env = startup_env(Path(tmp))
            env.update(GIT_AUTHOR_NAME="fid test", GIT_AUTHOR_EMAIL="fid@example.test",
                       GIT_COMMITTER_NAME="fid test", GIT_COMMITTER_EMAIL="fid@example.test")
            subprocess.run(["git", "init", "-q", "--template=", str(root)], env=env, check=True)
            subprocess.run(["git", "-C", str(root), "commit", "--allow-empty", "-qm", "Initial"], env=env, check=True)
            subprocess.run(["git", "-C", str(root), "worktree", "add", "--detach", str(linked), "HEAD"],
                           env=env, check=True, capture_output=True)
            journal = root / ".git/fid/journal"
            journal.mkdir(parents=True)
            (journal / "00000001.jsonl").write_text('{"event_type":"project.initialized"}\n')
            (journal / "2026-12-26.jsonl").write_text('{"event_type":"epic.approve"}\n')
            (journal / "notes.jsonl").write_text("Ignored by fid's journal reader.")
            with mock.patch.dict(os.environ, env, clear=True), \
                    mock.patch.object(Path, "cwd", return_value=linked), \
                    mock.patch.object(loop, "agent_settings"), \
                    mock.patch.object(loop, "fid", side_effect=RuntimeError("ordinary status reached")) as fid:
                with self.assertRaisesRegex(RuntimeError, "ordinary status reached"):
                    loop.main(accepted=False)
                fid.assert_called_once_with(str(linked), "status")
                # The same worktree sees a newly approved run in the shared
                # canonical journal, even with no SQLite projection.
                fid.reset_mock()
                (journal / "2026-12-27.jsonl").write_text('{"event_type":"epic.pre-approve"}\n')
                with self.assertRaisesRegex(RuntimeError, "requires an accepted fid executable"):
                    loop.main(accepted=False)
                fid.assert_not_called()

    def test_unaccepted_startup_requires_readable_ordinary_journal(self):
        for history in (None, "", "{broken", '{"event_type": null}'):
            with self.subTest(history=history), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                env = startup_env(root)
                subprocess.run(["git", "init", "-q", "--template=", str(root)], env=env, check=True)
                if history is not None:
                    journal = root / ".git/fid/journal"
                    journal.mkdir(parents=True)
                    (journal / "2026-12-26.jsonl").write_text(history + "\n")
                with mock.patch.dict(os.environ, env, clear=True), \
                        mock.patch.object(Path, "cwd", return_value=root), \
                        mock.patch.object(loop, "agent_settings"), \
                        mock.patch.object(loop, "fid") as fid:
                    with self.assertRaisesRegex(RuntimeError, "requires an accepted fid executable"):
                        loop.main(accepted=False)
                    fid.assert_not_called()

    def test_unaccepted_restart_checks_new_pending_attempt_before_observing(self):
        # A later status read can see an attempt after the ordinary
        # preflight and batch. Keep the fresh status refusal as well.
        del self.status["epic_run"]
        before = copy.deepcopy(self.status)
        self.task["epic_merge"] = {"attempt": {"id": "EMA-task"}, "observation": None}
        statuses = iter((before, self.status))

        def fid_reply(cwd, *args):
            if args == ("status",):
                return next(statuses)
            if args[0] == "next":
                return {"kind": "none"}
            if args[0] == "done":
                return {"outcomes": []}
            self.fail(f"unaccepted startup ran {args}")

        with mock.patch.object(loop, "agent_settings"), \
                mock.patch.object(loop, "run", return_value="/practice"), \
                mock.patch.object(loop, "require_ordinary_journal"), \
                mock.patch.object(loop, "fid", side_effect=fid_reply) as fid:
            with self.assertRaisesRegex(RuntimeError, "requires an accepted fid executable"):
                loop.main(accepted=False)
            self.assertEqual([call.args[1] for call in fid.call_args_list], ["status", "next", "done", "status"])

    def test_shared_build_output_requires_installation_evidence(self):
        with tempfile.TemporaryDirectory(prefix="fid-accepted-shared-") as tmp:
            root = Path(tmp)
            def copy_fixture(_, destination):
                destination.write_text("#!/bin/sh\nprintf replacement")
            with mock.patch.dict(os.environ, {"XDG_CONFIG_HOME": str(root), "LOOP_FID": "/tmp/fid"}), \
                    mock.patch.object(loop.shutil, "which", return_value="/tmp/fid"), \
                    mock.patch.object(loop.shutil, "copyfile", side_effect=copy_fixture):
                with self.assertRaisesRegex(RuntimeError, "LOOP_FID needs an accepted-build record"):
                    with loop.pin_fid():
                        self.fail("a shared build output was pinned without installation evidence")
