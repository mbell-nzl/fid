"""The loop's online checks after fid grants permission for an exact head."""
import json
import os
import re
import subprocess
import uuid
from urllib.parse import urlsplit


def github_checks(cwd, head, required, run, repo):
    endpoint = f"repos/{repo}/commits/{head}"
    # The hand-off URL is on github.com; GH_HOST must not redirect CI or merging.
    pages = json.loads(run(cwd, "gh", "api", endpoint + "/check-runs?filter=all&per_page=100",
                           "--hostname", "github.com", "--paginate", "--slurp"))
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
    pages = json.loads(run(cwd, "gh", "api", endpoint + "/status?per_page=100",
                           "--hostname", "github.com", "--paginate", "--slurp"))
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
        pr = json.loads(run(cwd, "gh", "pr", "view", handoff["pr"], "--repo", repo, "--json", "headRefOid,baseRefName,isDraft,state,number"))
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
    except (RuntimeError, ValueError, KeyError, TypeError, OSError) as error:
        print(f"merge: {task}: left for Mark; GitHub/ledger merge verification: {error}", flush=True)


class DefaultUpdateUnavailable(RuntimeError):
    """The current PR observation cannot authorize an Assured update."""


def github_repository(url):
    if any(c.isspace() for c in url):
        return None
    if url.lower().startswith("git@github.com:"):
        url = "ssh://git@github.com/" + url[len("git@github.com:"):]
    parsed = urlsplit(url)
    path = parsed.path.removeprefix("/")
    if path.lower().endswith(".git"):
        path = path[:-4]
    if (parsed.scheme not in ("https", "ssh") or parsed.netloc.rsplit("@", 1)[-1].lower() != "github.com"
            or "?" in url or "#" in url or not re.fullmatch(r"[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?/[A-Za-z0-9_.-]+", path)
            or path.rsplit("/", 1)[-1] in (".", "..")):
        return None
    return path.lower()


class AssuredUpdate:
    def __init__(self, cwd, prior, rework, branch, repo, run, *, prepare=False):
        self.cwd, self.branch, self.repo, self.run = cwd, branch, repo, run
        self.default = rework["default_ref"].removeprefix("origin/")
        self.url = prior["pr"]
        local = run(cwd, "git", "rev-parse", "HEAD")
        # A successful push followed by an interrupted hand-off may leave the
        # open PR at this exact local commit. It must descend from the old head.
        allowed = [prior["head"]]
        if not prepare and local != prior["head"]:
            run(cwd, "git", "merge-base", "--is-ancestor", prior["head"], local)
            allowed.append(local)
        self.remote = self.confirm(allowed, prepare=prepare)
        self.already_published = self.remote != prior["head"]

    def verify_target(self):
        fetch = self.run(self.cwd, "git", "remote", "get-url", "origin")
        push = self.run(self.cwd, "git", "remote", "get-url", "--push", "--all", "origin")
        if github_repository(fetch) != self.repo.lower() or github_repository(push) != self.repo.lower():
            raise DefaultUpdateUnavailable("origin must have one push URL in the PR repository")
        if self.run(self.cwd, "git", "branch", "--show-current") != self.branch or self.branch == self.default:
            raise DefaultUpdateUnavailable("local task branch changed during the Assured update")
        default = self.run(self.cwd, "git", "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
        if default != "origin/" + self.default:
            raise DefaultUpdateUnavailable("origin default branch changed during the Assured update")

    def confirm(self, allowed, *, prepare=False):
        try:
            self.verify_target()
            fields = "number,url,state,mergedAt,mergeCommit,headRefOid,headRefName,baseRefName,baseRefOid,isCrossRepository,body,isDraft"
            env = {**os.environ, "GH_HOST": "github.com", "GH_PROMPT_DISABLED": "1", "GH_PAGER": "cat"}
            result = subprocess.run(["gh", "pr", "view", self.url.rsplit("/", 1)[-1], "--repo", self.repo, "--json", fields],
                                    cwd=self.cwd, env=env, capture_output=True, text=True, timeout=30, check=True)
            pr = json.loads(result.stdout)
            number = pr["number"]
            if (type(number) is not int or number <= 0
                    or self.url.lower() != f"https://github.com/{self.repo}/pull/{number}".lower()
                    or pr["url"].lower() != self.url.lower()
                    or pr["isCrossRepository"] is not False or pr["headRefName"] != self.branch
                    or pr["baseRefName"] != self.default or not re.fullmatch(r"[0-9a-f]{40}", pr["baseRefOid"])):
                raise DefaultUpdateUnavailable("PR source, repository or default branch differs from the Assured update")
            if pr["state"] not in ("OPEN", "CLOSED", "MERGED") or not re.fullmatch(r"[0-9a-f]{40}", pr["headRefOid"]):
                raise DefaultUpdateUnavailable("PR open state unavailable: invalid state or head")
            if (pr["state"] != "OPEN" or pr["mergedAt"] is not None or pr["mergeCommit"] is not None
                    or pr["headRefOid"] not in allowed):
                raise DefaultUpdateUnavailable(
                    f"PR {self.url} is {pr['state']} at {pr['headRefOid']}; need OPEN at the expected head. "
                    "Compare the PR head and kept worktree with the recorded hand-off before retrying")
            if type(pr["isDraft"]) is not bool:
                raise DefaultUpdateUnavailable("PR open state unavailable: invalid draft flag")
            self.verify_target()
            if not pr["isDraft"]:
                if not prepare:
                    raise DefaultUpdateUnavailable("Assured update PR must remain a draft")
                # The claim will read back the draft state, bound to the
                # original hand-off and its source branch.
                subprocess.run(["gh", "pr", "ready", str(number), "--repo", self.repo, "--undo"],
                               cwd=self.cwd, env=env, capture_output=True, text=True, timeout=30, check=True)
            return pr["headRefOid"]
        except DefaultUpdateUnavailable:
            raise
        except (RuntimeError, ValueError, KeyError, TypeError, AttributeError, OSError, subprocess.SubprocessError) as error:
            raise DefaultUpdateUnavailable(f"PR open state unavailable: {error}") from error

    def verify_head(self, head):
        if self.run(self.cwd, "git", "rev-parse", "HEAD") != head or self.run(self.cwd, "git", "status", "--porcelain"):
            raise DefaultUpdateUnavailable("local head or tree changed while publishing the Assured update")

    def verify_published(self, head):
        self.confirm([head])
        self.verify_head(head)

    def publish(self, head):
        remote = self.confirm([self.remote, head])
        self.verify_head(head)
        if remote != head:
            # An explicit refspec prevents a local rename or push.default
            # configuration from choosing another destination. No force push.
            self.run(self.cwd, "git", "push", "--no-follow-tags", "--recurse-submodules=no", "origin", f"{head}:refs/heads/{self.branch}")
        self.verify_published(head)
