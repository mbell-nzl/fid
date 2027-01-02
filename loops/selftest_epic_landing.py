"""Landing draft publication, evidence collection and ordinary merge refusal."""
import contextlib
import io
import json
import tempfile
from copy import deepcopy
from pathlib import Path
import unittest
from unittest import mock

import loop_epic
from selftest_epic import startup_env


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

        self.assertTrue(loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=run, repo="test/project", backup=backups.append, review_step=mock.Mock()))
        self.assertEqual(len(verified), 1)
        self.assertEqual(verified[0][3:6], (epic["epic_id"], "--actor", "agent:loop"))
        self.assertEqual(backups, [".", "."])
        result.update(state="complete", missing_validations=[], ci_current=True, whole_review={"next": "complete"})
        plan.update(result)
        self.assertFalse(loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=run, repo="test/project", backup=backups.append, review_step=mock.Mock()))
        self.assertEqual(len(verified), 1)

        # Main advanced while collection was waiting for draft CI. There
        # is no current binding until the next update enters the epic.
        plan.update(state="collect", ci_current=False)
        result.clear()
        result.update(state="not-due", records=[], ci_current=False,
                      missing_checks=[], missing_validations=[])
        self.assertTrue(loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=run,
                                                  repo="test/project", backup=backups.append, review_step=mock.Mock()))
        self.assertEqual(len(verified), 1)
        self.assertEqual(backups, [".", ".", "."])

    def test_whole_review_runs_only_after_current_checks_and_ci(self):
        epic = {"id": "EPR-run", "epic_id": "FID-epic", "branch": "epic/FID-epic",
                "state": "current", "base": {"ref": "origin/trunk", "commit": "a" * 40}}
        binding = {"epic_id": epic["epic_id"], "run_id": epic["id"], "approval_id": epic["id"],
                   "head": "b" * 40, "base": "a" * 40, "tree": "c" * 40}
        url = "https://github.com/test/project/pull/17"
        page = {"next": "primary", "commits": [binding["head"]], "records": []}
        plan = {"binding": binding, "state": "collect", "records": [], "missing_checks": [],
                "missing_validations": [{"id": "V1", "verifier": "human", "state": "missing"}],
                "ci_current": False, "whole_review": page}
        result = {**plan, "state": "waiting-ci"}
        review_step = mock.Mock(return_value=True)

        def fid(cwd, *args):
            if args == ("status",):
                return {"epic_run": epic}
            return result if "--pr" in args else plan

        with mock.patch.dict("os.environ", {"LOOP_EPIC": epic["epic_id"]}), \
                mock.patch.object(loop_epic, "landing_pull_request", return_value=url):
            self.assertTrue(loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=mock.Mock(),
                            repo="test/project", backup=mock.Mock(), review_step=review_step))
            review_step.assert_not_called()
            result.update(state="collect", ci_current=True)
            self.assertTrue(loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=mock.Mock(),
                            repo="test/project", backup=mock.Mock(), review_step=review_step))
            review_step.assert_called_once_with(binding, page, url)
            review_step.reset_mock()
            page["next"] = "complete"
            self.assertFalse(loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=mock.Mock(),
                             repo="test/project", backup=mock.Mock(), review_step=review_step))
            review_step.assert_not_called()
            page["next"] = "changes"
            with self.assertRaisesRegex(RuntimeError, "requests changes"):
                loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=mock.Mock(),
                            repo="test/project", backup=mock.Mock(), review_step=review_step)
            review_step.assert_not_called()

    def test_landing_fix_returns_to_task_selection(self):
        epic = {"id": "EPR-run", "epic_id": "FID-epic", "branch": "epic/FID-epic",
                "state": "current", "base": {"ref": "origin/trunk", "commit": "a" * 40}}
        binding = {"epic_id": epic["epic_id"], "run_id": epic["id"], "approval_id": epic["id"],
                   "head": "b" * 40, "base": "a" * 40, "tree": "c" * 40}
        plan = {"binding": binding, "state": "collect", "records": [], "missing_checks": [],
                "missing_validations": [], "ci_current": False}
        result = {**plan, "state": "repair", "repair_id": "FID-fix"}
        backup, review_step = mock.Mock(), mock.Mock()

        def fid(cwd, *args):
            if args == ("status",):
                return {"epic_run": epic}
            if args[:2] == ("merge", "epic-landing"):
                return result if "--pr" in args else plan
            self.fail(f"unexpected fid call {args}")

        with mock.patch.dict("os.environ", {"LOOP_EPIC": epic["epic_id"]}), \
                mock.patch.object(loop_epic, "landing_pull_request", return_value="https://github.com/test/project/pull/17"):
            self.assertTrue(loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=mock.Mock(),
                            repo="test/project", backup=backup, review_step=review_step))
        backup.assert_called_once_with(".")
        review_step.assert_not_called()

        # A repair response must identify the task to which the loop returns.
        backup.reset_mock()
        del result["repair_id"]
        for fields in ({}, {"repair_id": ""}, {"repair_id": 123}):
            with self.subTest(fields=fields), mock.patch.dict(result, fields), \
                    mock.patch.dict("os.environ", {"LOOP_EPIC": epic["epic_id"]}), \
                    mock.patch.object(loop_epic, "landing_pull_request", return_value="https://github.com/test/project/pull/17"):
                with self.assertRaisesRegex(RuntimeError, "landing repair without its work item"):
                    loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=mock.Mock(),
                                             repo="test/project", backup=backup, review_step=review_step)
            backup.assert_not_called()
            review_step.assert_not_called()

    def test_failed_local_landing_checks_wait_for_draft_ci(self):
        epic = {"id": "EPR-run", "epic_id": "FID-epic", "branch": "epic/FID-epic",
                "state": "current", "base": {"ref": "origin/trunk", "commit": "a" * 40}}
        binding = {"epic_id": epic["epic_id"], "run_id": epic["id"], "approval_id": epic["id"],
                   "head": "b" * 40, "base": "a" * 40, "tree": "c" * 40}
        plan = {"binding": binding, "state": "collect", "records": [], "missing_checks": ["unit"],
                "missing_validations": [{"id": "V2", "verifier": "check:unit", "state": "missing"}],
                "ci_current": False}
        result = {**plan, "state": "waiting-ci", "records": [{"id": "ELE-failed"}]}
        backup, review_step = mock.Mock(), mock.Mock()

        def fid(cwd, *args):
            if args == ("status",):
                return {"epic_run": epic}
            if args[:2] == ("merge", "epic-landing"):
                return result if "--pr" in args else plan
            self.fail(f"unexpected fid call {args}")

        def advance():
            return loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=mock.Mock(),
                                            repo="test/project", backup=backup, review_step=review_step)

        with mock.patch.dict("os.environ", {"LOOP_EPIC": epic["epic_id"]}), \
                mock.patch.object(loop_epic, "landing_pull_request", return_value="https://github.com/test/project/pull/17"):
            self.assertTrue(advance())
            backup.assert_called_once_with(".")
            review_step.assert_not_called()
            # Green draft CI still cannot excuse the failed local check.
            plan.update(result, state="collect")
            result.update(state="collect", ci_current=True)
            with self.assertRaisesRegex(RuntimeError, "checks need attention: unit.*--retry-failed-checks"):
                advance()
            review_step.assert_not_called()
            # A completed, confirmed CI failure returns to task selection.
            result.update(state="repair", repair_id="FID-fix", ci_current=False)
            self.assertTrue(advance())
            self.assertEqual(backup.call_count, 2)
            review_step.assert_not_called()

    def test_failed_check_validation_waits_for_draft_ci(self):
        epic = {"id": "EPR-run", "epic_id": "FID-epic", "branch": "epic/FID-epic",
                "state": "current", "base": {"ref": "origin/trunk", "commit": "a" * 40}}
        binding = {"epic_id": epic["epic_id"], "run_id": epic["id"], "approval_id": epic["id"],
                   "head": "b" * 40, "base": "a" * 40, "tree": "c" * 40}
        result = {"binding": binding, "state": "waiting-ci", "records": [], "missing_checks": [],
                  "missing_validations": [{"id": "V2", "verifier": "check:unit", "state": "missing"}],
                  "ci_current": False}
        check = {"validation_id": "V2", "commit": binding["head"], "outcome": "failed"}
        backup, review_step = mock.Mock(), mock.Mock()
        verified = mock.Mock(return_value={"landing": binding, "checks": [check]})

        def fid(cwd, *args):
            if args == ("status",):
                return {"epic_run": epic}
            if args[:2] == ("merge", "epic-landing"):
                return result if "--pr" in args else {**result, "state": "collect"}
            if args[:3] == ("epic", "validation", "verify"):
                return verified(*args)
            self.fail(f"unexpected fid call {args}")

        def advance():
            return loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=mock.Mock(),
                                            repo="test/project", backup=backup, review_step=review_step)

        with mock.patch.dict("os.environ", {"LOOP_EPIC": epic["epic_id"]}), \
                mock.patch.object(loop_epic, "landing_pull_request", return_value="https://github.com/test/project/pull/17"):
            # A verification on the wrong head is still refused while CI waits.
            check["commit"] = "d" * 40
            with self.assertRaisesRegex(RuntimeError, "validation failed or changed head"):
                advance()
            check["commit"] = binding["head"]
            verified.reset_mock()
            backup.reset_mock()

            self.assertTrue(advance())
            verified.assert_called_once()
            backup.assert_called_once_with(".")
            review_step.assert_not_called()

            # The next plan reflects the failed receipt. The executor could
            # pass on retry, but the loop must not call it again.
            result["missing_validations"][0]["state"] = "failed"
            check["outcome"] = "passed"
            self.assertTrue(advance())
            verified.assert_called_once()
            backup.assert_called_once_with(".")
            result.update(state="collect", ci_current=True)
            with self.assertRaisesRegex(RuntimeError, "validation failed"):
                advance()
            verified.assert_called_once()
            backup.assert_called_once_with(".")
            review_step.assert_not_called()

            # Red draft CI can still return the failed combination for repair.
            result.update(state="repair", repair_id="FID-fix", ci_current=False)
            self.assertTrue(advance())
            verified.assert_called_once()
            self.assertEqual(backup.call_count, 2)
            review_step.assert_not_called()

    def test_successful_check_validation_refreshes_before_review(self):
        epic = {"id": "EPR-run", "epic_id": "FID-epic", "branch": "epic/FID-epic",
                "state": "current", "base": {"ref": "origin/trunk", "commit": "a" * 40}}
        binding = {"epic_id": epic["epic_id"], "run_id": epic["id"], "approval_id": epic["id"],
                   "head": "b" * 40, "base": "a" * 40, "tree": "c" * 40}
        url = "https://github.com/test/project/pull/17"
        page = {"next": "primary", "commits": [binding["head"]], "records": []}
        plan = {"binding": binding, "state": "collect", "records": [], "missing_checks": [],
                "missing_validations": [{"id": "V2", "verifier": "check:unit", "state": "missing"}],
                "ci_current": True, "whole_review": page}
        calls = []

        def fid(cwd, *args):
            calls.append(args)
            if args == ("status",):
                return {"epic_run": epic}
            if args[:2] == ("merge", "epic-landing"):
                return plan
            if args[:3] == ("epic", "validation", "verify"):
                # The plan returned before verification remains a snapshot.
                return {"landing": binding, "checks": [{"validation_id": "V2", "commit": binding["head"], "outcome": "passed"}]}
            self.fail(f"unexpected fid call {args}")

        review_step = mock.Mock(return_value=True)
        with mock.patch.dict("os.environ", {"LOOP_EPIC": epic["epic_id"]}), \
                mock.patch.object(loop_epic, "landing_pull_request", return_value=url):
            self.assertTrue(loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=mock.Mock(),
                            repo="test/project", backup=mock.Mock(), review_step=review_step))
            self.assertEqual(calls[-1][:3], ("epic", "validation", "verify"))
            review_step.assert_not_called()
            # On the next pass the refreshed plan has the receipt.
            plan["missing_validations"] = []
            self.assertTrue(loop_epic.advance_landing(".", "agent:loop", epic, fid=fid, run=mock.Mock(),
                            repo="test/project", backup=mock.Mock(), review_step=review_step))
            review_step.assert_called_once_with(binding, page, url)
            self.assertEqual(sum(c[:3] == ("epic", "validation", "verify") for c in calls), 1)

    def test_whole_review_discards_a_session_when_the_binding_or_stage_moves(self):
        import loop

        epic = {"id": "EPR-run", "epic_id": "FID-epic"}
        binding = {"head": "b" * 40, "base": "a" * 40}
        page = {"next": "primary"}
        roles = {"primary": ("agent:reviewer", "openai/gpt-test")}
        submission = {"review": {"stream": "primary"}, "binding": binding}
        recorded = {"binding": binding, "whole_review": {"next": "rollback", "records": [{"kind": "primary", "current": True}]}}
        for fresh, update_needed in (({"binding": {**binding, "head": "c" * 40}, "whole_review": {"next": "primary"}}, False),
                                     ({"binding": binding, "whole_review": {"next": "rollback"}}, False),
                                     ({"binding": None}, True)):
            with self.subTest(fresh=fresh), tempfile.TemporaryDirectory() as directory, \
                    mock.patch.object(loop, "run", return_value=directory), \
                    mock.patch.object(loop, "landing_review_session", return_value=submission) as session, \
                    mock.patch.object(loop, "refresh_run", return_value={"update_needed": update_needed}), \
                    mock.patch.object(loop, "fid", side_effect=[fresh, recorded]) as fid, \
                    mock.patch.object(loop, "backup_after_step") as backup:
                self.assertTrue(loop.landing_review_step("build", "review", "agent:loop", epic, binding,
                                page, "draft", roles))
                session.assert_called_once()
                fid.assert_called_once_with("build", "merge", "epic-landing", "FID-epic", "EPR-run", "--actor", "agent:loop")
                backup.assert_not_called()
                self.assertEqual(list(Path(directory).rglob("review-input.json")), [])

    def test_whole_review_waits_for_default_ci_after_a_session(self):
        import loop

        epic = {"id": "EPR-run", "epic_id": "FID-epic"}
        binding = {"head": "b" * 40}
        failure = loop.FidFailure(("merge", "epic-verify"), {"error": {"code": "done-ci-waiting", "retryable": True}}, "wait")
        with tempfile.TemporaryDirectory() as directory, \
                mock.patch.object(loop, "run", return_value=directory), \
                mock.patch.object(loop, "landing_review_session", return_value={"binding": binding}), \
                mock.patch.object(loop, "refresh_run", side_effect=failure), \
                mock.patch.object(loop, "fid") as fid:
            try:
                waiting = loop.landing_review_step("build", "review", "agent:loop", epic, binding,
                            {"next": "primary"}, "draft", {"primary": ("agent:reviewer", "openai/gpt-test")})
            except loop.FidFailure as error:
                self.fail(f"retryable default CI should keep the loop waiting: {error}")
            self.assertTrue(waiting)
            fid.assert_not_called()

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
                                                  repo="test/project", backup=mock.Mock(), review_step=mock.Mock())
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


class EpicLandingReviewSessionTest(unittest.TestCase):
    def setUp(self):
        import loop

        self.loop = loop
        temp = tempfile.TemporaryDirectory(prefix="fid-landing-review-")
        self.addCleanup(temp.cleanup)
        root = Path(temp.name)
        self.env = startup_env(root)
        self.env.update(GIT_AUTHOR_NAME="fid test", GIT_AUTHOR_EMAIL="fid@example.test",
                        GIT_COMMITTER_NAME="fid test", GIT_COMMITTER_EMAIL="fid@example.test",
                        GIT_CEILING_DIRECTORIES=str(root), GIT_ALLOW_PROTOCOL="file")
        self.review = root / "review"
        self.review.mkdir()
        self.real_run = loop.run
        self.git("init", "-q", "--template=", "-b", "trunk")
        self.tracked = self.review / "work.txt"
        self.tracked.write_text("base")
        self.git("add", "work.txt")
        self.git("commit", "-qm", "Base")
        base = self.git("rev-parse", "HEAD")
        self.tracked.write_text("epic")
        self.git("commit", "-qam", "Epic")
        head = self.git("rev-parse", "HEAD")
        self.binding = {"epic_id": "FID-epic", "run_id": "EPR-run", "approval_id": "EPR-run",
                        "base": base, "head": head, "tree": self.git("rev-parse", "HEAD^{tree}")}
        self.git("checkout", "--detach", base)
        self.launch = root / "trusted"
        prompt = self.launch / "loops/prompts/epic-review.md"
        prompt.parent.mkdir(parents=True)
        prompt.write_text("Trusted review instructions")
        self.output = root / "sessions"
        self.output.mkdir()
        self.default_commit = base
        self.report = {"epic_id": "FID-epic", "sections": [
            {"heading": "REVIEWS", "facts": [{"text": "task review receipt"}, {"text": "ELR-primary · whole epic · primary"}]},
            {"heading": "OPEN FINDINGS", "facts": [{"text": "task finding"}, {"text": "ELR-primary · whole epic · minor finding"}]},
            {"heading": "REVIEWER OPINION", "facts": [{"text": "Primary opinion"}]},
            {"heading": "CHECKS BY COMMIT", "facts": [{"text": "unit passed"}]},
        ]}
        self.page = {"commits": [head], "approved_plan": {"tasks": []}, "required_profiles": ["code", "test-adequacy"],
                     "records": [{"kind": "primary", "assessment": {"rollback": "Primary rollback"}}]}
        self.patch("run", self.git_run)
        self.patch("fid", self.read_report)
        self.patch("instruction_checkout", self.instructions)
        self.patch("agent_settings", lambda role: (["stub-agent"], "none"))
        self.agent = self.patch("launch_agent", self.stub_agent)

    def patch(self, name, side_effect):
        patch = mock.patch.object(self.loop, name, side_effect=side_effect)
        mocked = patch.start()
        self.addCleanup(patch.stop)
        return mocked

    def git_run(self, cwd, *args):
        self.assertEqual(args[0], "git")
        self.assertEqual(cwd, self.review)
        return self.real_run(cwd, *args, env=self.env)

    def git(self, *args):
        return self.git_run(self.review, "git", *args)

    def read_report(self, cwd, *args):
        self.assertEqual(args, ("epic", "report", self.binding["epic_id"]))
        return deepcopy(self.report)

    @contextlib.contextmanager
    def instructions(self, cwd):
        yield self.launch, self.default_commit, self.env, ()

    def stub_agent(self, cwd, launch, actor, model, hold, output, command, usage_format, env, worktrees):
        self.assertEqual(self.git("rev-parse", "HEAD"), self.binding["head"])
        self.assertEqual(self.git("branch", "--show-current"), "")
        self.assertEqual(launch, self.launch)
        context = json.loads((output / "context.json").read_text())
        # The loop should use the identity of the launched session, even
        # when a structured agent response claims a different identity.
        Path(env["LOOP_REVIEW"]).write_text(json.dumps({"review": {"stream": context["stream"],
            "reviewer": {"actor": "agent:other", "model": "other/model", "session_id": "other-session"},
            "purpose": "Stub review"}, "binding": {"head": "wrong"}}))

    def session(self, stream="primary", name=None):
        output = self.output / (name or stream + "-session")
        output.mkdir()
        return self.loop.landing_review_session(self.review, self.review, "agent:reviewer", "openai/gpt-test",
                                                stream, self.binding, self.page, "draft", output)

    def test_dirty_review_checkout_is_refused_before_launch(self):
        (self.review / "untracked.txt").write_text("local work")
        with self.assertRaisesRegex(RuntimeError, "clean review worktree"):
            self.session()
        self.agent.assert_not_called()
        self.assertEqual(self.git("rev-parse", "HEAD"), self.binding["base"])

    def test_changed_default_is_refused_before_launch(self):
        self.default_commit = self.binding["head"]
        with self.assertRaisesRegex(RuntimeError, "default branch changed"):
            self.session()
        self.agent.assert_not_called()

    def test_reviewer_checkout_changes_are_refused(self):
        for change in ("edit", "move"):
            with self.subTest(change=change):
                self.git("reset", "--hard", self.binding["base"])

                def modify(*args):
                    self.stub_agent(*args)
                    if change == "edit":
                        self.tracked.write_text("reviewer edited work")
                    else:
                        self.git("checkout", "--detach", self.binding["base"])

                self.agent.side_effect = modify
                # Each attempt uses a fresh output directory.
                with self.assertRaisesRegex(RuntimeError, "reviewer changed the reviewed checkout"):
                    self.session(name=change)

    def test_review_context_and_submission_identity(self):
        for stream in ("primary", "separate", "judge"):
            with self.subTest(stream=stream):
                submission = self.session(stream)
                self.assertEqual(submission["binding"], self.binding)
                self.assertEqual(submission["review"]["reviewer"], {"actor": "agent:reviewer", "model": "openai/gpt-test",
                                 "session_id": stream + "-session"})
                self.assertEqual(submission["review"]["purpose"], "Stub review")
                context = json.loads((self.output / (stream + "-session") / "context.json").read_text())
                sections = {section["heading"]: [fact["text"] for fact in section["facts"]]
                            for section in context["facts"]["sections"]}
                if stream == "separate":
                    self.assertNotIn("REVIEWER OPINION", sections)
                    self.assertEqual(sections["REVIEWS"], ["task review receipt"])
                    self.assertEqual(sections["OPEN FINDINGS"], ["task finding"])
                else:
                    self.assertEqual(sections["REVIEWER OPINION"], ["Primary opinion"])
                    self.assertEqual(sections["REVIEWS"], ["task review receipt", "ELR-primary · whole epic · primary"])
                    self.assertEqual(sections["OPEN FINDINGS"], ["task finding", "ELR-primary · whole epic · minor finding"])
                self.assertEqual(sections["CHECKS BY COMMIT"], ["unit passed"])
                if stream == "judge":
                    self.assertEqual(context["reviews"], self.page["records"])
                    self.assertEqual(context["required_profiles"], ["merge"])
                else:
                    self.assertNotIn("reviews", context)
                    self.assertEqual(context["required_profiles"], ["code", "test-adequacy"])
