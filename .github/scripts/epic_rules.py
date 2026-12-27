#!/usr/bin/env python3
"""Install and audit the GitHub rulesets needed for pre-approved epic branches."""
import argparse
import json
import re
import subprocess
import sys


NAME = "fid epic branches"
# GitHub's fnmatch uses FNM_PATHNAME: **/ includes zero or more directories.
EPIC_REF = "refs/heads/epic/**/*"
CHECKS = ("checks", "tests (0)", "tests (1)", "tests (2)", "tests (3)", "quality")
GITHUB_ACTIONS = 15368  # GitHub Actions' app ID on github.com.


def epic_ruleset():
    return {
        "name": NAME, "target": "branch", "enforcement": "active", "bypass_actors": [],
        "conditions": {"ref_name": {"include": [EPIC_REF], "exclude": []}},
        "rules": [
            {"type": "deletion"},
            {"type": "non_fast_forward"},
            {"type": "pull_request", "parameters": {
                "required_approving_review_count": 0, "dismiss_stale_reviews_on_push": False,
                "require_code_owner_review": False, "require_last_push_approval": False,
                "required_review_thread_resolution": False,
            }},
            {"type": "required_status_checks", "parameters": {
                "strict_required_status_checks_policy": True,
                # The loop creates the branch at a green main tip. Its subsequent
                # updates must go through PRs, even for the shared admin login.
                "do_not_enforce_on_create": True,
                "required_status_checks": [{"context": name, "integration_id": GITHUB_ACTIONS} for name in CHECKS],
            }},
        ],
    }


def api(repo, path, *, pages=False, payload=None):
    method = "GET" if payload is None else "POST"
    command = ["gh", "api", f"repos/{repo}/{path}", "--hostname", "github.com",
               "--method", method, "--header", "X-GitHub-Api-Version: 2022-11-28"]
    if pages:
        command.extend(["--paginate", "--slurp"])
    if payload is not None:
        command.extend(["--input", "-"])
    result = subprocess.run(command, input=None if payload is None else json.dumps(payload),
                            text=True, capture_output=True, timeout=60)
    if result.returncode:
        raise RuntimeError(f"{method} {path}: {result.stderr.strip()}")
    response = json.loads(result.stdout)
    if pages:
        if not isinstance(response, list) or any(not isinstance(page, list) for page in response):
            raise ValueError(f"{method} {path}: expected paginated JSON arrays")
        return [item for page in response for item in page]
    if not isinstance(response, dict):
        raise ValueError(f"{method} {path}: expected a JSON object")
    return response


def ruleset_list(repo):
    return api(repo, "rulesets?includes_parents=true&per_page=100", pages=True)


def read_ruleset(repo, identifier):
    return api(repo, f"rulesets/{identifier}?includes_parents=true")


def enforced(ruleset):
    # GitHub omits bypass_actors if the caller cannot see them. Require evidence
    # of an empty list, since the loop and Mark share an administrator login.
    return (ruleset["target"] == "branch" and ruleset["enforcement"] == "active"
            and ruleset.get("bypass_actors") == [])


def covers_epic_namespace(ruleset):
    # Require a selector covering the whole namespace with no exclusions.
    # Checking a sample branch would miss holes in the rule's coverage.
    ref = ruleset["conditions"]["ref_name"]
    return bool(set(ref["include"]) & {EPIC_REF, "~ALL"}) and ref["exclude"] == []


def missing_protections(rules, *, epic=False):
    types = {rule["type"] for rule in rules}
    missing = [label for kind, label in (("pull_request", "changes only by pull request"),
                                        ("non_fast_forward", "no force-push"),
                                        ("deletion", "no deletion")) if kind not in types]
    statuses = [rule["parameters"] for rule in rules if rule["type"] == "required_status_checks"]
    if not any(status["strict_required_status_checks_policy"] is True and status["required_status_checks"]
               for status in statuses):
        missing.append("branches up to date")
    contexts = {check["context"] for status in statuses for check in status["required_status_checks"]
                if check.get("integration_id") == GITHUB_ACTIONS}
    missing.extend(f"required GitHub Actions check {name}" for name in CHECKS if name not in contexts)
    if epic and (not statuses or any(status.get("do_not_enforce_on_create") is not True for status in statuses)
                 or types & {"creation", "update"}):
        missing.append("branch creation allowed and updates via pull request")
    return missing


def install(repo):
    # Create a separate, removable ruleset. Never replace an existing rule,
    # including a locally managed ruleset that has drifted from this policy.
    existing = [item for item in ruleset_list(repo) if item["name"] == NAME]
    if len(existing) > 1:
        raise ValueError(f"multiple rulesets named {NAME}; inspect them before installing")
    identifier = existing[0]["id"] if existing else api(repo, "rulesets", payload=epic_ruleset())["id"]
    saved = read_ruleset(repo, identifier)
    if (saved.get("source_type") != "Repository" or saved.get("source", "").casefold() != repo.casefold()
            or not enforced(saved) or saved["conditions"] != epic_ruleset()["conditions"]):
        raise ValueError(f"ruleset {identifier} does not have the expected active, epic-only, no-bypass policy")
    missing = missing_protections(saved["rules"], epic=True)
    if missing:
        raise ValueError(f"ruleset {identifier} missing: " + ", ".join(missing))
    print(f"Ruleset {identifier} ({NAME}) is active on epic/** with no bypass actors.")


def verify(repo):
    details = {item["id"]: read_ruleset(repo, item["id"]) for item in ruleset_list(repo)}
    # Let GitHub resolve main's actual matching rules, including parent rulesets.
    active_main = api(repo, "rules/branches/main?per_page=100", pages=True)
    main_rules = [rule for rule in active_main if enforced(details[rule["ruleset_id"]])]
    epic_rules = [rule for item in details.values() if enforced(item) and covers_epic_namespace(item)
                  for rule in item["rules"]]
    main_missing = missing_protections(main_rules)
    epic_missing = missing_protections(epic_rules, epic=True)
    if not main_rules:
        main_missing.insert(0, "active ruleset with visible empty bypass list")
    if not epic_rules:
        epic_missing.insert(0, "active ruleset covering the entire namespace, with no exclusions or bypass actors")
    reports = [
        ("main", main_missing, "active rulesets, no bypass, all required protections"),
        ("epic/**", epic_missing, "namespace-wide active rulesets only, no bypass, all required protections; "
         "check effective rules for the specific branch before creation"),
    ]
    for label, missing, scope in reports:
        if missing:
            for requirement in missing:
                print(f"{label}: missing {requirement}")
        else:
            print(f"{label}: OK ({scope})")
    return int(any(missing for _, missing, _ in reports))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=("install", "verify"))
    parser.add_argument("--repo", required=True, help="explicit github.com OWNER/REPO, with ruleset administration access")
    args = parser.parse_args()
    if not re.fullmatch(r"[A-Za-z0-9-]+/[A-Za-z0-9_.-]+", args.repo):
        parser.error("--repo must be OWNER/REPO")
    try:
        if args.command == "install":
            install(args.repo)
            return 0
        return verify(args.repo)
    except (OSError, RuntimeError, ValueError, TypeError, KeyError, subprocess.TimeoutExpired) as error:
        sys.exit(f"FAIL: {error}")


if __name__ == "__main__":
    sys.exit(main())
