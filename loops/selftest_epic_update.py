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
        if args[:3] == ("gh", "api", "repos/test/project/pulls?state=open&base=epic%2FFID-epic&per_page=100"):
            return "[[]]"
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

        failure = {"check": "quality", "run_id": 21, "attempt": 2, "url": "https://github.com/test/project/actions/runs/21/job/22", "check_run_id": 23}
        with mock.patch("loop_epic.github_checks", side_effect=RequiredCheckFailed("quality failed")), \
                mock.patch("loop_merge.observe_required_failures", return_value=[failure]) as observe, \
                mock.patch("loop_epic.attempt_merge") as send:
            self.assertEqual(advance_run_update(".", "agent:loop", self.epic, self.status, fid=fid,
                                               run=run, repo="test/project"), "repair")
        send.assert_not_called()
        self.assertEqual(observe.call_count, 2)
        for call in observe.call_args_list:
            candidate = call.args[1]
            self.assertEqual(candidate["head"], self.head)
            self.assertEqual(candidate["pr"], self.pr)
            self.assertEqual(candidate["required_checks"], ["quality"])

    def test_failure_disappearing_on_confirmation_does_not_create_repair(self):
        from loop_merge import RequiredCheckFailed
        failure = {"check": "quality", "run_id": 21, "attempt": 2, "url": "https://github.com/test/project/actions/runs/21/job/22", "check_run_id": 23}
        with mock.patch("loop_epic.github_checks", side_effect=RequiredCheckFailed("quality failed")), \
                mock.patch("loop_merge.observe_required_failures", side_effect=[[failure], []]) as observe, \
                mock.patch("loop_epic.attempt_merge") as send:
            self.assertEqual(advance_run_update(".", "agent:loop", self.epic, self.status, fid=self.fid,
                                                run=self.run_command, repo="test/project"), "waiting")
        self.assertEqual(observe.call_count, 2)
        self.assertFalse(any("--repair" in args or args[:3] == ("gh", "pr", "close") for _, args in self.calls))
        send.assert_not_called()

    def test_main_ci_becomes_pending_before_repair_creation(self):
        from loop_merge import RequiredCheckFailed
        failure = {"check": "quality", "run_id": 21, "attempt": 2, "url": "https://github.com/test/project/actions/runs/21/job/22", "check_run_id": 23}

        def fid(cwd, *args):
            if "--repair" in args:
                self.calls.append(("fid", args))
                return {"state": "waiting"}
            return self.fid(cwd, *args)

        with mock.patch("loop_epic.github_checks", side_effect=RequiredCheckFailed("quality failed")), \
                mock.patch("loop_merge.observe_required_failures", return_value=[failure]), \
                mock.patch("loop_epic.attempt_merge") as send:
            self.assertEqual(advance_run_update(".", "agent:loop", self.epic, self.status, fid=fid,
                                                run=self.run_command, repo="test/project"), "waiting")
        self.assertTrue(any("--repair" in args for _, args in self.calls))
        self.assertFalse(any(args[:3] == ("gh", "pr", "close") for _, args in self.calls))
        send.assert_not_called()

    def test_pending_main_ci_waits_without_publication(self):
        with mock.patch.object(self, "fid", return_value={"state": "waiting"}):
            self.assertEqual(advance_run_update(".", "agent:loop", self.epic, self.status, fid=self.fid,
                                                run=self.run_command, repo="test/project"), "waiting")
        self.assertEqual(self.calls, [])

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

    def test_landing_fix_starts_at_epic_tip_and_keeps_partial_work(self):
        with tempfile.TemporaryDirectory(prefix="fid-landing-fix-") as tmp:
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

            git("init", "-q", "--template=", "-b", "trunk")
            git("commit", "--allow-empty", "-qm", "main")
            main = git("rev-parse", "HEAD")
            issue = {"id": "FID-fix", "title": "Fix whole epic", "spec_md_path": None}
            branch = loop.task_branch(issue)
            git("switch", "-c", branch)
            path = root / "work.go"
            path.write_text("epic work")
            git("add", "work.go")
            git("commit", "-qm", "epic")
            base = git("rev-parse", "HEAD")
            repair = {"base": base, "main": {"commit": main}, "landing_fix": {"review_id": "ELR-review"}}
            prepare_update_repair(root, repair, run=run)
            self.assertEqual(git("rev-parse", "HEAD"), base)
            self.assertEqual(run(root, "git", "rev-parse", "-q", "--verify", "MERGE_HEAD", allowed=(0, 1)), "")
            path.write_text("partly fixed")
            loop.resume_update_repair(root, {"issue": issue, "epic_repair": repair}, run=run)
            self.assertEqual(path.read_text(), "partly fixed")
            self.assertEqual(git("rev-parse", "HEAD"), base)

            # A different main tip is not part of the pinned epic base.
            other_main = git("commit-tree", main + "^{tree}", "-p", main, "-m", "Later main")
            wrong_main = {**repair, "main": {"commit": other_main}}
            with self.assertRaisesRegex(RuntimeError, "landing fix base does not include its pinned main commit"):
                prepare_update_repair(root, wrong_main, run=run)
            with self.assertRaisesRegex(RuntimeError, "landing fix branch has lost its pinned base or main commit"):
                loop.resume_update_repair(root, {"issue": issue, "epic_repair": wrong_main}, run=run)
            self.assertEqual(git("rev-parse", "HEAD"), base)
            self.assertEqual(path.read_text(), "partly fixed")

            # The repair branch must also retain the epic base itself.
            git("reset", "--hard", main)
            with self.assertRaisesRegex(RuntimeError, "landing fix branch has lost its pinned base or main commit"):
                loop.resume_update_repair(root, {"issue": issue, "epic_repair": repair}, run=run)
            self.assertEqual(git("rev-parse", "HEAD"), main)

    def test_resume_exact_proposal_and_pass_early_reason(self):
        branch = f"fid-update/{self.epic['id']}/{self.update['base']}-{self.update['main']['commit']}"
        existing = {"url": self.pr, "state": "OPEN", "baseRefName": self.epic["branch"], "headRefOid": self.head}

        def run(cwd, *args):
            if args[:2] == ("git", "ls-remote"):
                return f"{self.head} refs/heads/{branch}"
            if args[:2] == ("git", "fetch"):
                self.calls.append(("run", args))
                return ""
            if args[:3] == ("gh", "pr", "list"):
                return json.dumps([existing])
            self.assertNotIn(args[:2], [("git", "commit-tree"), ("git", "push")])
            self.assertNotEqual(args[:3], ("gh", "pr", "create"))
            return self.run_command(cwd, *args)

        with mock.patch.dict(os.environ, {"LOOP_EPIC_UPDATE_REASON": "next task needs main"}), \
                mock.patch("loop_epic.github_checks"), mock.patch("loop_epic.attempt_merge", return_value=("sent", "", "")):
            self.assertEqual(advance_run_update(".", "agent:loop", self.epic, self.status, fid=self.fid,
                                                run=run, repo="test/project"), "merged")
        for _, args in (call for call in self.calls if call[1][:2] in (("merge", "epic-update"), ("merge", "epic-record"))):
            self.assertEqual(args[-2:], ("--early", "next task needs main"))
        self.assertTrue(any(args[:2] == ("git", "fetch") for _, args in self.calls))

    def test_refuse_closed_mismatched_and_draft_proposals(self):
        for change in ({"state": "CLOSED"}, {"headRefOid": "e" * 40}, {"baseRefName": "trunk"}, {"isDraft": True}):
            with self.subTest(change=change):
                existing = {"url": self.pr, "state": "OPEN", "baseRefName": self.epic["branch"], "headRefOid": self.head}
                existing.update(change)

                def run(cwd, *args):
                    if args[:3] == ("gh", "pr", "list"):
                        return json.dumps([existing])
                    if args[:3] == ("gh", "pr", "view"):
                        return json.dumps({**existing, "number": 7, "baseRefOid": self.update["base"]})
                    return self.run_command(cwd, *args)

                with mock.patch("loop_epic.github_checks") as checks, mock.patch("loop_epic.attempt_merge", return_value=("sent", "", "")) as send:
                    with self.assertRaisesRegex(RuntimeError, "differs from the exact open proposal|must be a ready PR"):
                        advance_run_update(".", "agent:loop", self.epic, self.status, fid=self.fid, run=run, repo="test/project")
                checks.assert_not_called()
                send.assert_not_called()

    def test_superseded_proposals_closed_while_new_ci_waits(self):
        from loop_merge import ChecksPending

        def proposal(number, branch, owner="test/project", base="epic/FID-epic"):
            return {"number": number, "state": "open", "html_url": f"https://github.com/test/project/pull/{number}",
                    "head": {"ref": branch, "repo": {"full_name": owner}},
                    "base": {"ref": base, "repo": {"full_name": "test/project"}}}

        current = f"fid-update/EPR-run/{'a' * 40}-{'b' * 40}"
        earlier = f"fid-update/EPR-run/{'a' * 40}-{'e' * 40}"
        old_run = f"fid-update/EPR-old/{'a' * 40}-{'e' * 40}"
        malformed = "fid-update/EPR-run/something-else"
        pages = [[proposal(7, current), proposal(8, earlier), proposal(9, old_run)],
                 [proposal(10, earlier, "someone/fork"), proposal(11, earlier, base="trunk"),
                  proposal(12, malformed), proposal(13, f"fid-update/EPR-run/{'e' * 40}-{'f' * 40}"),
                  proposal(14, f"fid-update/EPR-run/{'a' * 40}-{'9' * 40}")]]
        closed = []

        def run(cwd, *args, allowed=(0,)):
            if args[:2] == ("git", "merge-base"):
                # The different proposal whose main tip is a descendant
                # belongs to a newer inspection and must stay open.
                return args[3] if args[2] == "9" * 40 else args[2]
            if args[:3] == ("gh", "api", "repos/test/project/pulls?state=open&base=epic%2FFID-epic&per_page=100"):
                self.assertIn("--paginate", args)
                return json.dumps(pages)
            if args[:3] == ("gh", "pr", "close"):
                closed.append(args[3])
                return ""
            return self.run_command(cwd, *args)

        with mock.patch("loop_epic.github_checks", side_effect=ChecksPending("new CI pending")), mock.patch("loop_epic.attempt_merge") as send:
            self.assertEqual(advance_run_update(".", "agent:loop", self.epic, self.status, fid=self.fid,
                                                run=run, repo="test/project"), "waiting")
        self.assertEqual(closed, ["https://github.com/test/project/pull/8", "https://github.com/test/project/pull/13"])
        send.assert_not_called()

    def test_no_update_while_task_is_active(self):
        for state in ("in_progress", "in_review"):
            with self.subTest(state=state):
                self.status["in_progress"]["tasks"] = [{"id": "FID-task", "epic_id": self.epic["epic_id"], "status": state}]
                self.assertEqual(advance_run_update(".", "agent:loop", self.epic, self.status, fid=self.fid,
                                                    run=self.run_command, repo="test/project"), "none")
                self.assertEqual(self.calls, [])

    def test_pending_update_is_reconciled_even_after_withdrawal(self):
        self.status.pop("epic_run")
        self.status["epic_updates"] = [{"attempt": self.receipt, "observation": None}]
        self.assertEqual(list(pending_attempts(self.status)), [({"id": "FID-epic", "epic_id": "FID-epic"}, "EMA-update")])


if __name__ == "__main__":
    unittest.main()
