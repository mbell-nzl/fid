"""Landing draft publication uses the recorded endpoints."""
import json
import unittest

import loop_epic


class EpicLandingTest(unittest.TestCase):
    def test_publish_and_recover_draft_without_marking_ready(self):
        epic = {"id": "EPR-run", "epic_id": "FID-epic", "branch": "epic/FID-epic",
                "base": {"ref": "origin/trunk", "commit": "a" * 40}}
        binding = {"head": "b" * 40, "base": "a" * 40}
        url = "https://github.com/test/project/pull/17"
        pr = {"number": 17, "url": url, "state": "OPEN", "isDraft": True,
              "headRefOid": binding["head"], "baseRefOid": binding["base"],
              "headRefName": epic["branch"], "baseRefName": "trunk", "isCrossRepository": False}
        calls = []
        prs = []

        def run(cwd, *args):
            calls.append(args)
            if args[:3] == ("gh", "pr", "list"):
                return json.dumps(prs)
            if args[:3] == ("gh", "pr", "create"):
                self.assertIn("--draft", args)
                self.assertEqual(args[args.index("--base") + 1], "trunk")
                self.assertEqual(args[args.index("--head") + 1], epic["branch"])
                prs.append(pr)
                return url
            if args[:3] == ("gh", "pr", "view"):
                return json.dumps(pr)
            self.fail(f"unexpected command {args}")

        for _ in range(2):
            self.assertEqual(loop_epic.landing_pull_request(".", epic, binding, run=run, repo="test/project"), url)
        self.assertEqual(sum(c[:3] == ("gh", "pr", "create") for c in calls), 1)
        pr["isDraft"] = False
        with self.assertRaisesRegex(RuntimeError, "draft"):
            loop_epic.landing_pull_request(".", epic, binding, run=run, repo="test/project")
        self.assertFalse(any(c[:3] == ("gh", "pr", "ready") for c in calls))

    def test_ordinary_publication_leaves_epic_draft_alone(self):
        from unittest import mock
        import loop

        shown = {"issue": {"id": "FID-task", "parent_id": "FID-other"},
                 "handoff": {"id": "HOF-task", "pr": "https://github.com/test/project/pull/17"}}
        status = {"needs_you": [{"kind": "approval", "subject": {"id": "FID-task"}}]}

        def run(cwd, *args):
            if args[:3] == ("gh", "pr", "view"):
                return json.dumps({"isDraft": True, "headRefName": "epic/FID-epic"})
            self.fail(f"ordinary publication touched the landing draft: {args}")

        with mock.patch.object(loop, "fid", return_value=shown), mock.patch.object(loop, "run", side_effect=run), \
                mock.patch.object(loop, "verify_epics"), mock.patch.object(loop, "return_failed_ci", return_value=set()), \
                mock.patch.dict("os.environ", {"LOOP_EPIC": ""}):
            loop.done(".", "agent:loop", status)

    def test_collection_runs_before_landing_validation_while_draft_ci_waits(self):
        from unittest import mock
        env = mock.patch.dict("os.environ", {"LOOP_EPIC": "FID-epic"})
        env.start()
        self.addCleanup(env.stop)
        epic = {"id": "EPR-run", "epic_id": "FID-epic", "branch": "epic/FID-epic",
                "state": "current", "base": {"ref": "origin/trunk", "commit": "a" * 40}}
        binding = {"epic_id": epic["epic_id"], "run_id": epic["id"], "approval_id": epic["id"],
                   "head": "b" * 40, "base": "a" * 40, "tree": "c" * 40}
        url = "https://github.com/test/project/pull/17"
        pr = {"number": 17, "url": url, "state": "OPEN", "isDraft": True, "headRefOid": binding["head"],
              "baseRefOid": binding["base"], "headRefName": epic["branch"], "baseRefName": "trunk",
              "isCrossRepository": False}
        plan = {"binding": binding, "state": "collect", "records": [], "missing_checks": ["unit"],
                "missing_validations": [{"id": "V2", "verifier": "check:unit", "state": "missing"}],
                "ci_current": False}
        result = {**plan, "state": "waiting-ci", "records": [{"id": "ELE-check"}], "missing_checks": []}
        verified = []
        backups = []

        def fid(cwd, *args):
            if args == ("status",):
                return {"epic_run": epic}
            if args[:2] == ("merge", "epic-landing"):
                if "--pr" in args:
                    self.assertEqual(args[-6:], ("--pr", url, "--head", binding["head"], "--base", binding["base"]))
                    return result
                return plan
            if args[:3] == ("epic", "validation", "verify"):
                verified.append(args)
                return {"landing": binding, "checks": [{"validation_id": "V2", "commit": binding["head"], "outcome": "passed"}]}
            self.fail(f"unexpected fid call {args}")

        def run(cwd, *args):
            if args[:3] == ("gh", "pr", "list"):
                return json.dumps([pr])
            if args[:3] == ("gh", "pr", "view"):
                return json.dumps(pr)
            self.fail(f"unexpected GitHub call {args}")

        self.assertTrue(loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=run, repo="test/project", backup=backups.append))
        self.assertEqual(len(verified), 1)
        self.assertEqual(verified[0][3:6], (epic["epic_id"], "--actor", "agent:loop"))
        self.assertEqual(backups, [".", "."])
        result.update(state="complete", missing_validations=[], ci_current=True)
        plan.update(result)
        self.assertFalse(loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=run, repo="test/project", backup=backups.append))
        self.assertEqual(len(verified), 1)

    def test_landing_collection_obeys_disk_guard(self):
        from unittest import mock
        import loop

        with mock.patch.object(loop, "check_disk_space", side_effect=RuntimeError("disk guard")), \
                mock.patch.object(loop.sp, "run") as subprocess:
            with self.assertRaisesRegex(RuntimeError, "disk guard"):
                loop.fid(".", "merge", "epic-landing", "FID-epic", "EPR-run", "--pr", "draft")
        subprocess.assert_not_called()
