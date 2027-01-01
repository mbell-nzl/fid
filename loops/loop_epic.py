"""Build and reconcile tasks under fid's recorded pre-approval."""
import json
import os
import re

from loop_merge import ChecksPending, attempt_merge, github_checks

# The protected CI workflow and epic rules require these six Actions jobs.
# This is only the wait before requesting permission. fid verifies the actual
# workflow attempt, artifact, tested tree, rules and all ledger conditions.
EPIC_CHECKS = ("checks", "quality", "tests (0)", "tests (1)", "tests (2)", "tests (3)")


def active_run(status):
    epic = status.get("epic_run")
    scope = os.getenv("LOOP_EPIC")
    return epic if epic and (not scope or scope == epic["epic_id"]) else None


def require_run_identity(cwd, epic, run, repo):
    default = run(cwd, "git", "symbolic-ref", "refs/remotes/origin/HEAD")
    base = epic["base"]
    if (epic["branch"] != "epic/" + epic["epic_id"] or default != "refs/remotes/" + base["ref"]
            or not base["ref"].startswith("origin/") or epic["branch"] == base["ref"].removeprefix("origin/")
            or epic["repository"].lower() != repo.lower() or not re.fullmatch("(?:[0-9a-f]{40}|[0-9a-f]{64})", base["commit"])):
        raise RuntimeError("recorded epic target, starting commit or repository differs from the loop's configuration")
    return default


def fetch_default(cwd, epic, *, run, repo):
    default = require_run_identity(cwd, epic, run, repo)
    branch = default.removeprefix("refs/remotes/origin/")
    run(cwd, "git", "fetch", "--no-tags", "origin", f"refs/heads/{branch}:{default}")


def run_tasks(status):
    progress = status["in_progress"] if status.get("epic_run") else status.get("in_progress", {"tasks": [], "epics": []})
    yield from progress["tasks"]
    for epic in progress["epics"]:
        yield from epic["tasks"]


def pending_attempts(status):
    for task in run_tasks(status):
        receipt = task.get("epic_merge")
        if receipt and receipt["observation"] is None:
            yield task, receipt["attempt"]["id"]


def reconcile_pending(cwd, actor, status, *, fid):
    """Resolve any sent attempt in scope, including one after withdrawal."""
    observed = False
    for task, attempt in pending_attempts(status):
        if os.getenv("LOOP_EPIC") and task["epic_id"] != os.environ["LOOP_EPIC"]:
            continue
        result = fid(cwd, "merge", "epic-observe", task["id"], attempt, "--actor", actor)
        if result["attempt_id"] != attempt or result["in_epic"] is not True:
            raise RuntimeError(f"epic merge attempt {attempt}: observation did not verify the merge")
        print(f"epic merge: {task['id']}: reconciled {result['commit']['sha']} (attempt {attempt})", flush=True)
        observed = True
    return observed


def refresh_run(cwd, actor, expected, *, fid, run, repo):
    """Fetch both branches and let fid account for the current run's history."""
    status = fid(cwd, "status")
    epic = active_run(status)
    if not epic or epic["id"] != expected:
        raise RuntimeError(f"epic run {expected} is withdrawn or replaced; inspect fid status")
    if epic["state"] == "disabled":
        raise RuntimeError(f"epic run {expected} is disabled in this build; inspect fid status")
    fetch_default(cwd, epic, run=run, repo=repo)
    # A fresh default ref may change the signed plan's currency.
    status = fid(cwd, "status")
    epic = active_run(status)
    if not epic or epic["id"] != expected:
        raise RuntimeError(f"epic run {expected} is withdrawn or replaced; inspect fid status")
    if epic["state"] != "current":
        action = epic.get("stop", {}).get("next_action", "inspect fid status")
        raise RuntimeError(f"epic run {expected} is {epic['state']}: {', '.join(epic.get('changes', []))}; {action}")
    require_run_identity(cwd, epic, run, repo)
    branch = epic["branch"]
    remote_ref = "refs/heads/" + branch
    observed = run(cwd, "git", "ls-remote", "--heads", "origin", remote_ref)
    if not observed:
        if any(task.get("epic_merge") and task["epic_merge"]["attempt"]["permit"]["request"]["target"]["run_id"] == expected
               for task in run_tasks(status)):
            raise RuntimeError(f"epic branch {branch} is missing after a recorded attempt; reconcile the run")
        # GitHub's create-ref operation refuses an existing branch, so a
        # concurrent creator cannot accidentally advance it. Never push a
        # task branch directly to the epic branch.
        run(cwd, "gh", "api", f"repos/{repo}/git/refs", "--hostname", "github.com", "--method", "POST",
            "--raw-field", "ref=" + remote_ref, "--raw-field", "sha=" + epic["base"]["commit"])
        print(f"epic run {expected}: created {branch} at {epic['base']['commit']}", flush=True)
    run(cwd, "git", "fetch", "--no-tags", "origin", f"{remote_ref}:refs/remotes/origin/{branch}")
    verified = fid(cwd, "merge", "epic-verify", epic["epic_id"], expected, "--actor", actor)
    if verified["epic_id"] != epic["epic_id"] or verified["run_id"] != expected:
        raise RuntimeError("branch verification returned another epic run")
    return epic


def target_for(epic):
    return {"run_id": epic["id"], "branch": epic["branch"]}


def checked_pr(cwd, handoff, target, *, run, repo):
    pr = json.loads(run(cwd, "gh", "pr", "view", handoff["pr"], "--repo", repo,
                        "--json", "headRefOid,baseRefName,baseRefOid,isDraft,state,number"))
    number = pr["number"]
    if (type(number) is not int or number <= 0 or handoff["pr"].lower() != f"https://github.com/{repo}/pull/{number}".lower()
            or pr["state"] != "OPEN" or pr["headRefOid"] != handoff["head"]
            or pr["baseRefName"] != target["branch"] or pr["baseRefOid"] != handoff["base"]
            or type(pr["isDraft"]) is not bool):
        raise RuntimeError("epic task PR differs from the open hand-off's head, target, base or identity")
    return pr


def current_judge(task, rounds, returned=None):
    judges = [r for r in rounds if r["current"]]
    if not judges:
        return None
    judge = judges[-1]
    if judge.get("sealed") or judge["verdict"] not in ("MERGE", "HOLD"):
        raise RuntimeError(f"epic task {task} has no visible judge call")
    if judge["verdict"] == "HOLD":
        if returned and all(judge.get(key) == returned[key] for key in ("id", "handoff_id", "reason")):
            return judge
        raise RuntimeError(f"epic task {task}: judge HOLD: {judge['reason']}")
    return judge


def judged_run_tasks(epic, status):
    """Check visible current judge calls before proceeding with run work."""
    judged = []
    for task in run_tasks(status):
        if task["epic_id"] != epic["epic_id"] or task["status"] != "in_review":
            continue
        judge = current_judge(task["id"], task.get("judge_rounds", ()))
        if judge is not None and not task.get("epic_merge"):
            judged.append((task, judge))
    return judged


def require_current_target(status, target):
    current = active_run(status)
    if not current or target_for(current) != target or current["state"] != "current":
        raise RuntimeError(f"epic run {target['run_id']} changed; inspect fid status")
    return current


def require_handoff(shown, target, handoff_id):
    handoff = shown["handoff"]
    if (not handoff or shown.get("target") != target or handoff.get("target") != target
            or handoff["id"] != handoff_id):
        raise RuntimeError("task target or current hand-off changed; inspect fid status")
    return handoff


def recheck_publication(cwd, epic, task, handoff, *, fid):
    # PR observation can take time. Re-read the ledger before publishing;
    # the subsequent merge-intent writer independently checks permission.
    status = fid(cwd, "status")
    current = require_current_target(status, target_for(epic))
    if not any(t["id"] == task["id"] and judge["handoff_id"] == handoff["id"]
               for t, judge in judged_run_tasks(current, status)):
        raise RuntimeError("epic task no longer has a current judge MERGE; inspect fid status")
    require_handoff(fid(cwd, "show", task["id"]), target_for(current), handoff["id"])


def merge_run_task(cwd, actor, epic, status, *, fid, run, repo):
    """Return merged, waiting, or none. A refused permit stops the loop."""
    for task, judge in judged_run_tasks(epic, status):
        shown = fid(cwd, "show", task["id"])
        target = target_for(epic)
        handoff = require_handoff(shown, target, judge["handoff_id"])
        candidate = next((c for c in status.get("ci_candidates", ()) if c["task_id"] == task["id"]
                          and c["handoff_id"] == handoff["id"] and c["head"] == handoff["head"]), None)
        if candidate is None or not candidate["required_checks"]:
            raise RuntimeError(f"epic task {task['id']} has no current configured CI candidate")
        pr = checked_pr(cwd, handoff, target, run=run, repo=repo)
        if pr["isDraft"]:
            recheck_publication(cwd, epic, task, handoff, fid=fid)
            run(cwd, "gh", "pr", "ready", handoff["pr"], "--repo", repo)
        try:
            github_checks(cwd, handoff["head"], candidate["required_checks"], run, repo, required_jobs=EPIC_CHECKS)
        except ChecksPending as error:
            print(f"epic task {task['id']}: waiting for CI: {error}", flush=True)
            return "waiting"
        # fid repeats the remote checks, branch accounting and local ledger
        # gates before appending the intent. Only its fresh receipt permits
        # one exact-head send, so never retry from a recorded intent.
        intent = fid(cwd, "merge", "epic-record", task["id"], "--actor", actor,
                     "--handoff", handoff["id"], "--head", handoff["head"], "--base", handoff["base"],
                     "--pr", handoff["pr"], "--run-id", target["run_id"], "--branch", target["branch"])
        permit = intent["permit"]
        expected = {"handoff_id": handoff["id"], "head": handoff["head"], "base": handoff["base"],
                    "pr": handoff["pr"], "target": target}
        if (permit["request"] != expected or permit["task_id"] != task["id"] or permit["repository"].lower() != repo.lower()
                or permit["actor"] != actor or not isinstance(intent["id"], str) or not intent["id"]
                or intent["attribution"] != "epic-pre-approval" or intent["method"] != "merge"):
            raise RuntimeError("epic merge intent differs from the exact reviewed request; do not send")
        outcome, _, detail = attempt_merge(cwd, repo, pr["number"], handoff["head"], run)
        print(f"epic merge: {task['id']}: send {outcome}: {detail} (attempt {intent['id']})", flush=True)
        result = fid(cwd, "merge", "epic-observe", task["id"], intent["id"], "--actor", actor)
        if result["attempt_id"] != intent["id"] or result["in_epic"] is not True:
            raise RuntimeError(f"epic merge attempt {intent['id']}: observation did not verify the merge")
        print(f"epic merge: {task['id']}: in the epic at {result['commit']['sha']} (attempt {intent['id']})", flush=True)
        return "merged"
    return "none"
