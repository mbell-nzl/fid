"""Process-boundary tests for bringing main into an epic."""
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest import mock

import loop
from loop_epic import advance_run_update, pending_attempts, prepare_update_repair
from selftest_epic import startup_env


class EpicUpdateTest(unittest.TestCase):
    def setUp(self):
        env = mock.patch.dict(os.environ, {"LOOP_EPIC": "FID-epic", "LOOP_EPIC_UPDATE_REASON": ""})
        env.start()
        self.addCleanup(env.stop)
        self.epic = {"id": "EPR-run", "epic_id": "FID-epic", "branch": "epic/FID-epic",
                     "state": "current", "update_needed": True}
        self.update = {"epic_id": "FID-epic", "base": "a" * 40,
                       "main": {"ref": "origin/trunk", "commit": "b" * 40},
                       "tree": "c" * 40, "conflicts": [], "reason": "all planned tasks are in the epic"}
        self.head = "d" * 40
        self.pr = "https://github.com/test/project/pull/7"
        self.status = {"epic_run": self.epic, "in_progress": {"tasks": [], "epics": []}}
        self.receipt = {"id": "EMA-update", "method": "merge", "attribution": "epic-pre-approval",
                        "permit": {"update": self.update, "task_id": "", "actor": "agent:loop", "repository": "test/project",
                                   "request": {"handoff_id": "", "pr": self.pr, "head": self.head, "base": self.update["base"],
                                               "target": {"run_id": "EPR-run", "branch": "epic/FID-epic"}}}}
        self.calls = []

    def fid(self, cwd, *args):
        self.calls.append(("fid", args))
        if args[:2] == ("merge", "epic-update"):
            return {"state": "clean", "update": self.update, "required_checks": ["quality"]}
        if args == ("status",):
            return self.status
        if args[:2] == ("merge", "epic-record"):
            self.assertIn("--handoff", args)
            self.assertEqual(args[args.index("--handoff") + 1], "")
            return self.receipt
        if args[:2] == ("merge", "epic-observe"):
            self.assertEqual(args[2:4], ("FID-epic", "EMA-update"))
            return {"attempt_id": "EMA-update", "commit": {"sha": "e" * 40}, "in_epic": True}
        self.fail(f"unexpected fid call {args}")

    def run_command(self, cwd, *args):
        self.calls.append(("run", args))
        if args[:2] == ("git", "ls-remote"):
            return ""
        if args[:2] == ("git", "commit-tree"):
            self.assertEqual(args[2:7], ("c" * 40, "-p", "a" * 40, "-p", "b" * 40))
            return self.head
        if args[:2] == ("git", "push"):
            self.assertTrue(args[-1].startswith(self.head + ":refs/heads/fid-update/"))
            return ""
        if args[:2] == ("git", "show"):
            return " ".join(["c" * 40, "a" * 40, "b" * 40])
        if args[:3] == ("gh", "pr", "list"):
            return "[]"
        if args[:3] == ("gh", "pr", "create"):
            self.assertEqual(args[args.index("--base") + 1], "epic/FID-epic")
            return self.pr
        if args[:3] == ("gh", "pr", "view"):
            return json.dumps({"number": 7, "state": "OPEN", "isDraft": False, "headRefOid": self.head,
                               "baseRefName": "epic/FID-epic", "baseRefOid": self.update["base"]})
        self.fail(f"unexpected command {args}")

    def test_clean_update_sends_only_after_fid_authorizes_exact_tree(self):
        with mock.patch("loop_epic.github_checks") as checks, mock.patch("loop_epic.attempt_merge", return_value=("sent", "", "")) as send:
            self.assertEqual(advance_run_update(".", "agent:loop", self.epic, self.status, fid=self.fid,
                                                run=self.run_command, repo="test/project"), "merged")
        checks.assert_called_once()
        send.assert_called_once_with(".", "test/project", 7, self.head, self.run_command)
        self.assertEqual(self.calls[-1][1][:4], ("merge", "epic-observe", "FID-epic", "EMA-update"))

    def test_different_update_receipt_never_sends(self):
        self.receipt["permit"]["update"] = {**self.update, "tree": "f" * 40}
        with mock.patch("loop_epic.github_checks"), mock.patch("loop_epic.attempt_merge", return_value=("sent", "", "")) as send:
            with self.assertRaisesRegex(RuntimeError, "differs from the exact clean proposal"):
                advance_run_update(".", "agent:loop", self.epic, self.status, fid=self.fid,
                                   run=self.run_command, repo="test/project")
        send.assert_not_called()

    def test_failed_clean_update_requests_repair_for_pinned_tips(self):
        from loop_merge import RequiredCheckFailed
        original = self.fid

        def fid(cwd, *args):
            if "--repair" in args:
                self.assertEqual(args[args.index("--base") + 1], self.update["base"])
                self.assertEqual(args[args.index("--main") + 1], self.update["main"]["commit"])
                self.assertIn("quality", args[args.index("--early") + 1])
                return {"state": "repair", "update": {**self.update, "repair_id": "FID-repair"}}
            return original(cwd, *args)

        def run(cwd, *args):
            if args[:3] == ("gh", "pr", "close"):
                self.assertEqual(args[3], self.pr)
                return ""
            return self.run_command(cwd, *args)

        with mock.patch("loop_epic.github_checks", side_effect=RequiredCheckFailed("quality failed")), mock.patch("loop_epic.attempt_merge") as send:
            self.assertEqual(advance_run_update(".", "agent:loop", self.epic, self.status, fid=fid,
                                               run=run, repo="test/project"), "repair")
        send.assert_not_called()

    def test_conflict_creates_repair_without_publishing_clean_pr(self):
        with mock.patch.object(self, "fid", return_value={"state": "repair", "update": {**self.update, "repair_id": "FID-repair"}}):
            self.assertEqual(advance_run_update(".", "agent:loop", self.epic, self.status, fid=self.fid,
                                                run=self.run_command, repo="test/project"), "repair")
        self.assertEqual(self.calls, [])

    def test_pinned_conflict_merge_is_prepared_and_resumed(self):
        with tempfile.TemporaryDirectory(prefix="fid-update-repair-") as tmp:
            root = Path(tmp) / "repo"
            root.mkdir()
            env = startup_env(Path(tmp))
            env.update(GIT_AUTHOR_NAME="fid test", GIT_AUTHOR_EMAIL="fid@example.test",
                       GIT_COMMITTER_NAME="fid test", GIT_COMMITTER_EMAIL="fid@example.test",
                       GIT_CEILING_DIRECTORIES=str(root.parent), GIT_ALLOW_PROTOCOL="file")

            def run(cwd, *args, allowed=(0,)):
                self.assertEqual(args[0], "git")
                return loop.run(cwd, *args, allowed=allowed, env=env)

            def git(*args):
                return run(root, "git", *args)

            def commit(content):
                (root / "conflict.txt").write_text(content)
                git("add", "conflict.txt")
                git("commit", "-qm", content)
                return git("rev-parse", "HEAD")

            git("init", "-q", "--template=", "-b", "trunk")
            start = commit("original")
            main = commit("main")
            issue = {"id": "FID-repair", "title": "Repair the update", "spec_md_path": None}
            branch = loop.task_branch(issue)
            git("switch", "-c", branch, start)
            base = commit("epic")
            repair = {"base": base, "main": {"commit": main}}
            prepare_update_repair(root, repair, run=run)
            self.assertEqual(git("rev-parse", "HEAD"), base)
            self.assertEqual(git("rev-parse", "--verify", "MERGE_HEAD"), main)
            self.assertTrue(git("ls-files", "-u", "--", "conflict.txt"))
            (root / "conflict.txt").write_text("partial resolution")
            loop.resume_update_repair(root, {"issue": issue, "epic_repair": repair}, run=run)
            self.assertEqual(git("branch", "--show-current"), branch)
            self.assertEqual(git("rev-parse", "--verify", "MERGE_HEAD"), main)
            self.assertEqual((root / "conflict.txt").read_text(), "partial resolution")
            git("add", "conflict.txt")
            git("commit", "-qm", "resolve")
            self.assertEqual(git("show", "-s", "--format=%P", "HEAD").split(), [base, main])

    def test_pending_update_is_reconciled_even_after_withdrawal(self):
        self.status.pop("epic_run")
        self.status["epic_updates"] = [{"attempt": self.receipt, "observation": None}]
        self.assertEqual(list(pending_attempts(self.status)), [({"id": "FID-epic", "epic_id": "FID-epic"}, "EMA-update")])


if __name__ == "__main__":
    unittest.main()
