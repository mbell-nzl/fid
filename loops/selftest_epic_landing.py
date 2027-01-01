"""Landing draft publication, evidence collection and ordinary merge refusal."""
import contextlib
import io
import json
import unittest
from unittest import mock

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
        pr["isDraft"] = True
        for field, wrong in (
            ("url", "https://github.com/other/project/pull/17"),
            ("isCrossRepository", True),
            ("headRefName", "task"),
            ("baseRefName", "other"),
            ("headRefOid", "d" * 40),
            ("baseRefOid", "d" * 40),
        ):
            with self.subTest(field=field), mock.patch.dict(pr, {field: wrong}):
                with self.assertRaisesRegex(RuntimeError, "exact open same-repository draft"):
                    loop_epic.landing_pull_request(".", epic, binding, run=run, repo="test/project")
        self.assertFalse(any(c[:3] == ("gh", "pr", "ready") for c in calls))

    def test_ordinary_publication_leaves_epic_draft_alone(self):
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

        # Main advanced while collection was waiting for draft CI. There
        # is no current binding until the next update enters the epic.
        plan.update(state="collect", ci_current=False)
        result.clear()
        result.update(state="not-due", records=[], ci_current=False,
                      missing_checks=[], missing_validations=[])
        self.assertTrue(loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=run,
                                                  repo="test/project", backup=backups.append))
        self.assertEqual(len(verified), 1)
        self.assertEqual(backups, [".", ".", "."])

    def test_collection_refuses_incomplete_or_changed_evidence(self):
        epic = {"id": "EPR-run", "epic_id": "FID-epic", "branch": "epic/FID-epic",
                "state": "current", "base": {"ref": "origin/trunk", "commit": "a" * 40}}
        binding = {"epic_id": epic["epic_id"], "run_id": epic["id"], "approval_id": epic["id"],
                   "head": "b" * 40, "base": "a" * 40, "tree": "c" * 40}
        plan = {"binding": binding, "state": "collect", "records": [], "missing_checks": ["unit"],
                "missing_validations": [], "ci_current": False}
        result = {**plan, "records": [{"id": "ELE-check"}], "missing_checks": [],
                  "missing_validations": [{"id": "V2", "verifier": "check:unit", "state": "missing"}],
                  "ci_current": True}
        passed = {"validation_id": "V2", "commit": binding["head"], "outcome": "passed"}
        verification = {"landing": binding, "checks": [passed]}
        cases = [
            ("failed local check", {"missing_checks": ["unit"]}, {}, "checks need attention"),
            ("failed validation", {}, {"checks": [{**passed, "outcome": "failed"}]}, "validation failed"),
            ("other-head validation", {}, {"checks": [{**passed, "commit": "d" * 40}]}, "validation failed"),
            ("missing validation", {}, {"checks": []}, "validation failed"),
            ("changed validation binding", {}, {"landing": {**binding, "head": "d" * 40}}, "validation failed"),
            ("missing CI", {"ci_current": False}, {}, "CI has no current receipt"),
            ("changed collection binding", {"binding": {**binding, "head": "d" * 40}}, {}, "binding changed"),
        ]
        url = "https://github.com/test/project/pull/17"
        for name, collection_change, verification_change, reason in cases:
            with self.subTest(case=name):
                calls = []

                def fid(cwd, *args):
                    calls.append(args)
                    if args == ("status",):
                        return {"epic_run": epic}
                    if args[:2] == ("merge", "epic-landing"):
                        return {**result, **collection_change} if "--pr" in args else plan
                    if args[:3] == ("epic", "validation", "verify"):
                        return {**verification, **verification_change}
                    self.fail(f"unexpected fid call {args}")

                with mock.patch.dict("os.environ", {"LOOP_EPIC": epic["epic_id"]}), \
                        mock.patch.object(loop_epic, "landing_pull_request", return_value=url):
                    with self.assertRaisesRegex(RuntimeError, reason):
                        loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=mock.Mock(),
                                                  repo="test/project", backup=mock.Mock())
                if collection_change.get("missing_checks") or "binding" in collection_change:
                    self.assertFalse(any(c[:3] == ("epic", "validation", "verify") for c in calls))

    def test_ordinary_merge_refuses_even_a_ready_epic_head(self):
        import loop_merge

        head = "b" * 40
        shown = {"issue": {"id": "FID-task", "lane": "standard"},
                 "handoff": {"id": "HOF-task", "head": head, "base": "a" * 40,
                             "pr": "https://github.com/test/project/pull/17"},
                 "merge_readiness": {"ready": True, "missing": [], "head": head,
                                     "required_github_checks": ["quality"]}}
        pr = {"headRefOid": head, "headRefName": "epic/FID-epic", "baseRefName": "trunk",
              "isDraft": False, "state": "OPEN", "number": 17}

        def command(cwd, *args, **kwargs):
            if args[:3] == ("gh", "pr", "view"):
                return json.dumps(pr)
            if args[:2] == ("gh", "api"):
                if "/check-runs?" in args[2]:
                    return json.dumps([{"check_runs": [{"name": "quality", "id": 1, "head_sha": head,
                                                        "status": "completed", "completed_at": "2026-12-30T00:00:00Z",
                                                        "conclusion": "success"}]}])
                if "/status?" in args[2]:
                    return json.dumps([{"sha": head, "statuses": []}])
                if args[2] == "repos/test/project/pulls/17/merge":
                    self.assertIn("PUT", args)
                    self.assertIn("sha=" + head, args)
                    return "HTTP/2 200 OK\n\n" + json.dumps(
                        {"merged": True, "sha": "d" * 40, "message": "Pull Request successfully merged"})
            if args[:2] == ("git", "symbolic-ref"):
                return "refs/remotes/origin/trunk"
            if args[:2] == ("git", "fetch"):
                return ""
            if args[:2] == ("git", "rev-parse"):
                return shown["handoff"]["base"]
            self.fail(f"unexpected command {args} {kwargs}")

        run, fid = mock.Mock(side_effect=command), mock.Mock(return_value={"id": "MGA-attempt"})
        with contextlib.redirect_stdout(io.StringIO()) as output:
            loop_merge.merge_if_ready(".", "agent:loop", shown, fid=fid, run=run, repo="test/project")
        self.assertIn("epic landing drafts require whole-epic acceptance", output.getvalue())
        run.assert_called_once_with(".", "gh", "pr", "view", shown["handoff"]["pr"], "--repo", "test/project",
                                    "--json", "headRefOid,headRefName,baseRefName,isDraft,state,number")
        fid.assert_not_called()

        # A normal task branch with otherwise identical facts can merge.
        pr["headRefName"] = "task"
        run.reset_mock()
        with contextlib.redirect_stdout(io.StringIO()) as output:
            loop_merge.merge_if_ready(".", "agent:loop", shown, fid=fid, run=run, repo="test/project")
        self.assertIn("merged automatically", output.getvalue())
        self.assertTrue(any(c.args[1:4] == ("gh", "api", "repos/test/project/pulls/17/merge") for c in run.call_args_list))
        self.assertEqual([c.args[1:3] for c in fid.call_args_list], [("merge", "record"), ("merge", "finish")])

    def test_landing_collection_obeys_disk_guard(self):
        import loop

        with mock.patch.object(loop, "check_disk_space", side_effect=RuntimeError("disk guard")), \
                mock.patch.object(loop.sp, "run") as subprocess:
            with self.assertRaisesRegex(RuntimeError, "disk guard"):
                loop.fid(".", "merge", "epic-landing", "FID-epic", "EPR-run", "--pr", "draft")
        subprocess.assert_not_called()
