"""The loop's online checks after fid grants permission for an exact head."""
import json


def github_checks(cwd, head, required, run, repo):
    endpoint = f"repos/{repo}/commits/{head}"
    pages = json.loads(run(cwd, "gh", "api", endpoint + "/check-runs?filter=all&per_page=100", "--paginate", "--slurp"))
    latest = {}
    for page in pages:
        for check in page["check_runs"]:
            name = check["name"]
            if check["head_sha"] != head:
                raise RuntimeError(f"GitHub check {name}: head differs from ready head")
            if check["status"] != "completed" or not check["completed_at"]:
                raise RuntimeError(f"GitHub check {name}: unfinished ({check['status']})")
            # Draft and published runs can share a name and head. API ordering
            # and pagination do not determine the latest completed result.
            order = (check["completed_at"], check["id"])
            if name not in latest or order > latest[name][0]:
                latest[name] = (order, check["conclusion"])
    passed = set()
    for name, (_, conclusion) in latest.items():
        # A skipped draft matrix can have a different name from its ready
        # shards. Required checks must still supply explicit success.
        if conclusion == "skipped" and name not in required:
            continue
        if conclusion != "success":
            raise RuntimeError(f"GitHub check {name}: {conclusion}")
        passed.add(name)
    pages = json.loads(run(cwd, "gh", "api", endpoint + "/status?per_page=100", "--paginate", "--slurp"))
    for page in pages:
        if page["sha"] != head:
            raise RuntimeError("GitHub status head differs from ready head")
        # The combined-status endpoint returns the latest status per context.
        for status in page["statuses"]:
            if status["state"] != "success":
                raise RuntimeError(f"GitHub check {status['context']}: {status['state']}")
            passed.add(status["context"])
    missing = sorted(set(required) - passed)
    if missing:
        raise RuntimeError("GitHub checks missing: " + ", ".join(missing))


def merge_if_ready(cwd, actor, shown, *, fid, run, repo):
    task = shown["issue"]["id"]
    try:
        handoff = shown["handoff"]
        if shown["issue"].get("lane") not in ("routine", "standard"):
            raise RuntimeError("assured-lane or unknown lane requires Mark")
        readiness = shown.get("merge_readiness")
        if not readiness:
            raise RuntimeError("merge readiness unavailable")
        if readiness["ready"] is not True or readiness["missing"]:
            raise RuntimeError("ledger conditions: " + ", ".join(readiness["missing"]))
        if not readiness["required_github_checks"]:
            raise RuntimeError("github-checks-not-configured")
        head = readiness["head"]
        if not head or head != handoff["head"]:
            raise RuntimeError("hand-off head differs from ready head")
        pr = json.loads(run(cwd, "gh", "pr", "view", handoff["pr"], "--repo", repo, "--json", "headRefOid,baseRefName,isDraft,state"))
        if pr["headRefOid"] != head:
            raise RuntimeError("PR head differs from ready head")
        if pr["state"] != "OPEN" or pr["isDraft"] is not False:
            raise RuntimeError("PR must be OPEN and ready")
        github_checks(cwd, head, readiness["required_github_checks"], run, repo)
        default_ref = run(cwd, "git", "symbolic-ref", "refs/remotes/origin/HEAD")
        if not default_ref.startswith("refs/remotes/origin/"):
            raise RuntimeError("default branch unavailable")
        branch = default_ref.removeprefix("refs/remotes/origin/")
        if pr["baseRefName"] != branch:
            raise RuntimeError("PR base is not the default branch")
        run(cwd, "git", "fetch", "--no-tags", "origin", f"refs/heads/{branch}:{default_ref}")
        if run(cwd, "git", "rev-parse", default_ref) != handoff["base"]:
            raise RuntimeError("base-not-current; waiting for default-behind rework")
        fid(cwd, "merge", "record", task, "--handoff", handoff["id"], "--head", head, "--actor", actor)
        run(cwd, "gh", "pr", "merge", handoff["pr"], "--repo", repo, "--merge", "--match-head-commit", head)
        print(f"merge: {task}: merged automatically at head {head}", flush=True)
    except (RuntimeError, ValueError, KeyError, TypeError, OSError) as error:
        print(f"merge: {task}: left for Mark; GitHub/ledger merge verification: {error}", flush=True)
