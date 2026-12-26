"""Exercise ruleset setup and readback against an isolated GitHub API stub."""
import copy
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("epic_rules.py").resolve()
REPO = "practice/project"
CHECKS = ["checks", "tests (0)", "tests (1)", "tests (2)", "tests (3)", "quality"]
PR_RULE = {"type": "pull_request", "parameters": {
    "required_approving_review_count": 0, "dismiss_stale_reviews_on_push": False,
    "require_code_owner_review": False, "require_last_push_approval": False,
    "required_review_thread_resolution": False,
}}


def ruleset(identifier, ref, *, epic=False):
    return {"id": identifier, "name": "fid epic branches" if epic else "main",
            "source_type": "Repository", "source": REPO, "target": "branch",
            "enforcement": "active", "bypass_actors": [],
            "conditions": {"ref_name": {"include": [ref], "exclude": []}},
            "rules": [{"type": "deletion"}, {"type": "non_fast_forward"}, copy.deepcopy(PR_RULE),
                      {"type": "required_status_checks", "parameters": {
                          "strict_required_status_checks_policy": True,
                          "do_not_enforce_on_create": epic,
                          "required_status_checks": [{"context": name, "integration_id": 15368} for name in CHECKS],
                      }}]}


# The stub models the REST response shapes: list summaries are paginated,
# details include the conditions and bypass actors, and the main endpoint
# lists active rules with source IDs. It never answers whether a rule is safe.
GH_STUB = r'''
import json
from pathlib import Path
import sys

state_path = Path("rulesets.json")
state = json.loads(state_path.read_text())
args = sys.argv[1:]
assert args[0] == "api", args
method = args[args.index("--method") + 1]
endpoint = args[1]
assert endpoint.startswith("repos/practice/project/"), endpoint
with Path("requests.jsonl").open("a") as log:
    log.write(json.dumps([method, endpoint]) + "\n")
path = endpoint.split("?", 1)[0].removeprefix("repos/practice/project/")
if Path("fail-api").exists():
    sys.exit("API unavailable")
if method == "POST" and path == "rulesets":
    assert args[args.index("--input") + 1] == "-", args
    created = dict(json.load(sys.stdin), id=42, source_type="Repository", source="practice/project")
    # Simulate a server-side policy change after the operation succeeded.
    state.append(dict(created, enforcement="disabled") if Path("drift-after-create").exists() else created)
    state_path.write_text(json.dumps(state))
    print(json.dumps(created))
elif method == "GET" and path == "rulesets":
    assert "--paginate" in args and "--slurp" in args, args
    print(json.dumps([[{k: item[k] for k in ("id", "name", "source_type", "source", "enforcement", "target")}]
                      for item in state] or [[]]))
elif method == "GET" and path.startswith("rulesets/"):
    identifier = int(path.split("/")[1])
    print(json.dumps(next(item for item in state if item["id"] == identifier)))
elif method == "GET" and path == "rules/branches/main":
    assert "--paginate" in args and "--slurp" in args, args
    print(json.dumps([[dict(rule, ruleset_id=item["id"], ruleset_source_type=item["source_type"],
                            ruleset_source=item["source"]) for rule in item["rules"]]
                      for item in state if item["enforcement"] == "active" and item["target"] == "branch"
                      and set(item["conditions"]["ref_name"]["include"]) & {"~DEFAULT_BRANCH", "refs/heads/main", "~ALL"}]
                     or [[]]))
else:
    sys.exit("unexpected GitHub API request: " + str(args))
'''


class EpicRulesTests(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory(prefix="fid-epic-rules-")))
        bin_dir = self.root / "bin"
        bin_dir.mkdir()
        gh = bin_dir / "gh"
        gh.write_text(f"#!{sys.executable}\n" + GH_STUB)
        gh.chmod(0o700)
        self.env = {"PATH": str(bin_dir), "XDG_CONFIG_HOME": str(self.root / "config"),
                    "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_NOSYSTEM": "1",
                    "GIT_CEILING_DIRECTORIES": str(self.root.parent)}
        subprocess.run([shutil.which("git"), "init", "-q", "--template=", "-b", "main"],
                       cwd=self.root, env=self.env, check=True)
        self.main_rule = ruleset(7, "~DEFAULT_BRANCH")
        self.epic_rule = ruleset(42, "refs/heads/epic/**/*", epic=True)

    def save(self, *items):
        (self.root / "rulesets.json").write_text(json.dumps(items))

    def invoke(self, command):
        return subprocess.run([sys.executable, str(SCRIPT), command, "--repo", REPO],
                              cwd=self.root, env=self.env, text=True, capture_output=True)

    def test_install_creates_only_the_epic_ruleset_then_verifies_readback(self):
        self.save(self.main_rule)
        result = self.invoke("install")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("42", result.stdout)
        state = json.loads((self.root / "rulesets.json").read_text())
        self.assertEqual(state, [self.main_rule, self.epic_rule])
        requests = [json.loads(line) for line in (self.root / "requests.jsonl").read_text().splitlines()]
        self.assertEqual([request for request in requests if request[0] != "GET"],
                         [["POST", "repos/practice/project/rulesets"]])
        self.assertTrue(any(method == "GET" and "/rulesets/42" in endpoint
                            for method, endpoint in requests[requests.index(["POST", "repos/practice/project/rulesets"]) + 1:]))

        result = self.invoke("verify")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("main: OK", result.stdout)
        self.assertIn("epic/**: OK", result.stdout)

        result = self.invoke("install")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(json.loads((self.root / "rulesets.json").read_text()), state)

    def test_verify_reports_every_missing_required_protection(self):
        self.main_rule["rules"] = [{"type": "deletion"}]
        self.epic_rule["rules"] = [{"type": "required_status_checks", "parameters": {
            "strict_required_status_checks_policy": False, "do_not_enforce_on_create": False,
            "required_status_checks": [{"context": "checks", "integration_id": 15368},
                                       {"context": "quality", "integration_id": 123}],
        }}]
        self.save(self.main_rule, self.epic_rule)
        result = self.invoke("verify")
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        for label, present in (("main", ["deletion"]), ("epic/**", ["checks"])):
            lines = [line for line in result.stdout.splitlines() if line.startswith(label + ":")]
            report = "\n".join(lines)
            for protection in ("pull request", "force-push", "up to date", *CHECKS, "deletion"):
                if protection in present:
                    continue
                self.assertIn(protection, report)
        self.assertIn("branch creation", result.stdout)

    def test_verify_rejects_epic_branch_creation_and_update_restrictions(self):
        for restriction in ("creation", "update"):
            with self.subTest(restriction=restriction):
                rule = copy.deepcopy(self.epic_rule)
                rule["rules"].append({"type": restriction})
                self.save(self.main_rule, rule)
                result = self.invoke("verify")
                self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                self.assertIn("main: OK", result.stdout)
                self.assertIn("epic/**: missing branch creation allowed and updates via pull request",
                              result.stdout)
                self.assertNotIn("epic/**: OK", result.stdout)

    def test_verify_bounds_success_to_namespace_wide_rules(self):
        narrow_rule = ruleset(43, "refs/heads/epic/practice", epic=True)
        narrow_rule["name"] = "practice branch restrictions"
        narrow_rule["rules"] = [{"type": "creation"}, {"type": "update"}]
        self.save(self.main_rule, self.epic_rule, narrow_rule)
        result = self.invoke("verify")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("main: OK", result.stdout)
        self.assertIn("epic/**: OK (namespace-wide active rulesets only", result.stdout)
        self.assertIn("check effective rules for the specific branch before creation", result.stdout)

    def test_verify_rejects_inactive_partial_and_bypassable_epic_rules(self):
        cases = {
            "disabled": {"enforcement": "disabled"},
            "evaluation": {"enforcement": "evaluate"},
            "narrow pattern": {"conditions": {"ref_name": {"include": ["refs/heads/epic/*"], "exclude": []}}},
            "excluded branch": {"conditions": {"ref_name": {"include": ["refs/heads/epic/**/*"],
                                                               "exclude": ["refs/heads/epic/other"]}}},
            "bypass": {"bypass_actors": [{"actor_type": "RepositoryRole", "actor_id": 5, "bypass_mode": "always"}]},
        }
        for name, change in cases.items():
            with self.subTest(name=name):
                self.save(self.main_rule, {**self.epic_rule, **change})
                result = self.invoke("verify")
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertIn("main: OK", result.stdout)
                self.assertIn("epic/**: missing", result.stdout)
                self.assertNotIn("epic/**: OK", result.stdout)

    def test_verify_refuses_when_the_main_bypass_list_is_hidden(self):
        del self.main_rule["bypass_actors"]
        self.save(self.main_rule, self.epic_rule)
        result = self.invoke("verify")
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("main: missing active ruleset with visible empty bypass list", result.stdout)
        self.assertIn("epic/**: OK", result.stdout)

    def test_install_refuses_to_overwrite_an_existing_misconfigured_ruleset(self):
        self.epic_rule["enforcement"] = "disabled"
        self.save(self.main_rule, self.epic_rule)
        result = self.invoke("install")
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("42", result.stdout + result.stderr)
        self.assertEqual(json.loads((self.root / "rulesets.json").read_text()), [self.main_rule, self.epic_rule])

    def test_install_refuses_active_ruleset_targeting_wrong_branches(self):
        for name, ref in (
                ("all branches", {"include": ["~ALL"], "exclude": []}),
                ("practice exclusion", {"include": ["refs/heads/epic/**/*"],
                                        "exclude": ["refs/heads/epic/practice"]})):
            with self.subTest(name=name):
                rule = {**self.epic_rule, "conditions": {"ref_name": ref}}
                self.save(self.main_rule, rule)
                request_log = self.root / "requests.jsonl"
                request_log.unlink(missing_ok=True)
                result = self.invoke("install")
                self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                self.assertIn("ruleset 42 does not have the expected active, epic-only, no-bypass policy",
                              result.stderr)
                self.assertEqual(json.loads((self.root / "rulesets.json").read_text()), [self.main_rule, rule])
                requests = [json.loads(line) for line in request_log.read_text().splitlines()]
                self.assertTrue(requests and all(method == "GET" for method, _ in requests), requests)

    def test_install_refuses_active_ruleset_owned_by_another_source(self):
        for source_type, source in (("Organization", "practice"), ("Repository", "practice/other")):
            with self.subTest(source_type=source_type, source=source):
                rule = {**self.epic_rule, "source_type": source_type, "source": source}
                self.save(self.main_rule, rule)
                request_log = self.root / "requests.jsonl"
                request_log.unlink(missing_ok=True)
                result = self.invoke("install")
                self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                self.assertIn("ruleset 42 does not have the expected active, epic-only, no-bypass policy",
                              result.stderr)
                self.assertEqual(json.loads((self.root / "rulesets.json").read_text()), [self.main_rule, rule])
                requests = [json.loads(line) for line in request_log.read_text().splitlines()]
                self.assertTrue(requests and all(method == "GET" for method, _ in requests), requests)

    def test_install_refuses_active_ruleset_missing_required_protections(self):
        for missing, diagnostic in (
                ("pull_request", "changes only by pull request"),
                ("quality", "required GitHub Actions check quality")):
            with self.subTest(missing=missing):
                rule = copy.deepcopy(self.epic_rule)
                if missing == "pull_request":
                    rule["rules"] = [item for item in rule["rules"] if item["type"] != missing]
                else:
                    statuses = next(item["parameters"] for item in rule["rules"]
                                    if item["type"] == "required_status_checks")
                    statuses["required_status_checks"] = [check for check in statuses["required_status_checks"]
                                                          if check["context"] != missing]
                self.save(self.main_rule, rule)
                result = self.invoke("install")
                self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                self.assertIn(f"ruleset 42 missing: {diagnostic}", result.stderr)
                self.assertEqual(json.loads((self.root / "rulesets.json").read_text()), [self.main_rule, rule])
                requests = [json.loads(line) for line in (self.root / "requests.jsonl").read_text().splitlines()]
                self.assertTrue(all(method == "GET" for method, _ in requests), requests)

    def test_install_detects_drift_after_a_successful_create_response(self):
        self.save(self.main_rule)
        (self.root / "drift-after-create").touch()
        result = self.invoke("install")
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("ruleset 42", result.stderr)

    def test_api_failure_is_not_a_successful_audit(self):
        self.save(self.main_rule, self.epic_rule)
        (self.root / "fail-api").touch()
        result = self.invoke("verify")
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("API unavailable", result.stderr)
        self.assertNotIn(": OK", result.stdout)


if __name__ == "__main__":
    unittest.main()
