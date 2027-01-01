"""The loop's online CI observations and exact-head merge checks."""
import json
import re
import uuid
from urllib.parse import urlsplit


class RequiredCheckFailed(RuntimeError):
    """A required check run failed; the return path must confirm it afresh."""


class ChecksPending(RuntimeError):
    """GitHub has not yet reported a complete set of current checks."""


def github_checks(cwd, head, required, run, repo, *, required_jobs=()):
    required, required_jobs = set(required), set(required_jobs)
    endpoint = f"repos/{repo}/commits/{head}"
    # The hand-off URL is on github.com; GH_HOST must not redirect CI or merging.
    pages = json.loads(run(cwd, "gh", "api", endpoint + "/check-runs?filter=all&per_page=100",
                           "--hostname", "github.com", "--paginate", "--slurp"))
    latest = {}
    unfinished = {}
    for page in pages:
        for check in page["check_runs"]:
            name = check["name"]
            if check["head_sha"] != head:
                raise RuntimeError(f"GitHub check {name}: head differs from ready head")
            if check["status"] != "completed" or not check["completed_at"]:
                unfinished.setdefault(name, check["status"])
                continue
            # Draft and published runs can share a name and head. API ordering
            # and pagination do not determine the latest completed result.
            order = (check["completed_at"], check["id"])
            if name not in latest or order > latest[name][0]:
                latest[name] = (order, check["conclusion"])
    # A required failure can coexist with other merge blockers. Signal it
    # after reading every page, so the return path can confirm it afresh.
    # An unfinished run of that same check prevents a current failure claim.
    for name, (_, conclusion) in latest.items():
        if name in required and name not in unfinished and conclusion == "failure":
            raise RequiredCheckFailed(f"GitHub check {name}: {conclusion}")
    if unfinished:
        name, status = next(iter(unfinished.items()))
        raise ChecksPending(f"GitHub check {name}: unfinished ({status})")
    # A run also requires each protected Actions job. Only policy-configured
    # failures qualify for CI return. While its configured gate is missing
    # or skipped (e.g. after publishing a draft), wait for that gate before
    # treating a failed shard as a terminal error.
    pending_gates = sorted(name for name in required & required_jobs
                           if name not in latest or latest[name][1] == "skipped")
    if pending_gates:
        raise ChecksPending("GitHub checks unsettled: " + ", ".join(pending_gates))
    required |= required_jobs
    passed = set()
    for name, (_, conclusion) in latest.items():
        # A skipped draft matrix can have a different name from its ready
        # shards. Required checks must still supply explicit success.
        if conclusion == "skipped" and name not in required:
            continue
        if conclusion == "skipped":
            raise ChecksPending(f"GitHub check {name}: {conclusion}")
        if conclusion != "success":
            raise RuntimeError(f"GitHub check {name}: {conclusion}")
        passed.add(name)
    missing_jobs = sorted(required_jobs - passed)
    if missing_jobs:
        raise ChecksPending("GitHub Actions jobs missing: " + ", ".join(missing_jobs))
    pages = json.loads(run(cwd, "gh", "api", endpoint + "/status?per_page=100",
                           "--hostname", "github.com", "--paginate", "--slurp"))
    for page in pages:
        if page["sha"] != head:
            raise RuntimeError("GitHub status head differs from ready head")
        # The combined-status endpoint returns the latest status per context.
        for status in page["statuses"]:
            if status["state"] in ("pending", "expected"):
                raise ChecksPending(f"GitHub check {status['context']}: {status['state']}")
            if status["state"] != "success":
                raise RuntimeError(f"GitHub check {status['context']}: {status['state']}")
            passed.add(status["context"])
    missing = sorted(set(required) - passed)
    if missing:
        raise ChecksPending("GitHub checks missing: " + ", ".join(missing))


def required_ci_failures(cwd, candidate, run, repo):
    """Confirm required Actions job failures twice on an open PR."""
    match = re.fullmatch(r"https://github\.com/" + re.escape(repo) + r"/pull/([1-9][0-9]*)",
                         candidate["pr"], flags=re.IGNORECASE)
    if not match:
        raise RuntimeError("CI observation PR identity differs from repository")
    number = int(match[1])
    first = observe_required_failures(cwd, candidate, number, run, repo)
    if not first:
        return []
    confirmed = observe_required_failures(cwd, candidate, number, run, repo)
    return [failure for failure in first if failure in confirmed]


def observe_required_failures(cwd, candidate, number, run, repo):
    head, required = candidate["head"], candidate["required_checks"]
    pr = json.loads(run(cwd, "gh", "api", f"repos/{repo}/pulls/{number}", "--hostname", "github.com"))
    if (pr["state"] != "open" or pr["number"] != number or pr["head"]["sha"] != head
            or pr["html_url"].lower() != candidate["pr"].lower()):
        return []
    pages = json.loads(run(cwd, "gh", "api", f"repos/{repo}/commits/{head}/check-runs?filter=all&per_page=100",
                           "--hostname", "github.com", "--paginate", "--slurp"))
    failures = []
    for name in required:
        checks = [check for page in pages for check in page["check_runs"] if check["name"] == name]
        if not checks or any(c["head_sha"] != head or c["status"] != "completed" or not c["completed_at"] for c in checks):
            continue
        check = max(checks, key=lambda c: (c["completed_at"], c["id"]))
        if check["conclusion"] == "failure":
            try:
                failure = actions_failure(cwd, head, check, run, repo)
            except (RuntimeError, ValueError, KeyError, TypeError, AttributeError, OSError) as error:
                print(f"CI check {name}: Actions run/job lookup failed: {error}", flush=True)
                continue
            if failure is not None:
                failures.append(failure)
    return failures


def actions_failure(cwd, head, check, run, repo):
    # The check-run ID alone cannot identify a workflow rerun's attempt.
    # Bind the check to an actual job in the workflow's current attempt.
    link = check.get("details_url") or ""
    parsed = urlsplit(link)
    prefix = "/" + re.escape(repo)
    if parsed.scheme != "https" or parsed.netloc.lower() != "github.com":
        print(f"CI check {check['name']}: Actions run/job link unavailable", flush=True)
        return None
    match = (re.fullmatch(prefix + r"/actions/runs/([1-9][0-9]*)/jobs?/([1-9][0-9]*)", parsed.path, flags=re.IGNORECASE)
             or re.fullmatch(prefix + r"/runs/([1-9][0-9]*)/jobs/([1-9][0-9]*)", parsed.path, flags=re.IGNORECASE))
    check_url = f"https://api.github.com/repos/{repo}/check-runs/{check['id']}"
    if match:
        run_id, job_id = map(int, match.groups())
    else:
        # GitHub's short /runs/<job> link omits the workflow run ID.
        # Resolve it through the Actions job API and verify the check-run URL.
        short = re.fullmatch(prefix + r"/runs/([1-9][0-9]*)", parsed.path, flags=re.IGNORECASE)
        if not short:
            print(f"CI check {check['name']}: Actions run/job link unavailable", flush=True)
            return None
        job_id = int(short[1])
        job = json.loads(run(cwd, "gh", "api", f"repos/{repo}/actions/jobs/{job_id}", "--hostname", "github.com"))
        run_id = job["run_id"]
        if job["id"] != job_id or job["head_sha"] != head or job["check_run_url"].lower() != check_url.lower() or type(run_id) is not int or run_id < 1:
            return None
        link = f"https://github.com/{repo}/actions/runs/{run_id}/job/{job_id}"
    endpoint = f"repos/{repo}/actions/runs/{run_id}"
    workflow = json.loads(run(cwd, "gh", "api", endpoint, "--hostname", "github.com"))
    attempt = workflow["run_attempt"]
    if workflow["id"] != run_id or workflow["head_sha"] != head or type(attempt) is not int or attempt < 1:
        return None
    pages = json.loads(run(cwd, "gh", "api", endpoint + f"/attempts/{attempt}/jobs?per_page=100",
                           "--hostname", "github.com", "--paginate", "--slurp"))
    for page in pages:
        for job in page["jobs"]:
            if (job["id"] == job_id and job["run_id"] == run_id and job["head_sha"] == head
                    and job["name"] == check["name"] and job["status"] == "completed" and job["conclusion"] == "failure"
                    and job["check_run_url"].lower() == check_url.lower()):
                return {"check": check["name"], "run_id": run_id, "attempt": attempt, "url": link, "check_run_id": check["id"]}
    return None


def attempt_merge(cwd, repo, number, head, run):
    """Return outcome, merge commit and diagnostic from this request's reply."""
    try:
        response = run(cwd, "gh", "api", f"repos/{repo}/pulls/{number}/merge",
                       "--hostname", "github.com", "--method", "PUT", "--include", "--raw-field", f"sha={head}",
                       "--raw-field", "merge_method=merge", allowed=(0, 1))
        headers, _, body = response.partition("\n\n")
        status = re.match(r"HTTP/\S+ (\d{3})(?: |\n|$)", headers)
        if status is None:
            return "unknown", "", "GitHub merge reply missing or incomplete"
        code = int(status[1])
        # A documented rejection is evidence that this request did not merge.
        if code in (403, 404, 405, 409, 422):
            return "refused", "", f"GitHub merge refused (HTTP {code}): {body}"
        if code == 200:
            reply = json.loads(body)
            message = reply.get("message", "")
            if reply.get("merged") is False or "already merged" in message.lower():
                return "refused", "", message
            sha = reply.get("sha")
            if (reply.get("merged") is True and message == "Pull Request successfully merged"
                    and isinstance(sha, str) and re.fullmatch(r"[0-9a-f]{40}", sha)):
                return "merged", sha, message
        return "unknown", "", f"GitHub merge reply does not confirm this request (HTTP {code})"
    except (RuntimeError, ValueError, TypeError, AttributeError, OSError) as error:
        return "unknown", "", f"GitHub merge reply unavailable: {error}"


def merge_if_ready(cwd, actor, shown, *, fid, run, repo):
    task = shown["issue"]["id"]
    try:
        handoff = shown["handoff"]
        if shown.get("target") or handoff.get("target"):
            raise RuntimeError("epic run work requires epic merge permission")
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
        pr = json.loads(run(cwd, "gh", "pr", "view", handoff["pr"], "--repo", repo, "--json", "headRefOid,headRefName,baseRefName,isDraft,state,number"))
        if pr["headRefName"].startswith("epic/"):
            raise RuntimeError("epic landing drafts require whole-epic acceptance")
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
        number = pr["number"]
        if type(number) is not int or number <= 0 or handoff["pr"].lower() != f"https://github.com/{repo}/pull/{number}".lower():
            raise RuntimeError("PR identity differs from ready hand-off")
        intent = fid(cwd, "merge", "record", task, "--handoff", handoff["id"], "--head", head,
                     "--actor", actor, "--attempt", uuid.uuid4().hex)
        outcome, commit, detail = attempt_merge(cwd, repo, number, head, run)
        fid(cwd, "merge", "finish", intent["id"], "--outcome", outcome, "--actor", actor,
            *(["--merge-commit", commit] if commit else []))
        if outcome != "merged":
            raise RuntimeError(f"attempt {intent['id']}: {outcome}: {detail}")
        print(f"merge: {task}: merged automatically at head {head} as {commit} (attempt {intent['id']})", flush=True)
    except RequiredCheckFailed:
        raise
    except (RuntimeError, ValueError, KeyError, TypeError, OSError) as error:
        print(f"merge: {task}: left for Mark; GitHub/ledger merge verification: {error}", flush=True)
