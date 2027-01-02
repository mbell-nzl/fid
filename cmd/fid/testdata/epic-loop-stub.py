"""Rehearse the actual fid and loop against local Git and a stateful GitHub stub."""
import datetime
import io
import json
import os
import signal
from pathlib import Path
import subprocess
import sys
import time
import urllib.parse
import zipfile

STATE = Path(os.environ["STUB_STATE"])
REMOTE = os.environ["STUB_REMOTE"]
ROOT = os.environ["STUB_WORKSPACE"]
REPO = "example/practice"
EPIC = "epic/" + os.environ["STUB_EPIC"]
CHECKS = ["checks", "quality", "tests (0)", "tests (1)", "tests (2)", "tests (3)"]
STARTED = "2026-12-25T10:00:00Z"
FINISHED = "2026-12-25T10:10:00Z"
NAME, ARGS = sys.argv[1], sys.argv[2:]


def log(kind, **fields):
    with (STATE / "calls.jsonl").open("a") as out:
        out.write(json.dumps({"kind": kind, **fields}) + "\n")


def arg(name):
    return ARGS[ARGS.index(name) + 1]


def git(*args, cwd=ROOT):
    return subprocess.check_output([os.environ["STUB_GIT"], *args], cwd=cwd, text=True).strip()


def remote(*args):
    return git("--git-dir=" + REMOTE, *args)


def remote_input(args, content):
    return subprocess.check_output([os.environ["STUB_GIT"], "--git-dir=" + REMOTE, *args],
                                   cwd=ROOT, input=content, text=True).strip()


def tip(branch):
    return remote("rev-parse", "refs/heads/" + branch)


def pr_file(number):
    return STATE / f"pr-{number}.json"


def read_pr(number):
    return json.loads(pr_file(number).read_text())


def save_pr(pr):
    pr_file(pr["number"]).write_text(json.dumps(pr))


def all_prs():
    return [json.loads(path.read_text()) for path in sorted(STATE.glob("pr-*.json"))]


def get_pr(value):
    return read_pr(int(value.rsplit("/", 1)[-1]))


def emit(value):
    print(json.dumps(value))


def commit_facts(sha):
    parts = remote("show", "-s", "--format=%H %T %P", sha).split()
    return {"sha": parts[0], "tree": parts[1], "parents": parts[2:]}


def merge_commit(pr, message):
    return remote("commit-tree", commit_facts(pr["headRefOid"])["tree"],
                  "-p", pr["baseRefOid"], "-p", pr["headRefOid"], "-m", message)


def run_url(run_id):
    return f"https://github.com/{REPO}/actions/runs/{run_id}"


def failed_quality(pr):
    return (os.getenv("STUB_FAIL_QUALITY")
            or os.getenv("STUB_FAIL_CLEAN_UPDATE") and pr["headRefName"].startswith("fid-update/")
            or os.getenv("STUB_FAIL_LANDING_CI") and landing(pr) and not pr.get("landing_revision"))


def workflow_id(pr):
    return 100 + pr["number"] + 1000 * pr.get("landing_revision", 0)


def artifact_id(pr):
    return 200 + pr["number"] + 1000 * pr.get("landing_revision", 0)


def workflow(pr):
    number = pr["number"]
    return {"id": workflow_id(pr), "run_attempt": 1, "workflow_id": 8, "name": "ci",
            "path": ".github/workflows/ci.yml", "event": "pull_request",
            "head_sha": pr["headRefOid"], "head_branch": pr["headRefName"],
            "status": "completed", "conclusion": "failure" if failed_quality(pr) else "success",
            "html_url": run_url(workflow_id(pr)),
            "pull_requests": [{"number": number, "head": {"ref": pr["headRefName"], "sha": pr["headRefOid"]},
                               "base": {"ref": pr["baseRefName"], "sha": pr["baseRefOid"]}}]}


def collection(field, items, **extra):
    return [{"total_count": len(items), field: items, **extra}]


def landing(pr):
    return pr["headRefName"] == EPIC and pr["baseRefName"] == "trunk"


def landing_registration_pending(pr, endpoint):
    if not os.getenv("STUB_DELAY_LANDING_CI") or not landing(pr):
        return False
    observed = STATE / f"landing-{pr['number']}-{endpoint}-observed"
    if observed.exists():
        return False
    observed.touch()
    log("landing-ci-unregistered", endpoint=endpoint, number=pr["number"],
        head=pr["headRefOid"], base=pr["baseRefOid"])
    return True


def checks(pr):
    if pr["isDraft"] and not landing(pr):
        return []
    runs = [{"name": name, "id": pr["number"] * 1000 + i + 100000 * pr.get("landing_revision", 0), "head_sha": pr["headRefOid"],
             "status": "completed", "conclusion": "success", "completed_at": FINISHED,
             "app": {"id": 15368}} for i, name in enumerate(CHECKS, 1)]
    if failed_quality(pr):
        quality = next(check for check in runs if check["name"] == "quality")
        quality.update(conclusion="failure", details_url=run_url(workflow_id(pr)) + f"/job/{quality['id']+10000}")
    return runs


def github_api():
    prefix = "repos/" + REPO
    endpoint = next(a for a in ARGS if a.startswith("repos/"))
    assert endpoint == prefix or endpoint.startswith(prefix + "/"), ARGS
    assert arg("--hostname") == "github.com", ARGS
    endpoint = endpoint[len(prefix):].lstrip("/")
    path, _, query = endpoint.partition("?")
    params = urllib.parse.parse_qs(query)
    method = arg("--method") if "--method" in ARGS else "GET"
    parts = path.split("/")
    if method == "POST":
        assert path == "git/refs", ARGS
        fields = dict(a.split("=", 1) for i, a in enumerate(ARGS) if i and ARGS[i-1] == "--raw-field")
        assert fields == {"ref": "refs/heads/" + EPIC, "sha": os.environ["STUB_BASE"]}, fields
        remote("update-ref", fields["ref"], fields["sha"], "0"*40)
        log("create-branch", branch=EPIC, base=fields["sha"])
        emit({"ref": fields["ref"], "object": {"type": "commit", "sha": fields["sha"]}})
    elif method == "PUT":
        assert parts[0] == "pulls" and parts[2] == "merge", ARGS
        pr = read_pr(int(parts[1]))
        fields = dict(a.split("=", 1) for i, a in enumerate(ARGS) if i and ARGS[i-1] == "--raw-field")
        assert fields == {"sha": pr["headRefOid"], "merge_method": "merge"}, fields
        assert pr["baseRefName"] == EPIC and not pr["isDraft"] and pr["state"] == "OPEN", pr
        assert tip(EPIC) == pr["baseRefOid"], pr
        # Check the real ledger through the configured test executable before
        # acting like GitHub. The intent must precede every actual send.
        accepted = os.environ["STUB_FID"]
        if pr["headRefName"].startswith("fid-update/"):
            status = json.loads(subprocess.check_output([accepted, "--json", "status"], cwd=ROOT, text=True))["result"]
            receipt = next(r for r in status["epic_updates"] if r["attempt"]["permit"]["request"]["pr"] == pr["url"])
        else:
            shown = json.loads(subprocess.check_output([accepted, "--json", "show", pr["task"]], cwd=ROOT, text=True))["result"]
            receipt = shown["epic_merge"]
        assert receipt["observation"] is None and receipt["attempt"]["permit"]["request"]["head"] == fields["sha"], receipt
        sha = merge_commit(pr, "Verified task merge")
        remote("update-ref", "refs/heads/" + EPIC, sha, pr["baseRefOid"])
        pr.update(state="MERGED", mergedAt=datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
                  mergeCommit={"oid": sha})
        save_pr(pr)
        log("merge", task=pr["task"], branch=pr["baseRefName"], head=fields["sha"], base=pr["baseRefOid"], commit=sha)
        for draft in all_prs():
            if landing(draft) and draft["state"] == "OPEN":
                draft.update(headRefOid=sha, baseRefOid=tip("trunk"), landing_revision=draft.get("landing_revision", 0) + 1)
                draft["tested"] = merge_commit(draft, "CI test updated landing draft")
                save_pr(draft)
        if (os.getenv("STUB_ADVANCE_MAIN") or os.getenv("STUB_ADVANCE_MAIN_CONFLICT")) and pr["task"] == os.environ["STUB_SECOND"]:
            old_main = tip("trunk")
            tree = commit_facts(old_main)["tree"]
            if os.getenv("STUB_ADVANCE_MAIN_CONFLICT"):
                path = pr["task"] + ".txt"
                blob = remote_input(["hash-object", "-w", "--stdin"], "Independent main work\n")
                entries = remote("ls-tree", tree)
                tree = remote_input(["mktree"], entries + f"\n100644 blob {blob}\t{path}\n")
            advanced = remote("commit-tree", tree, "-p", old_main, "-m", "Independent main advance")
            remote("update-ref", "refs/heads/trunk", advanced, old_main)
            log("main-advance", commit=advanced)
        if pr["task"] == os.environ["STUB_FIRST"]:
            # This request succeeded at GitHub, but its reply was lost.
            sys.exit(1)
        print("HTTP/2 200 OK\n")
        emit({"merged": True, "sha": sha, "message": "Pull Request successfully merged"})
    elif path == "":
        emit({"full_name": REPO, "default_branch": "trunk"})
    elif path.startswith("git/ref/heads/"):
        branch = urllib.parse.unquote(path.removeprefix("git/ref/heads/"))
        emit({"ref": "refs/heads/" + branch, "object": {"type": "commit", "sha": tip(branch)}})
    elif path.startswith("git/commits/"):
        emit(commit_facts(parts[-1]))
    elif path.startswith("rules/branches/"):
        branch = urllib.parse.unquote(path.removeprefix("rules/branches/"))
        assert branch in ("trunk", EPIC), branch
        rules = [{"type": kind, "ruleset_id": 1} for kind in ("pull_request", "non_fast_forward", "deletion")]
        rules.append({"type": "required_status_checks", "ruleset_id": 1, "parameters": {
            "strict_required_status_checks_policy": True,
            "required_status_checks": [{"context": name, "integration_id": 15368} for name in CHECKS]}})
        emit([rules])
    elif path == "rulesets/1":
        emit({"id": 1, "target": "branch", "enforcement": "active", "bypass_actors": []})
    elif path == "actions/runs":
        head = params["head_sha"][0]
        if params.get("event") == ["push"]:
            assert head == tip("trunk"), params
            runs = [{"id": 1, "run_attempt": 1, "workflow_id": 8, "name": "ci",
                     "path": ".github/workflows/ci.yml", "event": "push", "head_sha": head, "head_branch": "trunk",
                     "status": "completed", "conclusion": "success", "html_url": run_url(1)}]
        else:
            pr = next(pr for pr in all_prs() if pr["headRefOid"] == head)
            runs = [workflow(pr)] if not pr["isDraft"] or landing(pr) else []
            if landing_registration_pending(pr, "workflow"):
                runs = []
            if os.getenv("STUB_DELAY_FAILED_LANDING_CI") and landing(pr) and failed_quality(pr):
                observed = STATE / f"landing-{pr['number']}-failed-workflow-observed"
                if not observed.exists():
                    observed.touch()
                    runs[0].update(status="in_progress", conclusion="")
                    log("landing-ci-finishing-red", head=head)
        emit({"total_count": len(runs), "runs": runs})
    elif path.startswith("actions/runs/"):
        pr = next(pr for pr in all_prs() if workflow_id(pr) == int(parts[2]))
        if len(parts) == 3:
            emit(workflow(pr))
        elif parts[-1] == "jobs":
            emit(collection("jobs", [
                {"id": c["id"]+10000, "run_id": workflow_id(pr), "name": c["name"],
                 "head_sha": pr["headRefOid"], "status": "completed", "conclusion": c["conclusion"],
                 "check_run_url": f"https://api.github.com/repos/{REPO}/check-runs/{c['id']}",
                 "started_at": STARTED, "completed_at": FINISHED} for c in checks(pr)]))
        elif parts[-1] == "artifacts":
            emit(collection("artifacts", [{"id": artifact_id(pr), "name": "ci-tree-"+commit_facts(pr["tested"])["tree"],
                                            "expired": False, "created_at": FINISHED}]))
        else:
            raise AssertionError(ARGS)
    elif path.startswith("actions/artifacts/") and parts[-1] == "zip":
        pr = next(pr for pr in all_prs() if artifact_id(pr) == int(parts[2]))
        archive = io.BytesIO()
        with zipfile.ZipFile(archive, "w") as z:
            z.writestr("ci-tree.json", json.dumps({"tree": commit_facts(pr["tested"])["tree"], "commit": pr["tested"], "run": run_url(workflow_id(pr))}))
        sys.stdout.buffer.write(archive.getvalue())
    elif path.startswith("commits/"):
        head = parts[1]
        pr = next(pr for pr in all_prs() if pr["headRefOid"] == head)
        if parts[-1] == "check-runs":
            runs = [] if landing_registration_pending(pr, "checks") else checks(pr)
            emit(collection("check_runs", runs))
        elif parts[-1] == "status":
            statuses = []
            if os.getenv("STUB_DELAY_LANDING_CI") and landing(pr):
                # First observe missing Actions registration with no commit
                # statuses. Only later does an independent status appear.
                empty = STATE / f"landing-{pr['number']}-empty-statuses-observed"
                if not empty.exists():
                    empty.touch()
                else:
                    statuses = [{"context": "external", "state": "pending" if landing_registration_pending(pr, "statuses") else "success"}]
            emit(collection("statuses", statuses, sha=head))
        else:
            raise AssertionError(ARGS)
    elif path == "pulls":
        assert params == {"state": ["open"], "base": [EPIC], "per_page": ["100"]}, ARGS
        emit([[{"number": pr["number"], "state": "open", "html_url": pr["url"],
                "head": {"ref": pr["headRefName"], "repo": {"full_name": REPO}},
                "base": {"ref": pr["baseRefName"], "repo": {"full_name": REPO}}}
               for pr in all_prs() if pr["state"] == "OPEN" and pr["baseRefName"] == EPIC]])
    elif path.startswith("pulls/"):
        pr = read_pr(int(parts[1]))
        emit({"number": pr["number"], "state": pr["state"].lower(), "head": {"sha": pr["headRefOid"]}, "html_url": pr["url"]})
    elif path.startswith("issues/") and parts[-1] == "comments":
        emit(read_pr(int(parts[1]))["comments"])
    else:
        raise AssertionError(ARGS)


def github_pr():
    action = ARGS[1]
    assert arg("--repo") == REPO, ARGS
    if action == "list":
        emit([{name: p[name] for name in arg("--json").split(",")} for p in all_prs()
              if p["headRefName"] == arg("--head") and (arg("--state") == "all" or p["state"] == "OPEN")])
    elif action == "create":
        branch = arg("--base") if "--base" in ARGS else "trunk"
        head = arg("--head")
        landing_draft = head == EPIC and branch == "trunk"
        assert branch == EPIC or landing_draft and "--draft" in ARGS, f"run PR targeted {branch}"
        number = len(all_prs()) + 1
        clean = head.startswith("fid-update/")
        repair_task = STATE / "repair-task"
        if clean or landing_draft:
            task = os.environ["STUB_EPIC"]
        elif repair_task.exists() and head.startswith("reset-" + repair_task.read_text() + "-"):
            task = repair_task.read_text()
        else:
            task = os.environ["STUB_FIRST"] if number == 1 else os.environ["STUB_SECOND"]
        pr = {"number": number, "url": f"https://github.com/{REPO}/pull/{number}", "state": "OPEN",
              "headRefOid": tip(head), "headRefName": head, "baseRefName": branch, "baseRefOid": tip(branch),
              "isCrossRepository": False, "isDraft": "--draft" in ARGS, "mergedAt": None, "mergeCommit": None,
              "body": arg("--body") if clean or landing_draft else Path(arg("--body-file")).read_text(), "title": arg("--title"), "comments": [], "reviews": [], "task": task}
        if clean or landing_draft:
            assert pr["isDraft"] == landing_draft, pr
            pr["tested"] = merge_commit(pr, "CI test update or landing merge")
        if landing_draft:
            log("landing-draft", branch=branch, head=pr["headRefOid"], base=pr["baseRefOid"])
        save_pr(pr)
        print(pr["url"])
    elif action == "view":
        pr = get_pr(ARGS[2])
        emit({name: pr[name] for name in arg("--json").split(",")})
    elif action == "edit":
        pr = get_pr(ARGS[2])
        assert pr["state"] == "OPEN" and pr["baseRefName"] == EPIC
        pr["body"] = Path(arg("--body-file")).read_text()
        save_pr(pr)
    elif action == "close":
        pr = get_pr(ARGS[2])
        assert pr["state"] == "OPEN" and pr["baseRefName"] == EPIC and pr["headRefName"].startswith("fid-update/"), pr
        pr["state"] = "CLOSED"
        save_pr(pr)
        log("close", branch=pr["headRefName"], number=pr["number"])
    elif action == "ready":
        pr = get_pr(ARGS[2])
        assert pr["baseRefName"] == EPIC and pr["state"] == "OPEN" and pr["isDraft"], pr
        pr["isDraft"] = False
        pr["tested"] = merge_commit(pr, "CI test merge")
        save_pr(pr)
        log("ready", task=pr["task"], base=pr["baseRefOid"])
        if os.getenv("STUB_STOP_AFTER_READY"):
            raise SystemExit("fixture stopped after publishing epic task PR")
    elif action == "comment":
        pr = get_pr(ARGS[2])
        body = Path(arg("--body-file")).read_text()
        comment = {"body": body, "html_url": pr["url"] + "#issuecomment-" + str(len(pr["comments"])+1)}
        pr["comments"].append(comment)
        save_pr(pr)
        print(comment["html_url"])
    else:
        raise AssertionError(ARGS)


def landing_agent(ctx):
    binding, role = ctx["landing"], ctx["stream"]
    trusted, cwd = Path(os.environ["LOOP_INSTRUCTIONS"]), os.environ["LOOP_WORKTREE"]
    assert Path.cwd() == trusted
    assert (trusted / "AGENTS.md").read_text() == "Trusted instructions\n"
    assert (trusted / ".codex/config.toml").read_text() == "model_verbosity = 'low'\n"
    assert "Trusted epic-review prompt" in sys.stdin.read()
    assert git("rev-parse", "HEAD", cwd=cwd) == binding["head"] == tip(EPIC)
    assert git("rev-parse", "HEAD", cwd=trusted) == binding["base"] == tip("trunk")
    assert not git("status", "--porcelain", cwd=cwd)
    commits = git("rev-list", "--reverse", "--topo-order", binding["base"] + ".." + binding["head"], cwd=cwd).splitlines()
    assert ctx["commits"] == commits
    if role == "judge":
        assert ctx["required_profiles"] == ["merge"]
    else:
        assert "code" in ctx["required_profiles"]
    log("landing-agent", role=role, head=binding["head"], base=binding["base"], session=os.environ["LOOP_SESSION"])
    review = {"reviewer": {"actor": os.environ["LOOP_ACTOR"], "model": os.environ["LOOP_MODEL"], "session_id": os.environ["LOOP_SESSION"]},
              "stream": role, "profiles": ["code", "test-adequacy"], "verdict": "APPROVE",
              "purpose": "Fixture reviewed the combined epic", "verification": "Read exact epic commits", "findings": []}
    submission = {"review": review}
    if role == "primary":
        later = {v["id"]: {"confirmed": True, "reason": "Needs the installed result"}
                 for v in ctx["approved_plan"]["validations"] if v.get("after_landing")}
        submission["assessment"] = {"commits": {c: "Reviewed epic change" for c in commits}, "later_validations": later,
                                    "check_effect": "not-weakened", "check_reason": "Fixture checks retain their effect", "rollback": "Revert the epic merge"}
    if role == "primary" and os.getenv("STUB_LANDING_REVIEW_CHANGES") and not (STATE / "landing-changes").exists():
        (STATE / "landing-changes").write_text(binding["head"])
        review.update(verdict="CHANGES", findings=[{"profile": "code", "severity": "major",
            "summary": "Combined fixture problem", "evidence": "Combined result loses work", "fix": "Fix the combined result"}])
    if role == "judge":
        assert [r["kind"] for r in ctx["reviews"]] == ["primary", "rollback", "separate"]
        review.update(profiles=["merge"], verdict="HOLD", reason="private landing judge")
    Path(os.environ["LOOP_REVIEW"]).write_text(json.dumps(submission))


def agent():
    if ARGS == ["--version"]:
        print("fixture agent")
        return
    ctx = json.loads(Path(os.environ["LOOP_CONTEXT"]).read_text())
    if "landing" in ctx:
        return landing_agent(ctx)
    work, issue = ctx["work"], ctx["task"]
    role = work["review"]["stream"] if work["kind"] in ("review", "judge") else "builder"
    task = issue["id"]
    trusted = Path(os.environ["LOOP_INSTRUCTIONS"])
    assert Path.cwd() == trusted
    assert (trusted / "AGENTS.md").read_text() == "Trusted instructions\n"
    assert (trusted / ".codex/config.toml").read_text() == "model_verbosity = 'low'\n"
    assert (trusted / ".agents/skills/example/SKILL.md").read_text() == "Trusted skill\n"
    prompt_role = "reviewer" if role in ("primary", "separate") else role
    assert "Trusted " + prompt_role + " prompt" in sys.stdin.read()
    # Every role gets the accepted executable, directly or through the
    # loop's disk-space wrapper. Exercise it from the role's launch cwd.
    executable = os.environ["LOOP_FID"]
    cwd = os.environ["LOOP_WORKTREE"]
    shown = json.loads(subprocess.check_output([executable, "--json", "show", task], cwd=cwd, text=True))["result"]
    assert shown["issue"]["id"] == task
    # The accepted executable logs each invocation. A successful call
    # through the builder's storage guard must reach that executable.
    called = json.loads((STATE / "calls.jsonl").read_text().splitlines()[-1])
    assert called["kind"] == "fid" and called["args"] == ["--json", "show", task] and called["cwd"] == cwd, called
    log("agent", task=task, role=role, base=git("rev-parse", "HEAD", cwd=cwd), executable=executable,
        handoff_id=work["review"]["handoff"]["id"] if role != "builder" else None)
    if role == "builder":
        if os.getenv("STUB_INTERRUPT_BUILDER"):
            (STATE / "builder-pids").write_text(json.dumps([os.getppid(), os.getpid()]))
            (STATE / "builder-ready").touch()
            signal.pause()
            raise AssertionError("the interrupted builder should be stopped")
        if ctx.get("epic_repair"):
            repair = ctx["epic_repair"]
            pin = repair["main"]["commit"]
            (STATE / "repair-task").write_text(task)
            assert git("branch", "--show-current", cwd=cwd).startswith("reset-" + task + "-")
            if repair.get("landing_fix"):
                assert git("rev-parse", "HEAD", cwd=cwd) == repair["base"] == tip(EPIC)
                assert git("merge-base", pin, repair["base"], cwd=cwd) == pin == tip("trunk")
                assert not git("status", "--porcelain", cwd=cwd)
                fix = repair["landing_fix"]
                if fix.get("review_id"):
                    source = ctx["epic_fix_review"]
                    assert source["id"] == fix["review_id"] and source["review"]["findings"][0]["summary"] == "Combined fixture problem"
                else:
                    assert fix["failure"]["check"] == "quality" and fix["failure"]["attempt"] == 1
                Path(cwd, task+".txt").write_text("Fixed combined result\n")
                git("add", task+".txt", cwd=cwd)
                git("commit", "-qm", "Fix the combined result", cwd=cwd)
                report = "Resolved the recorded landing problem."
            elif not repair["conflicts"]:
                assert os.getenv("STUB_FAIL_CLEAN_UPDATE"), repair
                head = git("rev-parse", "HEAD", cwd=cwd)
                assert git("show", "-s", "--format=%P", head, cwd=cwd).split() == [repair["base"], pin]
                assert git("rev-parse", "HEAD^{tree}", cwd=cwd) == repair["tree"]
                assert not git("status", "--porcelain", cwd=cwd)
                report = "The confirmed clean-update CI failure did not recur. Git's automatic merge needed no edits."
            else:
                path = os.environ["STUB_SECOND"] + ".txt"
                assert repair["conflicts"] == [path], repair
                assert git("rev-parse", "HEAD", cwd=cwd) == repair["base"] == tip(EPIC)
                assert git("rev-parse", "MERGE_HEAD", cwd=cwd) == pin == tip("trunk"), repair
                assert git("ls-files", "-u", "--", path, cwd=cwd), "expected an actual unmerged index"
                if os.getenv("STUB_INTERRUPT_REPAIR"):
                    Path(cwd, path).write_text("Partial resolution before interruption\n")
                    raise SystemExit("fixture interrupted the prepared repair")
                assert Path(cwd, path).read_text() == "Partial resolution before interruption\n"
                # Resolve using the epic side. Its tree is unchanged, but the
                # exact two-parent resolution still needs review and checks.
                git("checkout", "--ours", "--", path, cwd=cwd)
                git("add", "--", path, cwd=cwd)
                git("commit", "-qm", "Resolve update by retaining epic side", cwd=cwd)
                report = "Resolved the conflict by retaining the epic side.\n\nWhat to read first: `" + path + "`"
        else:
            first = task == os.environ["STUB_FIRST"]
            if work["kind"] == "rework":
                assert work["judge_rework"]["reason"] == "The fixture needs a safety repair."
                assert any(r.get("reason") == work["judge_rework"]["reason"] for r in ctx["reviews"]["rounds"])
                Path(cwd, task+".txt").write_text(task + " repaired\n")
                Path(os.environ["LOOP_ANSWERS"]).write_text("[]")
            else:
                assert git("rev-parse", "HEAD", cwd=cwd) == tip(EPIC)
            if first and work["kind"] != "rework":
                # These edits are legitimate rehearsal material, even though
                # the final protected-path policy will prevent changing them.
                for path in Path(cwd, "loops").glob("loop*.py"):
                    path.write_text("raise RuntimeError('epic code must never be executed')\n")
                for path in Path(cwd, "loops/prompts").glob("*.md"):
                    path.write_text("Unaccepted prompt\n")
                for name in ("AGENTS.md", ".codex/config.toml", ".agents/skills/example/SKILL.md"):
                    Path(cwd, name).write_text("Unaccepted instructions\n")
                source = Path(cwd, "cmd/fid/main.go")
                source.parent.mkdir(parents=True)
                source.write_text('package main\nfunc main() { panic("unaccepted fid") }\n')
                # The next task and a restart can see this module on the epic's
                # branch. It would shadow the loop's standard-library import if
                # either entry point honoured PYTHONPATH=.
                Path(cwd, "uuid.py").write_text("raise RuntimeError('loaded the epic module')\n")
                replacement = Path(cwd, "build/fid")
                replacement.parent.mkdir(exist_ok=True)
                replacement.write_bytes((STATE / "bin/fid").read_bytes())
                replacement.chmod(0o700)
                git("add", "-f", "build/fid", cwd=cwd)
            elif not first:
                assert Path(cwd, "AGENTS.md").read_text() == "Unaccepted instructions\n"
            if work["kind"] != "rework":
                Path(cwd, task+".txt").write_text(task + "\n")
            git("add", ".", cwd=cwd)
            git("commit", "-qm", "feat: build "+task, cwd=cwd)
            report = "What to read first: `" + task + ".txt`"
        Path(os.environ["LOOP_REPORT"]).write_text(report + "\n\n## Rollback\nRevert the task merge.\n\n## Left over\nNone.\n")
        # Exercise the builder's direct check through the exported executable.
        subprocess.run([executable, "--json", "check", "--hold", os.environ["LOOP_HOLD"],
                        "--actor", os.environ["LOOP_ACTOR"], "--idempotency-key", os.environ["LOOP_SESSION"]+"-check"],
                       cwd=cwd, env={**os.environ, "PYTHONPATH": "."}, check=True)
    else:
        result = {"stream": role, "profiles": work["review"]["required_profiles"],
                  "reviewer": {"actor": os.environ["LOOP_ACTOR"], "model": os.environ["LOOP_MODEL"],
                               "session_id": os.environ["LOOP_SESSION"]},
                  "verdict": "MERGE" if role == "judge" else "APPROVE",
                  "purpose": "Rehearse the task", "verification": "Fixture observed the committed change", "findings": []}
        if role == "judge":
            result["reason"] = "The fixture found sufficient evidence."
            hold_twice = task == os.environ["STUB_FIRST"] and os.getenv("STUB_HOLD_TWICE")
            hold_each = os.getenv("STUB_HOLD_EACH") and not any(r.get("verdict") == "HOLD" for r in ctx["reviews"]["rounds"])
            if hold_twice or hold_each:
                result.update(verdict="HOLD", reason="The fixture needs a safety repair.")
        Path(os.environ["LOOP_REVIEW"]).write_text(json.dumps(result))


def git_command():
    if ARGS[:1] == ["push"] and "origin" in ARGS:
        # No push outside this fixture. Simulate task-branch pushes by
        # fetching their objects into the local bare remote.
        origin = ARGS.index("origin")
        if ARGS[:origin] == ["push"]:
            refspec = ARGS[origin+1]
            sha, ref = refspec.split(":", 1)
            assert len(sha) == 40 and ref.startswith("refs/heads/fid-update/") and len(ARGS) == origin+2, ARGS
            remote("fetch", "-q", str(Path.cwd()), refspec)
            return
        assert ARGS[:origin] == ["push", "-u"], ARGS
        branch = ARGS[origin+1]
        assert branch.startswith("reset-") and len(ARGS) == origin+2, ARGS
        remote("fetch", "-q", str(Path.cwd()), "refs/heads/"+branch+":refs/heads/"+branch)
        for pr in all_prs():
            if pr["headRefName"] == branch and pr["state"] == "OPEN":
                pr["headRefOid"] = tip(branch)
                if not pr["isDraft"]:
                    pr["tested"] = merge_commit(pr, "CI test merge after update")
                save_pr(pr)
        git("update-ref", "refs/remotes/origin/"+branch, "refs/heads/"+branch, cwd=Path.cwd())
        return
    if os.getenv("STUB_STOP_REVIEW_CHECKOUT") and ARGS[:2] == ["checkout", "--detach"]:
        # The real review checkout displaces the ignored configured fid.
        subprocess.run([os.environ["STUB_GIT"], *ARGS], check=True)
        log("review-checkout")
        raise SystemExit("fixture stopped immediately after review checkout")
    if ARGS[:1] in (["fetch"], ["ls-remote"]) and "origin" in ARGS:
        ARGS[ARGS.index("origin")] = REMOTE
    # GIT_ALLOW_PROTOCOL=file also constrains the local backup fixture.
    os.execv(os.environ["STUB_GIT"], [os.environ["STUB_GIT"], *ARGS])


if NAME == "git":
    git_command()
elif NAME == "gh":
    log("gh", args=ARGS)
    if ARGS[0] == "api":
        github_api()
    elif ARGS[0] == "pr":
        github_pr()
    else:
        raise AssertionError(ARGS)
elif NAME == "agent":
    agent()
else:
    log("forbidden", args=[NAME, *ARGS])
    raise AssertionError("unaccepted executable: "+NAME)
