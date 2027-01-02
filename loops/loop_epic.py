"""Build and reconcile tasks under fid's recorded pre-approval."""
import json
import os
import re
import uuid
from urllib.parse import quote

from loop_merge import ChecksPending, RequiredCheckFailed, attempt_merge, github_checks, required_ci_failures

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
    for receipt in status.get("epic_updates", ()):
        if receipt["observation"] is None:
            epic = receipt["attempt"]["permit"]["update"]["epic_id"]
            yield {"id": epic, "epic_id": epic}, receipt["attempt"]["id"]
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
        if (epic.get("repair") or any(r["attempt"]["permit"]["request"]["target"]["run_id"] == expected
                                      for r in status.get("epic_updates", ()))
                or any(task.get("epic_merge") and task["epic_merge"]["attempt"]["permit"]["request"]["target"]["run_id"] == expected
                       for task in run_tasks(status))):
            raise RuntimeError(f"epic branch {branch} is missing after a recorded attempt; reconcile the run")
        # GitHub's create-ref operation refuses an existing branch, so a
        # concurrent creator cannot accidentally advance it. Never push a
        # task branch directly to the epic branch.
        run(cwd, "gh", "api", f"repos/{repo}/git/refs", "--hostname", "github.com", "--method", "POST",
            "--raw-field", "ref=" + remote_ref, "--raw-field", "sha=" + epic["base"]["commit"])
        print(f"epic run {expected}: created {branch} at {epic['base']['commit']}", flush=True)
    run(cwd, "git", "fetch", "--no-tags", "origin", f"{remote_ref}:refs/remotes/origin/{branch}")
    verified = fid(cwd, "merge", "epic-verify", epic["epic_id"], expected, "--actor", actor)
    if (verified["epic_id"] != epic["epic_id"] or verified["run_id"] != expected
            or type(verified.get("update_needed")) is not bool):
        raise RuntimeError("branch verification returned another epic run")
    return {**epic, "update_needed": verified["update_needed"]}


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


def update_pull_request(cwd, epic, update, *, run, repo):
    """Publish or recover the exact two-parent proposal on a separate ref."""
    base, main, tree = update["base"], update["main"]["commit"], update["tree"]
    if not all(re.fullmatch(r"(?:[0-9a-f]{40}|[0-9a-f]{64})", value) for value in (base, main, tree)):
        raise RuntimeError("invalid epic update tree or tips")
    if not re.fullmatch(r"EPR-[A-Za-z0-9]+", epic["id"]):
        raise RuntimeError("invalid epic update run ID")
    branch = f"fid-update/{epic['id']}/{base}-{main}"
    ref = "refs/heads/" + branch
    remote = run(cwd, "git", "ls-remote", "--heads", "origin", ref)
    if remote:
        fields = remote.split()
        if len(fields) != 2 or fields[1] != ref:
            raise RuntimeError("ambiguous epic update branch")
        head = fields[0]
        run(cwd, "git", "fetch", "--no-tags", "origin", f"{ref}:refs/remotes/origin/{branch}")
    else:
        head = run(cwd, "git", "commit-tree", tree, "-p", base, "-p", main,
                   "-m", f"Bring main {main} into {epic['branch']}")
    if (not re.fullmatch(r"(?:[0-9a-f]{40}|[0-9a-f]{64})", head)
            or run(cwd, "git", "show", "-s", "--no-notes", "--no-show-signature",
                   "--format=%T %P", head).split() != [tree, base, main]):
        raise RuntimeError("epic update branch differs from Git's clean merge")
    if not remote:
        run(cwd, "git", "push", "origin", f"{head}:{ref}")
    prs = json.loads(run(cwd, "gh", "pr", "list", "--repo", repo, "--head", branch,
                         "--state", "all", "--json", "url,state,baseRefName,headRefOid"))
    if prs:
        if (len(prs) != 1 or prs[0]["state"] != "OPEN" or prs[0]["baseRefName"] != epic["branch"]
                or prs[0]["headRefOid"] != head):
            raise RuntimeError("existing epic update PR differs from the exact open proposal; reconcile the run")
        pr = prs[0]["url"]
    else:
        pr = run(cwd, "gh", "pr", "create", "--repo", repo, "--base", epic["branch"], "--head", branch,
                 "--title", "Bring main into " + epic["epic_id"],
                 "--body", f"Clean update from {main} into {base}. Git merge tree {tree}.")
    return {"head": head, "base": base, "pr": pr}


def close_superseded_update_prs(cwd, epic, update, *, run, repo):
    """Close only older, same-repository proposals of this run."""
    current = (update["base"], update["main"]["commit"])
    oid = r"([0-9a-f]{40}|[0-9a-f]{64})"
    branch_pattern = re.compile(re.escape(f"fid-update/{epic['id']}/") + oid + "-" + oid)
    endpoint = f"repos/{repo}/pulls?state=open&base={quote(epic['branch'], safe='')}&per_page=100"
    pages = json.loads(run(cwd, "gh", "api", endpoint, "--hostname", "github.com", "--paginate", "--slurp"))
    for page in pages:
        for pr in page:
            head, base = pr["head"], pr["base"]
            match = branch_pattern.fullmatch(head["ref"])
            if (not match or match.groups() == current or pr["state"] != "open" or base["ref"] != epic["branch"]
                    or (head["repo"] or {}).get("full_name", "").lower() != repo.lower()
                    or (base["repo"] or {}).get("full_name", "").lower() != repo.lower()):
                continue
            # Both tips must belong to the current histories. Another
            # inspection may already have published a newer proposal.
            if not all(old == new or run(cwd, "git", "merge-base", old, new, allowed=(0, 1, 128)) == old
                       for old, new in zip(match.groups(), current)):
                continue
            number = pr["number"]
            url = f"https://github.com/{repo}/pull/{number}"
            if type(number) is not int or number <= 0 or pr["html_url"].lower() != url.lower():
                raise RuntimeError("superseded epic update PR differs from its repository identity")
            run(cwd, "gh", "pr", "close", url, "--repo", repo)
            print(f"epic update: closed superseded proposal {url}", flush=True)


def advance_run_update(cwd, actor, epic, status, *, fid, run, repo):
    """Bring green main in at a task boundary, or schedule the repair."""
    if not epic.get("update_needed") or epic.get("repair"):
        return "none"
    if any(t["epic_id"] == epic["epic_id"] and t["status"] in ("in_progress", "in_review")
           for t in run_tasks(status)):
        return "none"
    early = os.getenv("LOOP_EPIC_UPDATE_REASON", "").strip()
    flags = ("--early", early) if early else ()
    args = ("merge", "epic-update", epic["epic_id"], epic["id"], "--actor", actor)
    plan = fid(cwd, *args, *flags)
    state = plan["state"]
    if state in ("current", "not-due", "busy"):
        return "none"
    if state == "waiting":
        print("epic update: waiting for main CI", flush=True)
        return "waiting"
    if state == "repair":
        print(f"epic update: repair {plan['update']['repair_id']} created", flush=True)
        return "repair"
    update = plan["update"]
    if state != "clean" or update["epic_id"] != epic["epic_id"] or update["conflicts"] or not plan["required_checks"]:
        raise RuntimeError("fid returned invalid clean epic update evidence")
    require_current_target(fid(cwd, "status"), target_for(epic))
    proposal = update_pull_request(cwd, epic, update, run=run, repo=repo)
    pr = checked_pr(cwd, proposal, target_for(epic), run=run, repo=repo)
    if pr["isDraft"]:
        raise RuntimeError("clean epic update must be a ready PR")
    close_superseded_update_prs(cwd, epic, update, run=run, repo=repo)
    try:
        github_checks(cwd, proposal["head"], plan["required_checks"], run, repo, required_jobs=EPIC_CHECKS)
    except ChecksPending as error:
        print(f"epic update: waiting for CI: {error}", flush=True)
        return "waiting"
    except RequiredCheckFailed:
        # Use the same twice-observed current Actions job evidence as task CI
        # returns. A superseded or transient failure must not close the PR.
        failures = required_ci_failures(cwd, {**proposal, "required_checks": plan["required_checks"]}, run, repo)
        if not failures:
            print("epic update: waiting for confirmation of the required CI failure", flush=True)
            return "waiting"
        failure = failures[0]
        reason = (f"Clean update PR {proposal['pr']} at {proposal['head']} failed {failure['check']}: "
                  f"{failure['url']} (attempt {failure['attempt']})")
        repair = fid(cwd, *args, "--early", reason, "--repair", "--base", update["base"], "--main", update["main"]["commit"])
        if repair["state"] == "waiting":
            print("epic update: waiting for main CI before creating repair", flush=True)
            return "waiting"
        if repair["state"] != "repair":
            raise RuntimeError("failed clean update did not create a repair")
        run(cwd, "gh", "pr", "close", proposal["pr"], "--repo", repo)
        print(f"epic update: repair {repair['update']['repair_id']} created after CI failure", flush=True)
        return "repair"
    target = target_for(epic)
    intent = fid(cwd, "merge", "epic-record", epic["epic_id"], "--actor", actor,
                 "--handoff", "", "--head", proposal["head"], "--base", proposal["base"], "--pr", proposal["pr"],
                 "--run-id", target["run_id"], "--branch", target["branch"], *flags)
    permit = intent["permit"]
    expected = {**proposal, "handoff_id": "", "target": target}
    if (permit["request"] != expected or permit["update"] != update or permit["task_id"] != ""
            or permit["repository"].lower() != repo.lower() or permit["actor"] != actor
            or not isinstance(intent["id"], str) or not intent["id"]
            or intent["attribution"] != "epic-pre-approval" or intent["method"] != "merge"):
        raise RuntimeError("epic update intent differs from the exact clean proposal; do not send")
    outcome, _, detail = attempt_merge(cwd, repo, pr["number"], proposal["head"], run)
    print(f"epic update: send {outcome}: {detail} (attempt {intent['id']})", flush=True)
    observed = fid(cwd, "merge", "epic-observe", epic["epic_id"], intent["id"], "--actor", actor)
    if observed["attempt_id"] != intent["id"] or observed["in_epic"] is not True:
        raise RuntimeError(f"epic update attempt {intent['id']}: observation did not verify the merge")
    print(f"epic update: merged at {observed['commit']['sha']}", flush=True)
    return "merged"


def prepare_update_repair(cwd, repair, *, run):
    """Leave the pinned main merge for the repair's builder to resolve."""
    base, main = repair["base"], repair["main"]["commit"]
    if not all(re.fullmatch(r"(?:[0-9a-f]{40}|[0-9a-f]{64})", value) for value in (base, main)):
        raise RuntimeError("invalid pinned epic repair tips")
    if run(cwd, "git", "rev-parse", "HEAD") != base:
        raise RuntimeError("repair worktree is not at its pinned epic base")
    if repair.get("landing_fix"):
        if run(cwd, "git", "merge-base", base, main) != main:
            raise RuntimeError("landing fix base does not include its pinned main commit")
        return
    run(cwd, "git", "merge", "--no-ff", "--no-edit", main, allowed=(0, 1))
    # A successful clean merge already contains main. A conflict must leave
    # exactly that commit as MERGE_HEAD; other Git errors stop the builder.
    head = run(cwd, "git", "rev-parse", "HEAD")
    if head == base:
        if run(cwd, "git", "rev-parse", "--verify", "MERGE_HEAD") != main:
            raise RuntimeError("repair merge did not leave the expected main parent")
    elif run(cwd, "git", "merge-base", head, main) != main:
        raise RuntimeError("repair merge did not include the pinned main commit")


def landing_pull_request(cwd, epic, binding, *, run, repo):
    """Publish or recover the run's draft to the recorded default branch."""
    branch = epic["branch"]
    default = epic["base"]["ref"].removeprefix("origin/")
    fields = "number,url,state,isDraft,headRefOid,baseRefOid,headRefName,baseRefName,isCrossRepository"
    prs = json.loads(run(cwd, "gh", "pr", "list", "--repo", repo, "--head", branch,
                         "--state", "open", "--json", fields))
    if len(prs) > 1:
        raise RuntimeError("ambiguous open landing pull requests")
    if prs:
        url = prs[0]["url"]
    else:
        url = run(cwd, "gh", "pr", "create", "--repo", repo, "--base", default, "--head", branch,
                  "--draft", "--title", "Land " + epic["epic_id"],
                  "--body", "Pre-approved epic awaiting its whole-epic decision.")
    pr = json.loads(run(cwd, "gh", "pr", "view", url, "--repo", repo, "--json", fields))
    number = pr["number"]
    if (type(number) is not int or number <= 0 or url.lower() != f"https://github.com/{repo}/pull/{number}".lower()
            or pr["url"].lower() != url.lower() or pr["state"] != "OPEN" or pr["isDraft"] is not True
            or pr["isCrossRepository"] is not False or pr["headRefName"] != branch or pr["baseRefName"] != default
            or pr["headRefOid"] != binding["head"] or pr["baseRefOid"] != binding["base"]):
        raise RuntimeError("landing PR differs from the exact open same-repository draft")
    return url


def advance_landing(cwd, actor, epic, *, fid, run, repo, backup, review_step):
    args = ("merge", "epic-landing", epic["epic_id"], epic["id"], "--actor", actor)
    plan = fid(cwd, *args)
    if plan["state"] == "not-due":
        return False
    binding = plan["binding"]
    if (plan["state"] not in ("collect", "complete")
            or binding["epic_id"] != epic["epic_id"] or binding["run_id"] != epic["id"]
            or not all(re.fullmatch(r"(?:[0-9a-f]{40}|[0-9a-f]{64})", binding[k])
                       for k in ("head", "base", "tree"))):
        raise RuntimeError("fid returned invalid epic landing evidence binding")
    require_current_target(fid(cwd, "status"), target_for(epic))
    pr = landing_pull_request(cwd, epic, binding, run=run, repo=repo)
    result = fid(cwd, *args, "--pr", pr, "--head", binding["head"], "--base", binding["base"])
    if result["state"] == "not-due" and result.get("binding") is None:
        # A fetched default tip can make landing unavailable while CI waits.
        # A check may already have written a receipt for the previous tip.
        backup(cwd)
        return True
    if result.get("binding") != binding:
        raise RuntimeError("epic landing binding changed during collection; fetch and retry")
    if result["state"] == "repair":
        if not isinstance(result.get("repair_id"), str) or not result["repair_id"]:
            raise RuntimeError("fid returned a landing repair without its work item")
        backup(cwd)
        print(f"epic landing: repair {result['repair_id']} created", flush=True)
        return True
    if result["state"] not in ("collect", "waiting-ci", "complete"):
        raise RuntimeError("fid returned unknown landing collection state")
    if len(result["records"]) != len(plan["records"]):
        backup(cwd)
    # Preserve failed local evidence while CI settles. A confirmed draft
    # failure can return the combined work for repair on the next poll.
    waiting = result["state"] == "waiting-ci"
    if result["missing_checks"] and not waiting:
        raise RuntimeError("epic landing checks need attention: " + ", ".join(result["missing_checks"])
                           + ". Inspect fid epic report before retrying with fid merge epic-landing --retry-failed-checks")
    missing_check_validations = {v["id"] for v in result["missing_validations"] if v["verifier"].startswith("check:")}
    failed_check_validations = any(v["id"] in missing_check_validations and v["state"] == "failed"
                                   for v in result["missing_validations"])
    # Verify runs the entire batch. A failed current validation must not be
    # replaced by another attempt while polling, even if other passes are missing.
    if failed_check_validations and not waiting:
        raise RuntimeError("epic landing validation failed; inspect fid epic report")
    if missing_check_validations and not failed_check_validations and not result["missing_checks"]:
        checks = fid(cwd, "epic", "validation", "verify", epic["epic_id"], "--actor", actor,
                     "--idempotency-key", "loop-landing-validation-" + uuid.uuid4().hex)
        backup(cwd)
        outcomes = ("passed", "failed") if waiting else ("passed",)
        if (checks.get("landing") != binding or not missing_check_validations <= {c["validation_id"] for c in checks["checks"]}
                or any(c["commit"] != binding["head"] or c["outcome"] not in outcomes for c in checks["checks"])):
            raise RuntimeError("epic landing validation failed or changed head; inspect fid epic report")
    if waiting:
        print(f"epic landing: waiting for draft CI on {binding['head']}", flush=True)
        return True
    if not result["ci_current"]:
        raise RuntimeError("epic landing CI has no current receipt")
    if missing_check_validations:
        # Verification wrote new evidence; refresh the whole landing plan
        # before a reviewer sees it or a page is declared complete.
        return True
    page = result["whole_review"]
    if page["next"] == "changes":
        raise RuntimeError(f"whole-epic review requests changes on {binding['head']}; inspect fid epic report {epic['epic_id']}")
    if page["next"] != "complete":
        return review_step(binding, page, pr)
    print(f"epic decision page: {binding['head']} · {pr} · inspect fid epic report {epic['epic_id']}", flush=True)
    return False
