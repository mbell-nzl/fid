#!/usr/bin/env python3
"""Agents and GitHub for the first-loop journeys; never contacts a service."""
import json
import os
from pathlib import Path
import subprocess
import sys

state = Path(os.environ["FIRST_LOOP_STATE"])
scenario = os.environ["FIRST_LOOP_SCENARIO"]
args = sys.argv[1:]


def log(**fields):
    with (state / "calls.jsonl").open("a") as out:
        out.write(json.dumps({"cwd": str(Path.cwd()), **fields}) + "\n")


def fid(*argv):
    return json.loads(subprocess.check_output([os.environ["LOOP_FID"], "--json", *argv], text=True))["result"]


def push_target():
    local = state / "local-push-target"
    if local.exists():
        return local.read_text()
    return subprocess.check_output(["git", "remote", "get-url", "--push", "origin"], text=True).strip()


def pushed_head():
    branch = subprocess.check_output(["git", "branch", "--show-current"], text=True).strip()
    target = push_target()
    refs = subprocess.check_output(["git", "ls-remote", target, "refs/heads/" + branch], text=True).split()
    return {"head": subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip(),
            "remote_head": refs[0] if refs else None}


if Path(sys.argv[0]).name == "gh":
    assert args[:2] != ["pr", "merge"], "loop must never merge"
    if args[:2] == ["pr", "list"]:
        print(json.dumps([{"url": "https://github.com/mbell-nzl/fid/pull/63"}] if (state / "pr").exists() else []))
    elif args[:2] == ["pr", "create"]:
        log(kind="create", title=args[args.index("--title") + 1], draft="--draft" in args, body=Path(args[args.index("--body-file") + 1]).read_text(), **pushed_head())
        if scenario == "leftovers" and not (state / "create-failed").exists():
            (state / "create-failed").touch()
            print("PR create failed after leftovers were filed", file=sys.stderr)
            sys.exit(1)
        (state / "pr").write_text(args[args.index("--head") + 1])
        print("https://github.com/mbell-nzl/fid/pull/63")
    elif args[:2] == ["pr", "edit"]:
        log(kind="edit", body=Path(args[args.index("--body-file") + 1]).read_text(), **pushed_head())
    elif args[:2] == ["pr", "ready"] and "--undo" in args:
        log(kind="draft", task_status=fid("show", os.environ["FIRST_LOOP_TASK"])["issue"]["status"])
        (state / "ready").unlink()
    elif args[:2] == ["pr", "ready"]:
        if (state / "ready").exists():
            print("PR is already ready", file=sys.stderr)
            sys.exit(1)
        rounds = [r for r in fid("review", "list", os.environ["FIRST_LOOP_TASK"])["rounds"] if r["stream"] != "judge"]
        log(kind="ready", recorded=bool(rounds and rounds[-1]["verdict"] == "APPROVE"))
        (state / "ready").touch()
    elif args[:2] == ["pr", "view"] and args[-1] in ("number,url,state,mergedAt,mergeCommit,headRefOid,headRefName,baseRefName,baseRefOid,isCrossRepository,body", "number,url,state,mergedAt,mergeCommit,headRefOid,headRefName,baseRefName,baseRefOid,isCrossRepository,body,isDraft", "headRefOid,isDraft,state"):
        pr_identifier = "https://github.com/mbell-nzl/fid/pull/63" if args[-1] == "headRefOid,isDraft,state" else "63"
        assert args[2:6] == [pr_identifier, "--repo", "mbell-nzl/fid", "--json"], args
        if (state / "pr-unavailable").exists():
            print("offline fixture", file=sys.stderr)
            sys.exit(1)
        branch = (state / "pr").read_text()
        target = push_target()
        refs = subprocess.check_output(["git", "ls-remote", target, "refs/heads/" + branch], text=True).split()
        head = refs[0] if refs else None
        if (state / "pr-unavailable-after-push").exists() and head != (state / "pr-unavailable-after-push").read_text():
            print("offline after push", file=sys.stderr)
            sys.exit(1)
        pr = {"number": 63, "url": "https://github.com/mbell-nzl/fid/pull/63",
                          "state": "OPEN", "mergedAt": None, "mergeCommit": None,
                          "headRefOid": head,
                          "headRefName": branch,
                          "baseRefName": "trunk", "baseRefOid": subprocess.check_output(["git", "rev-parse", "origin/trunk"], text=True).strip(),
                          "isCrossRepository": False, "body": "Fixture completion report", "isDraft": not (state / "ready").exists()}
        if (state / "pr-observation").exists():
            pr.update(json.loads((state / "pr-observation").read_text()))
        merged = state / "pr-merged-after-push"
        if merged.exists() and head != merged.read_text():
            pr.update(state="MERGED", mergedAt="2026-12-26T00:00:00Z", mergeCommit={"oid": "a" * 40}, headRefOid=merged.read_text())
        print(json.dumps(pr))
    elif args[:2] == ["pr", "view"] and args[-1] == "url,title,body,comments,reviews,headRefName,headRefOid,baseRefName,baseRefOid":
        assert args[2:6] == ["https://github.com/mbell-nzl/fid/pull/63", "--repo", "mbell-nzl/fid", "--json"], args
        print(json.dumps({
            "url": "https://github.com/mbell-nzl/fid/pull/63", "title": "First-loop PR fixture",
            "body": "Fixture completion report: `change_test.go`\n\n## Rollback\nRevert the change.\n",
            "comments": [{"author": {"login": "mark"}, "body": "PR comment: inspect the retry."}],
            "reviews": [{"author": {"login": "reviewer"}, "body": "PR review: retry verified.", "state": "APPROVED"}],
            "headRefName": "reset-first-loop-task",
            "headRefOid": subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip(),
            "baseRefName": "trunk",
            "baseRefOid": subprocess.check_output(["git", "rev-parse", "refs/remotes/origin/trunk"], text=True).strip(),
        }))
    elif args[:2] == ["pr", "comment"]:
        log(kind="comment", body=Path(args[args.index("--body-file") + 1]).read_text(), usage=fid("show", os.environ["FIRST_LOOP_TASK"]).get("usage"))
        number = sum(json.loads(line)["kind"] == "comment" for line in (state / "calls.jsonl").read_text().splitlines())
        print("https://github.com/mbell-nzl/fid/pull/63#issuecomment-" + str(number))
    elif args[0] == "api" and any("/comments?" in a for a in args):
        print("[]")
    else:
        print("offline fixture", file=sys.stderr)
        sys.exit(1)
    sys.exit(0)

if args == ["--version"]:
    print("codex-cli 0.172.0")
    sys.exit(0)

assert Path(sys.argv[0]).name == "agent", "real agent invocation is forbidden"
# Bound omitted-step mutations that would otherwise claim the same work forever.
calls = state / "calls.jsonl"
if calls.exists() and sum(json.loads(line)["kind"] in ("build", "review") for line in calls.read_text().splitlines()) >= 6:
    print("stub agent session limit: loop repeated work without making progress", file=sys.stderr)
    sys.exit(42)
if os.getenv("FIRST_LOOP_JUDGE_CLAUDE") == "1" and os.environ["LOOP_ACTOR"].endswith("judge"):
    print(json.dumps({"type":"result","usage":{"input_tokens":10,"cache_read_input_tokens":2,"cache_creation_input_tokens":3,"output_tokens":5}}), flush=True)
else:
    print(json.dumps({"type":"turn.completed","usage":{"input_tokens":15747,"cached_input_tokens":0,"cache_write_input_tokens":0,"output_tokens":5,"reasoning_output_tokens":0}}), flush=True)
print("agent diagnostic on stderr",file=sys.stderr)
prompt = sys.stdin.read()
context = json.loads(Path(os.environ["LOOP_CONTEXT"]).read_text())
work = context["work"]
if work["kind"] == "judge":
    log(kind="judge", context=context, prompt=prompt, actor=os.environ["LOOP_ACTOR"])
    review={"reviewer":{"actor":os.environ["LOOP_ACTOR"],"model":os.environ["LOOP_MODEL"],"session_id":os.environ["LOOP_SESSION"]},"stream":"judge","profiles":["merge"],"verdict":"HOLD","reason":"judge sentinel: inspect the edge case","purpose":"Assess merge readiness","verification":"- `git diff` inspected","findings":[]}
    Path(os.environ["LOOP_REVIEW"]).write_text(json.dumps(review, indent=2))
elif work["kind"] == "review":
    expected = work["review"]["handoff"]["head"]
    head = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
    detached = subprocess.run(["git", "symbolic-ref", "-q", "HEAD"], capture_output=True).returncode != 0
    log(kind="review", prompt=prompt, actor=os.environ["LOOP_ACTOR"], head=head, expected_head=expected, detached=detached,
        stream=work["review"]["stream"], prior_streams=[r["stream"] for r in context["reviews"]["rounds"]])
    count = state / "reviews"
    first = not count.exists()
    count.touch()
    changes = scenario in ("changes", "answers", "leftovers") and first
    review = {"reviewer": {"actor": os.environ["LOOP_ACTOR"], "model": os.environ["LOOP_MODEL"],
                            "session_id": os.environ["LOOP_SESSION"]}, "stream": work["review"]["stream"],
              "profiles": work["review"]["required_profiles"], "verdict": "CHANGES" if changes else "APPROVE",
              "purpose": "Review first-loop change", "verification": "Inspected retry coverage", "findings": []}
    if changes:
        review["findings"] = [{"profile": "code", "severity": "major", "summary": "Missing retry case",
                               "location": None, "evidence": "Retry is untested", "fix": "Cover the retry"}]
        if scenario == "answers":
            review["findings"].append({"profile": "code", "severity": "minor", "summary": "Retry explanation",
                                       "location": None, "evidence": "Retry needs an example", "fix": "Document the retry"})
    else:
        review["dispositions"] = [{"finding_id": f["id"], "disposition": "resolved", "reason": "Retry regression passes"}
                                  for r in context["reviews"]["rounds"] for f in r["findings"] if f["open"]]
    Path(os.environ["LOOP_REVIEW"]).write_text(json.dumps(review))
else:
    merging = subprocess.run(["git", "rev-parse", "--verify", "MERGE_HEAD"], capture_output=True).returncode == 0
    log(kind="build", context=context, prompt=prompt, merging=merging)
    first = not (state / "built").exists()
    (state / "built").touch()
    if first and scenario == "waiting":
        Path("unfinished.txt").write_text("Kept until Mark answers.\n")
        fid("park", "--hold", os.environ["LOOP_HOLD"], "--actor", os.environ["LOOP_ACTOR"],
            "--waiting", "Which retries?", "--idempotency-key", "waiting")
        sys.exit(0)
    if first and scenario == "interrupt":
        sys.exit(42)
    if first and scenario == "concurrent":
        import time
        deadline = time.monotonic() + 30
        while not (state / "release-build").exists():
            if time.monotonic() > deadline: raise RuntimeError("concurrency journey never released builder")
            time.sleep(0.01)
    if first and scenario == "ctrl-c":
        import time
        time.sleep(30)
    Path("change_test.go").write_text("package example\n")
    Path("change.txt").write_text(os.environ["LOOP_SESSION"] + "\n")
    if first and scenario == "dirty":
        sys.exit(0)
    subprocess.run(["git", "add", "."], check=True)
    subprocess.run(["git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test",
                    "commit", "-qm", "test: stub implementation"], check=True)
    if work["kind"] == "rework" or context["reviews"]["rounds"]:
        commit = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
        answers = [{"finding_id": f["id"], **({"defer": "Document the retry example"} if f["severity"] == "minor" else
                    {"answer": "Covered the retry in `" + commit + "` with `change_test.go`."})}
                   for r in context["reviews"]["rounds"] for f in r["findings"]]
        Path(os.environ["LOOP_ANSWERS"]).write_text(json.dumps(answers))
    Path(os.environ["LOOP_REPORT"]).write_text("Stub completion report: " + work["kind"] + "\n\n## Rollback\nRevert this change.\n")
    if scenario == "leftovers":
        with Path(os.environ["LOOP_REPORT"]).open("a") as report:
            report.write("\n## Left over\n\n- Document retry limits\n  Explain `--timeout` in the guide.\n- Cover the other retry\n")
