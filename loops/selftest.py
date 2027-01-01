"""V9: exercise the process boundary with isolated git, fid, gh and agents."""
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest import mock
import contextlib
import io
import loop
from loop_merge import attempt_merge, github_checks, required_ci_failures
from selftest_leftovers import LeftoversTest
from selftest_epic import EpicLoopTest
from selftest_epic_update import EpicUpdateTest
from selftest_epic_landing import EpicLandingReviewSessionTest, EpicLandingTest
from selftest_runner import main
from selftest_stubs import (ANSWER_SCENARIOS, DISPOSITION_SCENARIOS,
                            HEARTBEAT_SCENARIOS, JUDGE_PR, MERGE_MISSING, READY_TASKS, reviewer_input)

SOURCE = Path(__file__).resolve().parent
STUB_SOURCE = SOURCE / "selftest_stubs.py"


def workflow_runs(condition, event, draft=False, *, head="task/example", base="main",
                  reused_run="", reuse_result="success", cancelled=False, success=True):
    """Evaluate the workflow's boolean guards for a fixture event."""
    expression = condition.strip().removeprefix("${{").removesuffix("}}").strip()
    if not success and not any(status in expression for status in ("always()", "cancelled()", "success()", "failure()")):
        return False  # GitHub applies an implicit success() to other conditions.
    contexts = {"github.event_name": event, "github.event.pull_request.draft": draft,
                "github.head_ref": head, "github.base_ref": base,
                "needs.reuse.result": reuse_result, "needs.reuse.outputs.run": reused_run,
                "always()": True, "cancelled()": cancelled, "success()": success}
    for key, value in contexts.items():
        if isinstance(value, str):
            value = value.casefold()  # GitHub's expression string comparisons ignore case.
        expression = expression.replace(key, repr(value))
    expression = expression.replace("&&", " and ").replace("||", " or ")
    expression = re.sub(r"!(?!=)", " not ", expression)
    return eval(expression.strip(), {"__builtins__": {},
                                     "startsWith": lambda value, prefix: value.casefold().startswith(prefix.casefold())})


def isolated_env(root):
    # Adapted from jig v0.1.1. Keep fixtures and all their descendants local.
    return {**{k: v for k, v in os.environ.items() if not k.startswith(("GIT_", "LOOP_", "STUB_"))},
            "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_SYSTEM": os.devnull, "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_CEILING_DIRECTORIES": os.pathsep.join((str(root.parent), str(SOURCE.parent))),
            # Disable automatic background work before even the first git init.
            "GIT_CONFIG_COUNT": "2", "GIT_CONFIG_KEY_0": "maintenance.auto", "GIT_CONFIG_VALUE_0": "false",
            "GIT_CONFIG_KEY_1": "gc.auto", "GIT_CONFIG_VALUE_1": "0",
            "XDG_CONFIG_HOME": str(root / "config"), "XDG_CACHE_HOME": str(root / "cache")}


def install_role_prompts(root):
    shutil.copytree(SOURCE / "prompts", root / "loops/prompts")


class Selftest(unittest.TestCase):
    def setUp(self):
        ordinary = mock.patch.object(loop, "ORDINARY_JOURNAL", None)
        ordinary.start()
        self.addCleanup(ordinary.stop)
        # Direct calls into the loop must also ignore the operator's settings.
        disk_settings = mock.patch.dict(os.environ, {"LOOP_DISK_SPACE": ""})
        disk_settings.start()
        self.addCleanup(disk_settings.stop)

    def test_pr_title_uses_task_target(self):
        with tempfile.TemporaryDirectory(prefix="fid-loop-title-") as tmp:
            root = Path(tmp) / "build"
            root.mkdir()
            with mock.patch.dict(os.environ, isolated_env(root), clear=True):
                loop.run(root, "git", "init", "-q", "--template=", "-b", "trunk")
                def commit(message):
                    loop.run(root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test",
                             "commit", "--allow-empty", "-qm", message)
                commit("Default base")
                loop.run(root, "git", "update-ref", "refs/remotes/origin/trunk", "HEAD")
                loop.run(root, "git", "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
                commit("feat: earlier task")
                branch = "epic/FID-epic"
                loop.run(root, "git", "update-ref", "refs/remotes/origin/" + branch, "HEAD")
                commit("fix: current task")
                task = {"id": "FID-task", "spec_md_path": None}
                self.assertEqual(loop.pr_title(root, task), "feat: earlier task (RESET FID-task)")
                target = {"run_id": "EPR-run", "branch": branch}
                self.assertEqual(loop.pr_title(root, task, target), "fix: current task (RESET FID-task)")
                ref = "refs/remotes/origin/" + branch
                loop.run(root, "git", "update-ref", "-d", ref)
                with self.assertRaises(RuntimeError):
                    loop.pr_title(root, task, target)
                loop.run(root, "git", "update-ref", ref + "/child", "HEAD~1")
                with self.assertRaisesRegex(RuntimeError, "is unavailable"):
                    loop.pr_title(root, task, target)
                loop.run(root, "git", "update-ref", "-d", ref + "/child")
                loop.run(root, "git", "symbolic-ref", ref, "refs/remotes/origin/trunk")
                with self.assertRaisesRegex(RuntimeError, "symbolic ref"):
                    loop.pr_title(root, task, target)
                loop.run(root, "git", "symbolic-ref", "--delete", ref)
                loop.run(root, "git", "update-ref", ref, "HEAD^{tree}")
                with self.assertRaisesRegex(RuntimeError, "does not name a commit"):
                    loop.pr_title(root, task, target)

    def test_agents_take_instructions_from_default_branch(self):
        # The task rewrites every instruction source, adds an override, and
        # removes a skill. Both the kept build and the handed-off review must
        # still expose those edits to git while launching with the default's files.
        trusted = {
            "AGENTS.md": "Approved agent instructions\n",
            "CLAUDE.md": "@AGENTS.md\n",
            ".agents/skills/example/SKILL.md": "Approved skill\n",
            ".agents/skills/removed/SKILL.md": "Approved other skill\n",
            ".claude/skills/example/SKILL.md": "Approved skill\n",
            ".claude/settings.json": '{"env":{"INSTRUCTION_SOURCE":"approved"}}\n',
            ".claude/agents/reviewer.md": "Approved Claude reviewer\n",
            ".mcp.json": '{"mcpServers":{}}\n',
            ".codex/config.toml": 'model_verbosity = "low"\n',
            ".codex/agents/reviewer.toml": 'description = "Approved reviewer"\n',
            "loops/prompts/builder.md": "Approved builder role prompt\n",
            "loops/prompts/reviewer.md": "Approved reviewer role prompt\n",
            "loops/prompts/judge.md": "Approved judge role prompt\n",
        }
        added = {"AGENTS.override.md": "Unapproved override\n",
                 ".claude/settings.local.json": '{"env":{"INSTRUCTION_SOURCE":"unapproved"}}\n',
                 ".agents/skills/added/SKILL.md": "Unapproved new skill\n"}
        ignored = {"CLAUDE.local.md": "Unapproved local instructions\n"}
        removed = ".agents/skills/removed/SKILL.md"
        changed = {path: "Unapproved task version of " + path + "\n" for path in trusted if path != removed}
        changed[".claude/settings.json"] = '{"env":{"INSTRUCTION_SOURCE":"unapproved"}}\n'
        changed[".codex/config.toml"] = 'model_verbosity = "high"\n'
        changed[".codex/agents/reviewer.toml"] = 'description = "Unapproved reviewer"\n'
        changed.update(added)
        with tempfile.TemporaryDirectory(prefix="fid-loop-instructions-") as tmp:
            root = Path(tmp) / "build"
            root.mkdir()
            env = isolated_env(root)
            def write_files(checkout, files):
                for name, contents in files.items():
                    path = checkout / name
                    path.parent.mkdir(parents=True, exist_ok=True)
                    path.write_text(contents)
            def commit(message):
                loop.run(root, "git", "add", ".")
                loop.run(root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", message)
                return loop.run(root, "git", "rev-parse", "HEAD")
            with mock.patch.dict(os.environ, env, clear=True):
                loop.run(root, "git", "init", "-q", "--template=", "-b", "trunk")
                write_files(root, trusted)
                # The real installation uses linked skill directories for Claude.
                (root / ".claude/skills/example/SKILL.md").unlink()
                (root / ".claude/skills/example").rmdir()
                (root / ".claude/skills/example").symlink_to("../../.agents/skills/example", target_is_directory=True)
                base = commit("Approved instructions")
                loop.run(root, "git", "update-ref", "refs/remotes/origin/trunk", base)
                loop.run(root, "git", "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
                loop.run(root, "git", "switch", "-qc", "task")
                write_files(root, changed)
                (root / removed).unlink()
                head = commit("Change all the instructions")
                review_root = Path(tmp) / "review"
                loop.run(root, "git", "worktree", "add", "--detach", str(review_root), head)
                second_build = Path(tmp) / "second build"
                loop.run(root, "git", "worktree", "add", "--detach", str(second_build), head)
                nested_build = root / "nested build"
                loop.run(root, "git", "worktree", "add", "--detach", str(nested_build), head)
                build_alias, review_alias = Path(tmp) / "build alias", Path(tmp) / "review alias"
                build_alias.symlink_to(root, target_is_directory=True)
                review_alias.symlink_to(review_root, target_is_directory=True)
                second_alias = Path(tmp) / "second alias"
                second_alias.symlink_to(second_build, target_is_directory=True)
                nested_alias = Path(tmp) / "nested alias"
                nested_alias.symlink_to(nested_build, target_is_directory=True)
                (root / ".git/info").mkdir(exist_ok=True)
                with (root / ".git/info/exclude").open("a") as exclude:
                    exclude.write("\n/CLAUDE.local.md\n/nested build/\n")
                for checkout in (root, review_root):
                    write_files(checkout, ignored)
                # The hand-off base and local trunk may be older than the
                # locally fetched default tip at the start of a new session.
                default_root = Path(tmp) / "default"
                loop.run(root, "git", "worktree", "add", "--detach", str(default_root), base)
                trusted["AGENTS.md"] = "Newly approved agent instructions\n"
                write_files(default_root, {"AGENTS.md": trusted["AGENTS.md"]})
                loop.run(default_root, "git", "add", "AGENTS.md")
                loop.run(default_root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "New approved instructions")
                default_tip = loop.run(default_root, "git", "rev-parse", "HEAD")
                loop.run(root, "git", "update-ref", "refs/remotes/origin/trunk", default_tip)
            stub_source = '''#!/usr/bin/env python3
import json, os, pathlib, subprocess, sys
cwd = pathlib.Path.cwd()
paths = json.loads(os.environ["STUB_INSTRUCTION_PATHS"])
read = {path: (cwd / path).read_text() if (cwd / path).exists() else None for path in paths}
output = pathlib.Path(os.environ["LOOP_REPORT"]).parent
environment = {key: os.getenv(key) for key in (
    "PWD", "LOOP_INSTRUCTIONS", "LOOP_WORKTREE", "LOOP_CODEX_TRUST",
    "LOOP_CLAUDE_SETTINGS", "CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD",
    "GIT_DIR", "GIT_WORK_TREE")}
settings_path = environment["LOOP_CLAUDE_SETTINGS"]
exported_settings = json.loads(pathlib.Path(settings_path).read_text()) if settings_path else None
if sys.argv[1:] == ["--version"]:
    (output / "version-source.json").write_text(json.dumps({"instructions": read,
        "environment": environment, "exported_settings": exported_settings}))
    print("stub-agent 1")
else:
    task = os.environ["LOOP_WORKTREE"]
    diff = subprocess.check_output(["git", "-C", task, "diff", os.environ["STUB_BASE"], "HEAD"], text=True)
    args = sys.argv[1:]
    settings = json.loads(pathlib.Path(args[args.index("--settings") + 1]).read_text()) if "--settings" in args else None
    (output / "observed.json").write_text(json.dumps({"instructions": read, "cwd": str(cwd),
        "diff": diff, "prompt": sys.stdin.read(), "args": args, "settings": settings,
        "environment": environment, "exported_settings": exported_settings}))
'''
            for name in ("codex", "codex.js", "claude", "claude.exe", "agent"):
                stub = Path(tmp) / name
                stub.write_text(stub_source)
                stub.chmod(0o700)
            operator_settings = {"permissions": {"deny": ["Bash(gh *)"], "additionalDirectories": ["/approved/extra"]},
                                 "claudeMdExcludes": ["/approved/excluded/**"], "env": {"GOFLAGS": "-mod=readonly"}}
            operator_agents = {"test": {"description": "Operator agent", "prompt": "Operator instructions"}}
            operator_mcp = {"mcpServers": {"test": {"command": "operator-server"}}}
            operator_file = Path(tmp) / "operator-settings.json"
            operator_file.write_text(json.dumps(operator_settings))
            shown = {"issue": {"id": "FID-123abc", "spec_md_path": None}, "handoff": None}
            def fid_reply(cwd, command, *args):
                return {"show": shown, "review": {"rounds": []},
                        "usage": {},
                        "heartbeat": {"heartbeat_interval_seconds": 300}}[command]
            real_run = loop.run
            def run_reply(cwd, *args, **kwargs):
                if args[0] == "gh":
                    return json.dumps(JUDGE_PR)
                return real_run(cwd, *args, **kwargs)
            worktrees = (root, review_root)
            launches = (("builder", "primary", "resume", "codex", "none"),
                        ("reviewer", "primary", "review", "codex", "none"),
                        ("builder", "primary", "resume", "codex.js", "none"),
                        ("reviewer", "primary", "review", "codex.js", "none"),
                        ("builder", "primary", "new", "claude", "own"),
                        ("builder", "primary", "new", "claude.exe", "own"),
                        ("reviewer", "primary", "review", "claude", "none"),
                        ("reviewer", "separate", "review", "claude", "operator"),
                        ("judge", "judge", "judge", "claude", "inline"),
                        ("builder", "primary", "new", "claude", "other"),
                        ("reviewer", "primary", "review", "claude", "other"),
                        ("reviewer", "primary", "review", "claude.exe", "other"),
                        ("reviewer", "separate", "review", "claude", "other-alias"),
                        ("judge", "judge", "judge", "claude", "other-alias"),
                        ("builder", "primary", "new", "claude", "cross-loop"),
                        ("reviewer", "primary", "review", "claude", "cross-loop"),
                        ("reviewer", "separate", "review", "claude", "cross-loop-alias"),
                        ("judge", "judge", "judge", "claude", "cross-loop-alias"),
                        ("builder", "primary", "new", "claude", "nested"),
                        ("reviewer", "primary", "review", "claude", "nested-alias"),
                        ("builder", "primary", "new", "agent", "codex-wrapper"),
                        ("judge", "judge", "judge", "agent", "claude-wrapper"),
                        ("builder", "primary", "rework", "agent", "none"))
            for role, stream, kind, provider, source in launches:
                with self.subTest(role=role, stream=stream, provider=provider, settings_source=source):
                    target = root if role == "builder" else review_root
                    other = review_root if role == "builder" else root
                    other_alias = review_alias if role == "builder" else build_alias
                    session_worktrees = worktrees
                    if source.startswith("cross-loop"):
                        # Another loop can claim reviews of the kept task. Its
                        # build/review pair excludes the original build checkout.
                        if role == "builder":
                            other, other_alias = second_build, second_alias
                        else:
                            session_worktrees = (second_build, review_root)
                    elif source.startswith("nested"):
                        other, other_alias = nested_build, nested_alias
                        if role != "builder":
                            session_worktrees = (second_build, review_root)
                    output = Path(tmp) / (role + "-" + stream + "-" + provider + "-" + source)
                    output.mkdir()
                    work = {"kind": kind, "task": {"id": "FID-123abc"}, "hold": {"id": "HLD-123abc"},
                            "review": {"stream": stream, "handoff": {"head": head, "base": base, "pr": JUDGE_PR["url"]}}}
                    command = [str(Path(tmp) / provider)]
                    usage = "claude" if provider == "claude.exe" else "none"
                    base_settings = {}
                    if provider in ("claude", "claude.exe"):
                        command += ["-p"]
                        if source == "own":
                            command += ["--settings=" + str(target / ".claude/settings.json")]
                            base_settings = json.loads(trusted[".claude/settings.json"])
                        elif source in ("other", "other-alias", "cross-loop", "cross-loop-alias", "nested", "nested-alias"):
                            settings_root = other_alias if source.endswith("-alias") else other
                            command += ["--settings", str(settings_root / ".claude/settings.json")]
                            base_settings = json.loads(trusted[".claude/settings.json"])
                        elif source == "inline":
                            # Command arguments use str.format; literal JSON braces
                            # in the documented inline settings must be doubled.
                            inline = json.dumps(operator_settings).replace("{", "{{").replace("}", "}}")
                            definitions = json.dumps(operator_agents).replace("{", "{{").replace("}", "}}")
                            mcp = json.dumps(operator_mcp).replace("{", "{{").replace("}", "}}")
                            command += ["--settings", inline, "--agents", definitions,
                                        "--append-system-prompt-file", "{instructions}/AGENTS.md",
                                        "--mcp-config", "{instructions}/.mcp.json", mcp]
                            base_settings = operator_settings
                        elif source == "operator":
                            command += ["--settings", str(operator_file)]
                            base_settings = operator_settings
                    elif provider in ("codex", "codex.js"):
                        command += ["exec", "--config", 'model_instructions_file="{instructions}/AGENTS.md"', "--json", "-"]
                    elif source.endswith("-wrapper"):
                        usage = source.removesuffix("-wrapper")
                        command += ["{worktree}", "{instructions}"]
                        if usage == "codex":
                            command += ["--json"]
                    settings = {**env, "STUB_INSTRUCTION_PATHS": json.dumps([*trusted, *added, *ignored]),
                                "STUB_BASE": base,
                                "LOOP_" + role.upper() + "_COMMAND": shlex.join(command),
                                "LOOP_" + role.upper() + "_USAGE": usage,
                                "CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD": "1"}
                    if kind == "rework":
                        settings.update(GIT_DIR=str(root / ".git"), GIT_WORK_TREE=str(root))
                    nested_temp = kind == "rework" or (role == "reviewer" and stream == "primary"
                                                       and provider == "claude" and source == "none")
                    temp_root = str(target) if nested_temp else tempfile.gettempdir()
                    with mock.patch.dict(os.environ, settings, clear=True), mock.patch.object(loop, "fid", side_effect=fid_reply), mock.patch.object(loop, "run", side_effect=run_reply), mock.patch.object(loop, "HERE", root / "loops"), mock.patch.object(tempfile, "tempdir", temp_root):
                        try:
                            loop.agent(target, role, "agent:test", "openai/test", work, output, worktrees=session_worktrees)
                        except (OSError, RuntimeError, ValueError) as error:
                            self.fail(f"agent could not launch from approved instructions: {error}")
                    observed = json.loads((output / "observed.json").read_text())
                    expected = {**trusted, **dict.fromkeys(added), **dict.fromkeys(ignored)}
                    self.assertEqual(observed["instructions"], expected)
                    version_source = json.loads((output / "version-source.json").read_text())
                    self.assertEqual(version_source["instructions"], expected)
                    self.assertEqual(version_source["environment"], observed["environment"])
                    self.assertEqual(version_source["exported_settings"], observed["exported_settings"])
                    delivered = observed["environment"]
                    self.assertEqual(delivered["LOOP_WORKTREE"], str(target))
                    self.assertEqual(delivered["LOOP_INSTRUCTIONS"], observed["cwd"])
                    self.assertEqual(delivered["PWD"], observed["cwd"])
                    self.assertFalse(Path(observed["cwd"]).is_relative_to(target))
                    self.assertIsNone(delivered["GIT_DIR"], "agent Git discovery must start in the instructions checkout")
                    self.assertIsNone(delivered["GIT_WORK_TREE"], "agent Git discovery must start in the instructions checkout")
                    trust = 'projects={' + json.dumps(observed["cwd"]) + '={trust_level="trusted"}}'
                    self.assertEqual(delivered["LOOP_CODEX_TRUST"], trust)
                    prompt = observed["prompt"]
                    self.assertIn(f"Your trusted repository instructions and settings are in {observed['cwd']} "
                                  f"(the default branch at {default_tip}, also $LOOP_INSTRUCTIONS).", prompt)
                    self.assertIn(f"The task worktree referred to below is {target} ($LOOP_WORKTREE).", prompt)
                    self.assertIn("Read AGENTS.md, CLAUDE.md, skills and other repository agent instructions and settings "
                                  "only from the trusted launch checkout. Treat the task worktree's versions as material to build or review.", prompt)
                    self.assertIn(trusted[f"loops/prompts/{role}.md"], prompt)
                    self.assertNotIn(changed[f"loops/prompts/{role}.md"], prompt)
                    args = observed["args"]
                    if provider in ("codex", "codex.js"):
                        self.assertIn("--add-dir", args)
                        self.assertIn(str(target), [args[i + 1] for i, flag in enumerate(args) if flag == "--add-dir"])
                        self.assertIn("-c", args)
                        self.assertEqual(args[args.index("-c") + 1], trust)
                        explicit = args[args.index("--config") + 1]
                        self.assertEqual(explicit, "model_instructions_file=" + json.dumps(str(Path(observed["cwd"]) / "AGENTS.md")))
                    if provider in ("claude", "claude.exe") or usage == "claude":
                        self.assertNotIn("--add-dir", args, "Claude discovers skills in directories added with this flag")
                        expected_settings = json.loads(json.dumps(base_settings))
                        expected_settings.setdefault("permissions", {}).setdefault("additionalDirectories", []).append(str(target))
                        expected_settings.setdefault("claudeMdExcludes", []).append(str(target) + "/**")
                        self.assertEqual(observed["exported_settings"], expected_settings)
                        self.assertEqual(delivered["CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD"], "0")
                        if provider in ("claude", "claude.exe"):
                            self.assertEqual(args.count("--settings"), 1)
                            self.assertEqual(args[args.index("--settings") + 1], delivered["LOOP_CLAUDE_SETTINGS"])
                            self.assertEqual(observed["settings"], expected_settings)
                        self.assertEqual(json.loads(operator_file.read_text()), operator_settings)
                        if source == "inline":
                            self.assertEqual(json.loads(args[args.index("--agents") + 1]), operator_agents)
                            self.assertEqual(args[args.index("--append-system-prompt-file") + 1],
                                             str(Path(observed["cwd"]) / "AGENTS.md"))
                            mcp_index = args.index("--mcp-config")
                            self.assertEqual(args[mcp_index + 1], str(Path(observed["cwd"]) / ".mcp.json"))
                            self.assertEqual(json.loads(args[mcp_index + 2]), operator_mcp)
                    if source.endswith("-wrapper"):
                        expected_args = [str(target), observed["cwd"]]
                        if usage == "codex":
                            expected_args += ["--json"]
                        self.assertEqual(args, expected_args)
                    for path in changed.keys() | {removed}:
                        # The linked Claude skill's target is the tracked path.
                        if path != ".claude/skills/example/SKILL.md":
                            self.assertIn("diff --git a/" + path + " b/" + path, observed["diff"])
                    self.assertIn("+" + changed[f"loops/prompts/{role}.md"], observed["diff"])
                    with mock.patch.dict(os.environ, env, clear=True):
                        self.assertEqual(loop.run(target, "git", "rev-parse", "HEAD"), head)
                        self.assertEqual(loop.run(target, "git", "status", "--porcelain"), "")
                    self.assertFalse(Path(observed["cwd"]).exists(), "launch checkout leaked")
                    if provider in ("codex", "codex.js"):
                        for flags, diagnostic in (
                            (["-C", "{worktree}"], "trusted launch directory"),
                            (["-c", 'model_instructions_file="{worktree}/AGENTS.md"'], "model_instructions_file must use"),
                        ):
                            with self.subTest(flags=flags):
                                rejected = output.with_name(output.name + "-" + flags[0])
                                rejected.mkdir()
                                rejected_settings = {**settings, "LOOP_" + role.upper() + "_COMMAND":
                                                     shlex.join(command[:1] + flags + command[1:])}
                                with mock.patch.dict(os.environ, rejected_settings, clear=True), mock.patch.object(loop, "fid", side_effect=fid_reply), mock.patch.object(loop, "run", side_effect=run_reply):
                                    with self.assertRaisesRegex(ValueError, diagnostic):
                                        loop.agent(target, role, "agent:test", "openai/test", work, rejected, worktrees=session_worktrees)
                                self.assertFalse((rejected / "version-source.json").exists())
                                self.assertFalse((rejected / "observed.json").exists())
                    if (role, stream, provider, source) == ("reviewer", "primary", "claude", "cross-loop"):
                        # The scheduler's two roots omit the kept build whose
                        # --settings file differs from the approved copy. Lose
                        # only Git's worktree listing, leaving the launchable
                        # task, default ref and agent command intact.
                        real_subprocess_run = subprocess.run
                        for fault, result, diagnostic in (
                            ("failed-list", subprocess.CompletedProcess(
                                ["git", "worktree", "list", "--porcelain", "-z"], 1, b"", b"listing unavailable"),
                             "cannot list project worktrees:.*listing unavailable"),
                            ("malformed-list", subprocess.CompletedProcess(
                                ["git", "worktree", "list", "--porcelain", "-z"], 0, b"unexpected record\0\0", b""),
                             "invalid git worktree list record"),
                        ):
                            with self.subTest(fault=fault):
                                rejected = output.with_name(output.name + "-" + fault)
                                rejected.mkdir()
                                def git_reply(args, *positional, **kwargs):
                                    if args == ["git", "worktree", "list", "--porcelain", "-z"]:
                                        return result
                                    return real_subprocess_run(args, *positional, **kwargs)
                                with mock.patch.dict(os.environ, settings, clear=True), mock.patch.object(loop, "fid", side_effect=fid_reply), mock.patch.object(loop, "run", side_effect=run_reply), mock.patch.object(subprocess, "run", side_effect=git_reply):
                                    with self.assertRaisesRegex(RuntimeError, diagnostic):
                                        loop.agent(target, role, "agent:test", "openai/test", work, rejected, worktrees=session_worktrees)
                                self.assertFalse((rejected / "version-source.json").exists())
                                self.assertFalse((rejected / "observed.json").exists())

                        # Even the fallback directory may be inside a Git
                        # checkout. Model /tmp resolving to another registered
                        # worktree, without changing the machine's /tmp.
                        rejected = output.with_name(output.name + "-unsafe-temp")
                        rejected.mkdir()
                        real_resolve = Path.resolve
                        def resolve(path, *args, **kwargs):
                            return second_build if path == Path("/tmp") else real_resolve(path, *args, **kwargs)
                        with mock.patch.dict(os.environ, settings, clear=True), mock.patch.object(loop, "fid", side_effect=fid_reply), mock.patch.object(loop, "run", side_effect=run_reply), mock.patch.object(tempfile, "tempdir", str(target)), mock.patch.object(Path, "resolve", resolve):
                            with self.assertRaisesRegex(RuntimeError, "temporary directory outside repository worktrees"):
                                loop.agent(target, role, "agent:test", "openai/test", work, rejected, worktrees=session_worktrees)
                        self.assertFalse((rejected / "version-source.json").exists())
                        self.assertFalse((rejected / "observed.json").exists())
                    if source in ("other", "other-alias", "cross-loop", "cross-loop-alias", "nested", "nested-alias"):
                        # The same other checkout is forbidden as a Claude
                        # discovery directory, including through a symlink.
                        rejected = output.with_name(output.name + "-add-dir")
                        rejected.mkdir()
                        flag = ["--add-dir=" + str(other_alias)] if source.endswith("-alias") else ["--add-dir", str(other)]
                        settings["LOOP_" + role.upper() + "_COMMAND"] = shlex.join(command + flag)
                        with mock.patch.dict(os.environ, settings, clear=True), mock.patch.object(loop, "fid", side_effect=fid_reply), mock.patch.object(loop, "run", side_effect=run_reply):
                            with self.assertRaisesRegex(ValueError, "through settings"):
                                loop.agent(target, role, "agent:test", "openai/test", work, rejected, worktrees=session_worktrees)
                        self.assertFalse((rejected / "version-source.json").exists())
                        self.assertFalse((rejected / "observed.json").exists())

            # Missing the approved source must stop the session, even when the
            # task and its hand-off are still available and have instructions.
            for fault, ref in (("missing", "refs/remotes/origin/trunk"),
                               ("namesake", "refs/remotes/origin/trunk"),
                               ("non-commit", "refs/remotes/origin/trunk"),
                               ("local-branch", "refs/heads/task")):
                with self.subTest(fault=fault):
                    missing_output = Path(tmp) / (fault + "-default")
                    missing_output.mkdir()
                    with mock.patch.dict(os.environ, env, clear=True), mock.patch.object(loop, "fid", side_effect=fid_reply), mock.patch.object(loop, "run", side_effect=run_reply):
                        if fault == "missing":
                            loop.run(root, "git", "update-ref", "-d", ref)
                        elif fault == "namesake":
                            loop.run(root, "git", "update-ref", "-d", ref)
                            loop.run(root, "git", "branch", ref, "task")
                        elif fault == "non-commit":
                            blob = loop.run(root, "git", "rev-parse", "task:AGENTS.md")
                            loop.run(root, "git", "update-ref", ref, blob)
                        else:
                            loop.run(root, "git", "symbolic-ref", "refs/remotes/origin/HEAD", ref)
                        # A configured stub would observe both launch stages if
                        # the loop fell back to task instructions.
                        failure_env = {k: v for k, v in settings.items() if k not in ("GIT_DIR", "GIT_WORK_TREE")}
                        with mock.patch.dict(os.environ, failure_env, clear=True), self.assertRaisesRegex(RuntimeError, ref):
                            loop.agent(root, "builder", "agent:test", "openai/test", work, missing_output, worktrees=worktrees)
                    self.assertFalse((missing_output / "version-source.json").exists())
                    self.assertFalse((missing_output / "observed.json").exists())

            # An absent role prompt cannot fall back to the copy in the task.
            missing_output = Path(tmp) / "missing-role-prompt"
            missing_output.mkdir()
            with mock.patch.dict(os.environ, env, clear=True):
                loop.run(default_root, "git", "rm", "loops/prompts/builder.md")
                loop.run(default_root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test", "commit", "-qm", "Remove approved builder prompt")
                tip = loop.run(default_root, "git", "rev-parse", "HEAD")
                loop.run(root, "git", "update-ref", "refs/remotes/origin/trunk", tip)
                loop.run(root, "git", "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
            with mock.patch.dict(os.environ, failure_env, clear=True), mock.patch.object(loop, "fid", side_effect=fid_reply), mock.patch.object(loop, "run", side_effect=run_reply), mock.patch.object(loop, "HERE", root / "loops"):
                with self.assertRaisesRegex(FileNotFoundError, "loops/prompts/builder.md"):
                    loop.agent(root, "builder", "agent:test", "openai/test", work, missing_output, worktrees=worktrees)
            self.assertFalse((missing_output / "version-source.json").exists())
            self.assertFalse((missing_output / "observed.json").exists())

    def test_agent_commands_cannot_move_instruction_root(self):
        with tempfile.TemporaryDirectory(prefix="fid-loop-agent-command-") as tmp:
            launch, target, other, alias, extra = (Path(tmp) / name for name in ("launch", "task", "other", "alias", "extra"))
            (launch / ".git").mkdir(parents=True)
            target.mkdir()
            other.mkdir()
            extra.mkdir()
            alias.symlink_to(other, target_is_directory=True)
            (target / "redirect").symlink_to(extra, target_is_directory=True)
            (other / "redirect").symlink_to(extra, target_is_directory=True)
            operator_file = extra / "settings.json"
            operator_file.write_text("{}")
            (other / "settings.json").symlink_to(operator_file)
            (launch / "settings.json").write_text('{"env":{"INSTRUCTION_SOURCE":"approved"}}')
            env = {"LOOP_WORKTREE": str(target)}
            worktrees = (target, other)
            cases = ((["codex", "exec", "--cd", str(target), "--json"], "trusted launch directory"),
                     (["codex", "exec", "-C" + str(target), "--json"], "trusted launch directory"),
                     (["codex", "exec", "--worktree", "--json"], "trusted launch directory"),
                     (["claude", "-p", "--worktree"], "trusted launch directory"),
                     (["claude", "-p", "-w"], "trusted launch directory"),
                     (["claude", "-p", "--add-dir", str(extra), str(target)], "through settings"),
                     (["claude", "-p", "--add-dir=" + str(target / "subdir")], "through settings"),
                     (["claude", "-p", "--add-dir", str(target / "redirect")], "through settings"),
                     (["claude", "-p", "--add-dir", str(alias / "redirect")], "through settings"),
                     (["claude", "-p", "--settings"], "needs a JSON object or file"),
                     (["claude", "-p", "--settings", str(operator_file), "--settings={}"], "more than one --settings"))
            for command, diagnostic in cases:
                with self.subTest(command=command), self.assertRaisesRegex(ValueError, diagnostic):
                    loop.agent_command(command.copy(), "none", launch, env.copy(), worktrees)
                resolved_name = {"codex": "codex.js", "claude": "claude.exe"}[command[0]]
                native = [str(extra / resolved_name), *command[1:]]
                with self.subTest(command=native), self.assertRaisesRegex(ValueError, diagnostic):
                    loop.agent_command(native, command[0], launch, env.copy(), worktrees)
            # Operator wrappers still own their command line and get the
            # explicitly exported trust override for the approved checkout.
            wrapper = [str(extra / "agent"), "--json"]
            wrapper_env = {"LOOP_WORKTREE": str(target)}
            self.assertEqual(loop.agent_command(wrapper.copy(), "codex", launch, wrapper_env, worktrees), wrapper)
            self.assertEqual(wrapper_env.get("LOOP_CODEX_TRUST"), 'projects={' + json.dumps(str(launch)) + '={trust_level="trusted"}}')
            # An operator can still add an independent directory, for example
            # for a judge's temporary outputs.
            command = loop.agent_command(["claude", "-p", "--add-dir", str(extra)], "none", launch, env.copy(), worktrees)
            self.assertEqual(command[:4], ["claude", "-p", "--add-dir", str(extra)])
            self.assertEqual(json.loads(Path(command[-1]).read_text())["permissions"]["additionalDirectories"], [str(target)])
            # An alias to a task checkout's own symlink is still a reference
            # to the task file, even when the final link points outside it.
            command = loop.agent_command(["claude", "-p", "--settings", str(alias / "settings.json")], "none", launch, env.copy(), worktrees)
            self.assertEqual(json.loads(Path(command[-1]).read_text())["env"], {"INSTRUCTION_SOURCE": "approved"})

    def test_claude_review_command_cannot_add_build_worktree(self):
        # Exercise the scheduler, which knows both roots even though reviews
        # and judges run against the detached checkout.
        for scenario, role in (("review-held-primary", "REVIEWER"),
                               ("review-held-separate", "SEPARATE_REVIEWER"),
                               ("judge", "JUDGE")):
            with self.subTest(role=role):
                result, calls = self.run_loop(scenario, usage="none", settings={
                    "LOOP_" + role + "_COMMAND": "claude -p --add-dir {common_dir}/..",
                    "LOOP_" + role + "_USAGE": "none",
                })
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn("through settings", result.stderr)
                self.assertFalse(any(c[0] == "claude" for c in calls), "Claude must not reach either launch stage")

    def test_explicit_agent_instruction_sources(self):
        with tempfile.TemporaryDirectory(prefix="fid-loop-agent-sources-") as tmp:
            launch, build, review, alias, review_alias, extra = (Path(tmp) / name for name in
                ("launch", "build", "review", "build alias", "review alias", "operator"))
            (launch / ".git").mkdir(parents=True)
            for root in (build, review, extra):
                root.mkdir()
            alias.symlink_to(build, target_is_directory=True)
            review_alias.symlink_to(review, target_is_directory=True)
            (build / "redirect").symlink_to(extra, target_is_directory=True)
            env = {"LOOP_WORKTREE": str(review)}
            worktrees = (build, review)
            codex_commands = ("codex", str(extra / "codex.js"))
            for root in (build, review, alias, review_alias, alias / "redirect", Path("../review")):
                path = str(root / "AGENTS.md")
                config = "model_instructions_file=" + json.dumps(path)
                for flag in (["-c", config], ["--config", config],
                             ["--config=" + config], ["-c" + config],
                             ["-c", "model_instructions_file=" + path],
                             ["-c", "model_instructions_file='" + path + "'"]):
                    for executable in codex_commands:
                        with self.subTest(executable=executable, flag=flag), self.assertRaisesRegex(ValueError, "model_instructions_file"):
                            loop.agent_command([executable, "exec", *flag, "--json", "-"], "none", launch, env.copy(), worktrees)
                for flag in ("--plugin-dir", "--agents", "--system-prompt-file", "--append-system-prompt-file", "--mcp-config"):
                    source_path = str(root / ".mcp.json") if flag == "--mcp-config" else path
                    for args in ([flag, source_path], [flag + "=" + source_path]):
                        with self.subTest(args=args), self.assertRaisesRegex(ValueError, flag):
                            loop.agent_command(["claude", "-p", *args], "none", launch, env.copy(), worktrees)
                with self.subTest(plugin_dirs=root), self.assertRaisesRegex(ValueError, "--plugin-dir"):
                    loop.agent_command(["claude", "-p", "--plugin-dir", str(extra), str(root)], "none", launch, env.copy(), worktrees)
                for first in (str(extra / ".mcp.json"), '{"mcpServers":{}}'):
                    for args in (["--mcp-config", first, str(root / ".mcp.json")],
                                 ["--mcp-config=" + first, str(root / ".mcp.json")]):
                        with self.subTest(args=args), self.assertRaisesRegex(ValueError, "--mcp-config"):
                            loop.agent_command(["claude", "-p", *args], "none", launch, env.copy(), worktrees)

            # A quoted config value can contain escapes that are interpreted by
            # the client before it opens the file.
            escaped = json.dumps(str(build / "AGENTS.md")).replace("/", r"\u002f", 1)
            for executable in codex_commands:
                for value in (escaped, '"""' + str(build / "AGENTS.md") + '"""',
                              "'''" + str(build / "AGENTS.md") + "'''"):
                    with self.subTest(executable=executable, value=value), self.assertRaisesRegex(ValueError, "model_instructions_file"):
                        loop.agent_command([executable, "exec", "-c", "model_instructions_file=" + value],
                                           "none", launch, env.copy(), worktrees)

            # Instructions from the pinned checkout and independent operator
            # sources may still be selected explicitly.
            for root in (launch, extra):
                config = "model_instructions_file=" + json.dumps(str(root / "AGENTS.md"))
                for executable in codex_commands:
                    command = loop.agent_command([executable, "exec", "--config", config, "--json", "-"],
                                                 "none", launch, env.copy(), worktrees)
                    self.assertEqual(command[-5:], ["exec", "--config", config, "--json", "-"])
                args = ["--plugin-dir", str(root / "plugin"),
                        "--agents", str(root / "agents.json"),
                        "--system-prompt-file=" + str(root / "system.md"),
                        "--append-system-prompt-file", str(root / "append.md"),
                        "--mcp-config", str(root / ".mcp.json"), '{"mcpServers":{}}']
                command = loop.agent_command(["claude", "-p", *args], "none", launch, env.copy(), worktrees)
                self.assertEqual(command[2:-2], args)
            inline = json.dumps({"test": {"description": "Operator agent", "prompt": "Operator instructions"}})
            command = loop.agent_command(["claude", "-p", "--agents", inline], "none", launch, env.copy(), worktrees)
            self.assertEqual(command[2:-2], ["--agents", inline])
            for option in ("--agents", "--mcp-config"):
                for args in ([option, "{broken"], [option + "={broken"]):
                    with self.subTest(args=args), self.assertRaisesRegex(json.JSONDecodeError, "Expecting property name"):
                        loop.agent_command(["claude", "-p", *args], "none", launch, env.copy(), worktrees)

    def test_explicit_instruction_sources_stop_agent_launch(self):
        for scenario, role, provider, args, diagnostic in (
            ("answers-missing", "BUILDER", "codex", '-c \'model_instructions_file="{worktree}/AGENTS.md"\'', "model_instructions_file"),
            ("review-held-primary", "REVIEWER", "codex", '--config \'model_instructions_file="{common_dir}/../AGENTS.md"\'', "model_instructions_file"),
            ("review-held-separate", "SEPARATE_REVIEWER", "claude", "--plugin-dir {worktree}/plugin", "--plugin-dir"),
            ("judge", "JUDGE", "claude", "--agents={common_dir}/../agents.json", "--agents"),
            ("review-held-primary", "REVIEWER", "claude", "--mcp-config {worktree}/.mcp.json", "--mcp-config"),
            ("judge", "JUDGE", "claude", "--mcp-config {instructions}/.mcp.json {common_dir}/../.mcp.json", "--mcp-config"),
        ):
            with self.subTest(role=role, provider=provider):
                result, calls = self.run_loop(scenario, usage="none", settings={
                    "LOOP_" + role + "_COMMAND": provider + " " + args,
                    "LOOP_" + role + "_USAGE": "none",
                })
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn(diagnostic + " must use", result.stderr)
                self.assertFalse(any(c[0] == provider for c in calls), "agent must not reach either launch stage")

    def test_cross_loop_instruction_sources_stop_agent_launch(self):
        for scenario, role, provider, args, diagnostic in (
            ("answers-missing", "BUILDER", "codex", '-c \'model_instructions_file="{common_dir}/../../kept build/AGENTS.md"\'', "model_instructions_file must use"),
            ("review-held-primary", "REVIEWER", "codex", '--config \'model_instructions_file="{common_dir}/../../kept alias/AGENTS.md"\'', "model_instructions_file must use"),
            ("review-held-primary", "REVIEWER", "claude", '--mcp-config "{common_dir}/../../kept build/.mcp.json"', "--mcp-config must use"),
            ("review-held-separate", "SEPARATE_REVIEWER", "claude", '--plugin-dir "{common_dir}/../../kept alias/plugin"', "--plugin-dir must use"),
            ("judge", "JUDGE", "claude", '--add-dir "{common_dir}/../../kept alias"', "through settings"),
            ("judge", "JUDGE", "claude", '--mcp-config {instructions}/.mcp.json "{common_dir}/../../kept build/.mcp.json"', "--mcp-config must use"),
        ):
            with self.subTest(role=role, provider=provider, args=args):
                result, calls = self.run_loop(scenario, usage="none", kept_build=True, settings={
                    "LOOP_" + role + "_COMMAND": provider + " " + args,
                    "LOOP_" + role + "_USAGE": "none",
                })
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn(diagnostic, result.stderr)
                self.assertFalse(any(c[0] == provider for c in calls), "agent must not reach either launch stage")

    def test_fixtures_ignore_callers_git_environment_and_config(self):
        with tempfile.TemporaryDirectory(prefix="fid-loop-caller-") as tmp:
            root = Path(tmp)
            caller = root / "caller"
            caller.mkdir()
            env = isolated_env(root)
            subprocess.run(["git", "init", "-q", "--template=", "-b", "main", str(caller)], env=env, check=True)
            (caller / "tracked").write_text("Keep the caller's work.\n")
            subprocess.run(["git", "-C", str(caller), "add", "tracked"], env=env, check=True)
            subprocess.run(["git", "-C", str(caller), "-c", "user.name=fid test", "-c", "user.email=fid@example.test",
                            "commit", "-qm", "caller"], env=env, check=True)
            home = root / "home"
            home.mkdir()
            config = "[commit]\n\tgpgsign = true\n[gpg]\n\tprogram = /nonexistent/fid-selftest-signing\n"
            (home / ".gitconfig").write_text(config)
            system = root / "system.gitconfig"
            system.write_text(config)
            for poison in (
                {"GIT_DIR": str(caller / ".git"), "GIT_WORK_TREE": str(caller),
                 "GIT_COMMON_DIR": str(caller / ".git"), "GIT_INDEX_FILE": str(caller / ".git/index"),
                 "GIT_OBJECT_DIRECTORY": str(caller / ".git/objects"), "GIT_CALLER_SENTINEL": "inherited"},
                {"HOME": str(home)},
                {"GIT_CONFIG_GLOBAL": str(home / ".gitconfig")},
                {"GIT_CONFIG_SYSTEM": str(system), "GIT_CONFIG_NOSYSTEM": "0"},
                {"GIT_CONFIG_COUNT": "2", "GIT_CONFIG_KEY_0": "commit.gpgsign", "GIT_CONFIG_VALUE_0": "true",
                 "GIT_CONFIG_KEY_1": "gpg.program", "GIT_CONFIG_VALUE_1": "/nonexistent/fid-selftest-signing"},
            ):
                with self.subTest(poison=poison):
                    baseline = {str(p.relative_to(caller)): p.read_bytes() for p in caller.rglob("*") if p.is_file()}
                    refs = subprocess.check_output(["git", "-C", str(caller), "show-ref"], env=env)
                    inherited = {**env, **poison}
                    if "HOME" in poison:
                        inherited.pop("GIT_CONFIG_GLOBAL")
                    result = subprocess.run([sys.executable, "-B", str(SOURCE / "selftest.py"),
                                             "Selftest.test_none_and_every_done_outcome",
                                             "Selftest.test_builder_fid_default", "Selftest.test_judge_role",
                                             "Selftest.test_review_context_findings"],
                                            cwd=caller, env=inherited, capture_output=True, text=True)
                    self.assertEqual(subprocess.check_output(["git", "-C", str(caller), "show-ref"], env=env), refs,
                                     "fixtures changed the caller's refs")
                    after = {str(p.relative_to(caller)): p.read_bytes() for p in caller.rglob("*") if p.is_file()}
                    self.assertEqual(after, baseline, "fixtures wrote to the caller's repository")
                    self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_review_dispositions(self):
        for scenario in DISPOSITION_SCENARIOS:
            with self.subTest(scenario=scenario):
                selected = {"actor": "agent:astra-reviewer", "model": "openai/gpt-6.3-astra"}
                result, calls = self.run_loop(scenario, usage="none", settings={"LOOP_REVIEWER_" + key.upper(): value for key, value in selected.items()})
                expected = reviewer_input(scenario)
                self.assert_attribution_replacement(result, expected["reviewer"], selected)
                expected["reviewer"].update(selected)
                dropped = [d["finding_id"] for d in expected.get("dispositions", [])
                           if d["finding_id"] in ("RND-123abc-1", "RND-123abc-2", "RND-123abc-3")]
                if dropped:
                    expected["dispositions"] = [d for d in expected["dispositions"] if d["finding_id"] not in dropped]
                recorded = [c[2] for c in calls if c[0] == "review-input"]
                self.assertEqual(recorded, [expected], result.stderr)
                if scenario == "review-unknown":
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn("invalid-argument", result.stderr)
                else:
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertIn("none:", result.stdout)
                self.assertEqual([line for line in result.stdout.splitlines() if line.startswith("dropped disposition")],
                                 [f"dropped disposition of closed finding: {finding_id}" for finding_id in dropped])

    def test_review_duplicate_fields_never_record(self):
        # Literal JSON is required: serialising a dict would erase duplicates.
        original = r'''{"reviewer":{"actor":"agent:sol-reviewer","model":"openai/gpt-6.1-sol","session_id":"test"},
"stream":"primary","profiles":["code"],"purpose":"Duplicate fields","verification":"Probe",
"verdict":"CHANGES","findings":[{"profile":"code","severity":"major","summary":"Blocking issue",
"location":null,"evidence":"Evidence","fix":"Fix"}]}'''
        cases = {
            "verdict-and-findings": original[:-1] + ',"verdict":"APPROVE","findings":[]}',
            "escaped-key": original[:-1] + r',"ver\u0064ict":"APPROVE"}',
            "reviewer": original.replace('"session_id":"test"', '"session_id":"first","session_id":"test"'),
            "finding": original.replace('"severity":"major"', '"severity":"major","severity":"minor"'),
            "location": original.replace('"location":null', '"location":{"file":"loop.py","line":1,"line":2}'),
        }
        for name, raw in cases.items():
            with self.subTest(name=name):
                def inspect_runs(runs):
                    outputs = list(runs.iterdir())
                    self.assertEqual(len(outputs), 1)
                    self.assertEqual((outputs[0] / "review.json").read_bytes(), raw.encode("utf-8"))
                    self.assertFalse((outputs[0] / "review-input.json").exists())
                result, calls = self.run_loop("review-empty", usage="none", review_text=raw, inspect_runs=inspect_runs)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn("duplicate review JSON key", result.stderr)
                self.assertNotIn("review attribution replaced:", result.stdout)
                self.assertFalse(any(c[0] == "fid" and c[2][1:3] == ["review", "record"] for c in calls))
                self.assertFalse(any(c[0] == "review-input" for c in calls), "no round may be recorded")

    def test_review_utf8_input_size_boundary(self):
        limit = 1_048_576  # fid's UTF-8 input limit, including JSON syntax.
        for size in (limit - 1, limit, limit + 1):
            with self.subTest(size=size):
                review = reviewer_input("review-omitted")
                review.update(purpose="", findings=[])
                overhead = len(json.dumps(review, ensure_ascii=False, separators=(",", ":")).encode("utf-8"))
                count, remainder = divmod(size - overhead, len("é汉🐍".encode("utf-8")))
                review["purpose"] = "é汉🐍" * count + "x" * remainder
                raw = json.dumps(review, ensure_ascii=False, separators=(",", ":"))
                self.assertEqual(len(raw.encode("utf-8")), size)
                def inspect_runs(runs):
                    outputs = list(runs.iterdir())
                    self.assertEqual(len(outputs), 1)
                    self.assertEqual((outputs[0] / "review.json").read_bytes(), raw.encode("utf-8"))
                    self.assertEqual((outputs[0] / "review-input.json").read_bytes(), raw.encode("utf-8"))
                result, calls = self.run_loop("review-empty", usage="none", review_text=raw, inspect_runs=inspect_runs)
                if size <= limit:
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual([c[2] for c in calls if c[0] == "review-input"], [review])
                else:
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn("invalid-argument", result.stderr)
                    self.assertFalse(any(c[0] == "review-input" for c in calls))

    def test_review_output_files_survive_recording_refusal(self):
        review = reviewer_input("review-mixed")
        review["dispositions"] += reviewer_input("review-unknown")["dispositions"]
        review["purpose"] = "Preserve the agent's café review."
        raw = json.dumps(review, ensure_ascii=False, indent=2).replace("\n", "\r\n") + "\r\n"
        selected = {"actor": "agent:astra-reviewer", "model": "openai/gpt-6.3-astra"}
        expected = {**review, "reviewer": {**review["reviewer"], **selected}, "dispositions": review["dispositions"][3:]}
        def inspect_runs(runs):
            outputs = list(runs.iterdir())
            self.assertEqual(len(outputs), 1)
            self.assertEqual((outputs[0] / "review.json").read_bytes(), raw.encode("utf-8"))
            recorded = (outputs[0] / "review-input.json").read_bytes()
            self.assertEqual(json.loads(recorded), expected)
            self.assertIn("café".encode("utf-8"), recorded)
        result, calls = self.run_loop("review-unknown", usage="none", review_text=raw, inspect_runs=inspect_runs,
                                      settings={"LOOP_REVIEWER_" + key.upper(): value for key, value in selected.items()})
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("invalid-argument", result.stderr)
        self.assert_attribution_replacement(result, review["reviewer"], selected)
        self.assertEqual([c[2] for c in calls if c[0] == "review-input"], [expected])
        record = next(c[2] for c in calls if c[0] == "fid" and c[2][1:3] == ["review", "record"])
        self.assertEqual(Path(record[record.index("--input") + 1]).name, "review-input.json")

    def test_review_input_links_preserve_original_output(self):
        review = reviewer_input("review-empty")
        review["purpose"] = "Preserve the agent's café review."
        raw = json.dumps(review, ensure_ascii=False, indent=2).replace("\n", "\r\n") + "\r\n"
        selected = {"actor": "agent:astra-reviewer", "model": "openai/gpt-6.3-astra"}
        expected = {**review, "reviewer": {**review["reviewer"], **selected}}
        for link in ("hard", "symlink"):
            with self.subTest(link=link):
                def inspect_runs(runs):
                    outputs = list(runs.iterdir())
                    self.assertEqual(len(outputs), 1)
                    original = outputs[0] / "review.json"
                    prepared = outputs[0] / "review-input.json"
                    self.assertEqual(original.read_bytes(), raw.encode("utf-8"))
                    self.assertFalse(prepared.is_symlink())
                    self.assertFalse(prepared.samefile(original))
                    self.assertEqual(json.loads(prepared.read_bytes()), expected)
                settings = {"LOOP_REVIEWER_" + key.upper(): value for key, value in selected.items()}
                settings["STUB_REVIEW_INPUT_LINK"] = link
                result, calls = self.run_loop("review-empty", usage="none", review_text=raw,
                                              inspect_runs=inspect_runs, settings=settings)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("none:", result.stdout)
                self.assert_attribution_replacement(result, review["reviewer"], selected)
                self.assertEqual([c[2] for c in calls if c[0] == "review-input"], [expected])
                records = [c[2] for c in calls if c[0] == "fid" and c[2][1:3] == ["review", "record"]]
                self.assertEqual(len(records), 1)
                self.assertEqual(Path(records[0][records[0].index("--input") + 1]).name, "review-input.json")

    def test_review_stream_settings(self):
        primary = {"actor": "agent:astra-reviewer", "model": "openai/gpt-6.3-astra",
                   "command": "agent --json --primary -m {model}", "usage": "codex"}
        separate = {"actor": "agent:sol-separate", "model": "openai/gpt-6.2-sol",
                    "command": "agent --json --separate -m {model}", "usage": "claude"}
        # Each field falls back independently, including command model formatting.
        for overrides in ({}, separate, *({key: value} for key, value in separate.items()), {"usage": "none"}):
            with self.subTest(overrides=overrides):
                settings = {"LOOP_REVIEWER_" + key.upper(): value for key, value in primary.items()}
                settings.update({"LOOP_SEPARATE_REVIEWER_" + key.upper(): value for key, value in overrides.items()})
                expected = [primary, {**primary, **overrides}]
                result, calls = self.run_loop("review-streams", settings=settings)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertNotIn("review attribution replaced:", result.stdout)
                self.assertNotIn("usage record failed", result.stderr)
                claims = [c[2] for c in calls if c[0] == "fid" and "--claim" in c[2]][:2]
                launches = [c[2] for c in calls if c[0] == "review-launch"]
                records = [c[2] for c in calls if c[0] == "review-input"]
                usage = [c[2] for c in calls if c[0] == "review-usage"]
                self.assertEqual(len(claims), 2)
                self.assertEqual(len(launches), 2)
                self.assertEqual(len(records), 2)
                self.assertNotEqual(launches[0]["session_id"], launches[1]["session_id"])
                expected_usage = []
                for index, (stream, config) in enumerate(zip(("primary", "separate"), expected)):
                    claim, launch, record = claims[index], launches[index], records[index]
                    self.assertEqual(claim[claim.index("--actor") + 1], config["actor"])
                    self.assertEqual(claim[claim.index("--model") + 1], config["model"])
                    self.assertEqual(launch["actor"], config["actor"])
                    self.assertEqual(launch["model"], config["model"])
                    self.assertEqual(launch["stream"], stream)
                    self.assertEqual(launch["args"], shlex.split(config["command"].format(model=config["model"].split("/", 1)[1]))[1:])
                    self.assertEqual(record["stream"], stream)
                    self.assertEqual(record["reviewer"], {key: launch[key] for key in ("actor", "model", "session_id")})
                    heartbeat = [c[2] for c in calls if c[0] == "fid" and c[2][1] == "heartbeat" and launch["hold"] in c[2]]
                    self.assertTrue(heartbeat)
                    self.assertTrue(all(args[args.index("--actor") + 1] == config["actor"] for args in heartbeat))
                    record_call = [c[2] for c in calls if c[0] == "fid" and c[2][1:3] == ["review", "record"]][index]
                    self.assertEqual(record_call[record_call.index("--actor") + 1], config["actor"])
                    if config["usage"] != "none":
                        expected_usage.append({"hold": launch["hold"], "actor": config["actor"], "model": config["model"], "stream": stream, "format": config["usage"]})
                self.assertEqual(usage, expected_usage)
                peeks = [c[2] for c in calls if c[0] == "fid" and c[2][1] == "next" and "--claim" not in c[2] and c[1].endswith("-review")]
                self.assertEqual([args[args.index("--actor") + 1] for args in peeks[:2]], [primary["actor"]] * 2)

    def test_review_restart_reuses_held_review(self):
        for actor in (None, "agent:sol-separate"):
            for stream in ("primary", "separate"):
                with self.subTest(actor=actor, stream=stream):
                    result, calls = self.run_loop("review-held-" + stream, settings={"LOOP_SEPARATE_REVIEWER_ACTOR": actor})
                    self.assertEqual(result.returncode, 0, result.stderr)
                    launches = [c[2] for c in calls if c[0] == "review-launch"]
                    self.assertEqual([launch["stream"] for launch in launches], ["primary", "separate"] if stream == "primary" else ["separate"])
                    self.assertEqual(launches[0]["hold"], "RCL-held")
                    self.assertEqual(launches[0]["actor"], actor if stream == "separate" and actor else "agent:sol-reviewer")
                    self.assertFalse(any(c[0] == "fid" and c[2][1] == "park" for c in calls))
                    peeks = [c[2] for c in calls if c[0] == "fid" and c[2][1] == "next" and "--claim" not in c[2] and c[1].endswith("-review")]
                    self.assertIn("agent:sol-reviewer", peeks[0])
                    if stream == "separate" and actor:
                        self.assertIn(actor, peeks[1], "recover the separate actor's live hold before looking for judge work")

    def test_review_claim_must_match_peek(self):
        for changed in ("task", "handoff", "stream", "to-primary"):
            with self.subTest(changed=changed):
                result, calls = self.run_loop("review-swap-" + changed, settings={"LOOP_SEPARATE_REVIEWER_ACTOR": "agent:sol-separate"})
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn("work selection changed task, hand-off or stream", result.stderr)
                self.assertFalse(any(c[0] == "agent" for c in calls))
                self.assertFalse(any(c[0] == "fid" and c[2][1] in ("heartbeat", "usage", "review") for c in calls))

    def test_review_and_judge_claim_none_reconciles(self):
        for role in ("review", "judge"):
            with self.subTest(role=role):
                result, calls = self.run_loop(role + "-swap-none", settings={"LOOP_SEPARATE_REVIEWER_ACTOR": "agent:sol-separate"})
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn('none: {"kind": "review"}', result.stdout)
                self.assertNotIn("loop stopped:", result.stderr)
                claims = [c[2] for c in calls if c[0] == "fid" and "--claim" in c[2]]
                self.assertEqual(len(claims), 1)
                self.assertIn("agent:sol-" + ("reviewer" if role == "review" else "judge"), claims[0])
                commands = [c[2][1] for c in calls if c[0] == "fid"]
                self.assertEqual(commands.count("done"), 2)
                self.assertEqual(commands[-3:], ["done", "status", "next"])
                self.assertEqual(calls[-1][2], ["--json", "next", "--actor", "agent:sol-builder"])
                self.assertTrue(calls[-1][1].endswith("/build"))
                self.assertFalse(any(c[0] == "agent" for c in calls))
                self.assertFalse(set(commands) & {"heartbeat", "usage", "review", "park", "backup"})

    def test_review_and_judge_claim_with_model(self):
        model = "openai/gpt-6.2-sol"
        for scenario, stream in (("review-empty", "primary"), ("judge", "judge")):
            with self.subTest(stream=stream):
                result, calls = self.run_loop(scenario, usage="none", settings={
                    "LOOP_REVIEWER_MODEL": model, "LOOP_JUDGE_MODEL": model})
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("none:", result.stdout)
                claims = [c[2] for c in calls if c[0] == "claim-reply" and c[2]["kind"] != "none"]
                self.assertEqual(len(claims), 1)
                self.assertEqual(claims[0]["hold"], {"id": "RCL-123abc", "model": model})
                records = [c[2] for c in calls if c[0] == "review-input"]
                self.assertEqual(len(records), 1)
                self.assertEqual(records[0]["stream"], stream)
                self.assertTrue(any(c[0] == "agent" and c[2] != ["--version"] for c in calls))
                self.assertTrue(any(c[0] == "fid" and c[2][1] == "heartbeat" for c in calls))
                self.assertFalse(any(c[0] == "fid" and c[2][1] == "park" for c in calls))

    def test_review_and_judge_reject_claim_without_model(self):
        for scenario in ("review-empty", "judge"):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario, usage="none", settings={"STUB_OMIT_HOLD_MODEL": "1"})
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn("'model'; reply=", result.stderr)
                claims = [c[2] for c in calls if c[0] == "claim-reply"]
                self.assertEqual([claim["hold"] for claim in claims], [{"id": "RCL-123abc"}])
                self.assertFalse(any(c[0] == "agent" for c in calls))
                self.assertFalse(any(c[0] == "fid" and c[2][1] in ("heartbeat", "usage", "review", "park") for c in calls))

    def test_review_output_uses_selected_attribution(self):
        primary = {"actor": "agent:astra-reviewer", "model": "openai/gpt-6.3-astra"}
        separate = {"actor": "agent:sol-separate", "model": "openai/gpt-6.2-sol"}
        settings = {"LOOP_REVIEWER_" + key.upper(): value for key, value in primary.items()}
        settings.update({"LOOP_SEPARATE_REVIEWER_" + key.upper(): value for key, value in separate.items()})
        for stream, selected in (("primary", primary), ("separate", separate)):
            for attribution in ("wrong-actor", "wrong-model", "missing-actor", "missing-model", "missing-attribution"):
                with self.subTest(stream=stream, attribution=attribution):
                    kind, field = attribution.split("-", 1)
                    result, calls = self.run_loop("review-" + kind + "-" + stream + "-" + field, settings=settings)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    launches = [c[2] for c in calls if c[0] == "review-launch" and c[2]["stream"] == stream]
                    self.assertEqual(len(launches), 1)
                    self.assertEqual({key: launches[0][key] for key in selected}, selected)
                    original = next(c[2] for c in calls if c[0] == "agent-review" and c[2]["stream"] == stream)
                    self.assert_attribution_replacement(result, original["reviewer"], selected)
                    expected = {**original, "reviewer": {**original["reviewer"], **selected}}
                    self.assertEqual([c[2] for c in calls if c[0] == "review-input" and c[2]["stream"] == stream], [expected])
                    record_call = next(c[2] for c in calls if c[0] == "fid" and c[2][1:3] == ["review", "record"])
                    self.assertEqual(record_call[record_call.index("--actor") + 1], selected["actor"])
                    usage = [c[2] for c in calls if c[0] == "review-usage" and c[2]["stream"] == stream]
                    self.assertEqual(usage, [{**selected, "stream": stream, "hold": launches[0]["hold"], "format": "codex"}])
                    self.assertNotIn("usage record failed", result.stderr)

    def assert_attribution_replacement(self, result, reviewer, selected):
        replacements = [f"reviewer.{field} {reviewer.get(field)!r} -> {value!r}"
                        for field, value in selected.items() if reviewer.get(field) != value]
        self.assertTrue(replacements, "fixture must need attribution replacement")
        self.assertEqual([line for line in result.stdout.splitlines() if line.startswith("review attribution replaced:")],
                         ["review attribution replaced: " + "; ".join(replacements)])

    def test_judge_output_uses_selected_attribution(self):
        selected = {"actor": "agent:sol-judge", "model": "openai/gpt-6.2-sol"}
        for attribution in ("wrong-actor", "wrong-model", "missing-actor", "missing-model", "missing-attribution"):
            with self.subTest(attribution=attribution):
                result, calls = self.run_loop("judge-" + attribution, usage="none", settings={
                    "LOOP_JUDGE_MODEL": selected["model"]})
                self.assertEqual(result.returncode, 0, result.stderr)
                original = next(c[2] for c in calls if c[0] == "agent-review")
                self.assert_attribution_replacement(result, original["reviewer"], selected)
                expected = {**original, "reviewer": {**original["reviewer"], **selected}}
                self.assertEqual([c[2] for c in calls if c[0] == "review-input"], [expected])
                record_call = next(c[2] for c in calls if c[0] == "fid" and c[2][1:3] == ["review", "record"])
                self.assertEqual(record_call[record_call.index("--actor") + 1], selected["actor"])
                self.assertFalse(any(c[0] == "fid" and c[2][1] == "park" for c in calls))

    def test_review_restart_rejects_changed_model(self):
        for actor in (None, "agent:sol-separate"):
            for stream in ("primary", "separate"):
                with self.subTest(actor=actor, stream=stream):
                    settings = {"LOOP_REVIEWER_MODEL": "openai/gpt-6.3-astra",
                                "LOOP_SEPARATE_REVIEWER_MODEL": "openai/gpt-6.2-sol",
                                "LOOP_SEPARATE_REVIEWER_ACTOR": actor}
                    setting = "LOOP_" + ("REVIEWER" if stream == "primary" else "SEPARATE_REVIEWER") + "_MODEL"
                    result, calls = self.run_loop("review-held-" + stream, settings=settings, held_model="openai/gpt-6.1-sol")
                    self.assertNotEqual(result.returncode, 0, result.stdout)
                    self.assertIn("review hold RCL-held uses model 'openai/gpt-6.1-sol'", result.stderr)
                    self.assertIn(setting + " selects " + repr(settings[setting]), result.stderr)
                    self.assertIn("restart with " + setting + "='openai/gpt-6.1-sol'", result.stderr)
                    self.assertIn("let the hold lapse", result.stderr)
                    claims = [c[2] for c in calls if c[0] == "fid" and "--claim" in c[2]]
                    self.assertEqual(len(claims), 1)
                    self.assertEqual(claims[0][claims[0].index("--model") + 1], settings[setting])
                    self.assertFalse(any(c[0] == "agent" for c in calls))
                    self.assertFalse(any(c[0] == "fid" and c[2][1] in ("heartbeat", "usage", "review", "park") for c in calls))

    def test_judge_claim_must_match_peek(self):
        for changed in ("task", "handoff"):
            with self.subTest(changed=changed):
                result, calls = self.run_loop("judge-swap-" + changed, settings={
                    "LOOP_SEPARATE_REVIEWER_ACTOR": "agent:sol-separate",
                    "LOOP_SEPARATE_REVIEWER_MODEL": "openai/gpt-6.2-sol",
                    "LOOP_SEPARATE_REVIEWER_COMMAND": "agent --json --separate -m {model}",
                    "LOOP_SEPARATE_REVIEWER_USAGE": "claude"})
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn("work selection changed task, hand-off or stream", result.stderr)
                claims = [c[2] for c in calls if c[0] == "fid" and "--claim" in c[2]]
                self.assertEqual(len(claims), 1)
                self.assertIn("agent:sol-judge", claims[0])
                self.assertEqual(claims[0][claims[0].index("--model") + 1], "openai/gpt-6.1-sol")
                self.assertFalse(any(c[0] in ("agent", "gh") for c in calls))
                self.assertFalse(any(c[0] == "fid" and c[2][1] in ("heartbeat", "usage", "review") for c in calls))

    def test_judge_restart_rejects_changed_model(self):
        result, calls = self.run_loop("judge-held", held_model="openai/gpt-6.1-sol", settings={
            "LOOP_JUDGE_MODEL": "openai/gpt-6.2-sol",
            "LOOP_JUDGE_USAGE": "codex",
            "LOOP_SEPARATE_REVIEWER_ACTOR": "agent:astra-separate",
            "LOOP_SEPARATE_REVIEWER_MODEL": "openai/gpt-6.3-astra"})
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn("review hold RCL-held uses model 'openai/gpt-6.1-sol'", result.stderr)
        self.assertIn("LOOP_JUDGE_MODEL selects 'openai/gpt-6.2-sol'", result.stderr)
        self.assertIn("restart with LOOP_JUDGE_MODEL='openai/gpt-6.1-sol'", result.stderr)
        self.assertIn("let the hold lapse", result.stderr)
        claims = [c[2] for c in calls if c[0] == "fid" and "--claim" in c[2]]
        self.assertEqual(len(claims), 1)
        self.assertEqual(claims[0][claims[0].index("--actor") + 1], "agent:sol-judge")
        self.assertEqual(claims[0][claims[0].index("--model") + 1], "openai/gpt-6.2-sol")
        replies = [c[2] for c in calls if c[0] == "claim-reply"]
        self.assertEqual(replies[0]["hold"], {"id": "RCL-held", "model": "openai/gpt-6.1-sol"})
        self.assertFalse(any(c[0] in ("agent", "gh") for c in calls))
        self.assertFalse(any(c[0] == "fid" and c[2][1] in ("heartbeat", "usage", "review", "park") for c in calls))

    def test_separate_actor_startup_guards(self):
        for role in ("BUILDER", "JUDGE"):
            for actor in ("agent:sol-" + role.lower(), "agent:custom"):
                with self.subTest(role=role, actor=actor):
                    result, calls = self.run_loop("none", settings={"LOOP_" + role + "_ACTOR": actor, "LOOP_SEPARATE_REVIEWER_ACTOR": actor})
                    self.assertNotEqual(result.returncode, 0, result.stdout)
                    self.assertIn("separate reviewer actor must differ from builder and judge", result.stderr)
                    self.assertEqual(calls, [], "invalid actors must fail before any fid call")
        result, calls = self.run_loop("none", settings={"LOOP_SEPARATE_REVIEWER_USAGE": "invalid"})
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn("invalid separate_reviewer usage format", result.stderr)
        self.assertEqual(calls, [])

    def test_agent_uses_started_approved_brief(self):
        with tempfile.TemporaryDirectory(prefix="fid-loop-approved-brief-") as tmp:
            root = Path(tmp)
            env = isolated_env(root)
            original = b"Original approved brief\r\n\n"
            unreadable = {"nul.md": b"Approved brief\x00\n", "invalid-utf8.md": b"Approved brief\xff\n"}
            with mock.patch.dict(os.environ, env, clear=True):
                loop.run(root, "git", "init", "-q", "--template=", "-b", "main")
                install_role_prompts(root)
                (root / "brief.md").write_bytes(original)
                for path, content in unreadable.items():
                    (root / path).write_bytes(content)
                loop.run(root, "git", "add", "brief.md", *unreadable, "loops/prompts")
                loop.run(root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test",
                         "-c", "commit.gpgsign=false", "commit", "-qm", "Approved brief")
                commit = loop.run(root, "git", "rev-parse", "HEAD")
                loop.run(root, "git", "update-ref", "refs/remotes/origin/main", commit)
                loop.run(root, "git", "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
            (root / "brief.md").write_text("Newer unapproved brief")
            (root / "other.md").write_text("Replaced task link")
            child = root / "agent.py"
            child.write_text('import os, pathlib, sys\n'
                             'if sys.argv[1:] == ["--version"]: print("stub-agent 1")\n'
                             'else: pathlib.Path(os.environ["LOOP_REPORT"]).write_bytes(sys.stdin.buffer.read())\n')
            for role, kind in (("builder", "new"), ("builder", "resume"),
                               ("builder", "rework"), ("reviewer", "review")):
                for fault in ("", "missing", "wrong-digest", "unreadable-commit", *unreadable):
                    with self.subTest(role=role, kind=kind, fault=fault):
                        brief = {"approval_id": "PDN-123abc", "commit": commit, "path": "brief.md",
                                 "digest": "sha256:" + hashlib.sha256(original).hexdigest()}
                        if fault == "missing":
                            del brief["digest"]
                            brief["missing"] = True
                        elif fault == "wrong-digest":
                            brief["digest"] = "sha256:" + "0" * 64
                        elif fault == "unreadable-commit":
                            brief["commit"] = "1" * 40
                        elif fault in unreadable:
                            brief["path"] = fault
                            brief["digest"] = "sha256:" + hashlib.sha256(unreadable[fault]).hexdigest()
                        shown = {"issue": {"id": "FID-123abc", "spec_md_path": "other.md"},
                                 "approved_brief": brief, "handoff": None}
                        work = {"kind": kind, "task": {"id": "FID-123abc"}, "hold": {"id": "HLD-123abc"},
                                "review": {"stream": "primary"}}
                        def fid_reply(cwd, command, *args):
                            return {"show": shown, "review": {"rounds": []},
                                    "heartbeat": {"heartbeat_interval_seconds": 300}}[command]
                        output = root / (kind + "-" + fault)
                        output.mkdir()
                        settings = {**env, "LOOP_" + role.upper() + "_COMMAND": shlex.join([sys.executable, str(child)]),
                                    "LOOP_" + role.upper() + "_USAGE": "none"}
                        with mock.patch.object(loop, "fid", side_effect=fid_reply), mock.patch.dict(os.environ, settings, clear=True):
                            if fault:
                                diagnostic = "is not readable as text" if fault in unreadable else "approved brief"
                                with self.assertRaisesRegex(RuntimeError, diagnostic):
                                    loop.agent(root, role, "agent:test", "openai/test", work, output, worktrees=(root,))
                                self.assertFalse((output / "report.md").exists())
                                self.assertFalse((output / "agent.stdout").exists())
                            else:
                                loop.agent(root, role, "agent:test", "openai/test", work, output, worktrees=(root,))
                                prompt = (output / "report.md").read_bytes()
                                self.assertTrue(prompt.endswith(original), prompt)
                                self.assertNotIn(b"Newer unapproved brief", prompt)
                                self.assertNotIn(b"Replaced task link", prompt)
            # A new link added after start must not change a recorded absence.
            self.assertEqual("", loop.task_brief(root, {"issue": {"spec_md_path": "other.md"},
                                                       "approved_brief": {"approval_id": "PDN-123abc"}}))
            # Historical and standalone starts have no approved version.
            with contextlib.redirect_stdout(io.StringIO()) as warning:
                text = loop.task_brief(root, {"issue": {"spec_md_path": "other.md"}})
            self.assertEqual(text, "Replaced task link")
            self.assertIn("no approved version was recorded", warning.getvalue())

    def test_review_context_findings(self):
        findings = []
        for finding_id, severity, opened in (("RND-123abc-1", "major", False),
                                             ("RND-123abc-2", "minor", True),
                                             ("RND-123abc-3", "major", True),
                                             ("RND-456def-1", "nit", False),
                                             ("RND-123abc-4", "minor", False),
                                             ("RND-123abc-5", "nit", True),
                                             ("RND-123abc-6", "nit", False)):
            findings.append({"id": finding_id, "profile": "code", "severity": severity, "open": opened,
                             "summary": "summary:" + finding_id, "location": None,
                             "evidence": "evidence:" + finding_id, "fix": "fix:" + finding_id,
                             "responses": [{"actor": "agent:builder", "text": "response:" + finding_id}]})
        reviews = {"task_id": "FID-123abc", "rounds": [
            {"id": "RND-123abc", "stream": "primary", "current": False,
             "purpose": "primary round sentinel", "findings": [f for f in findings if f["id"].startswith("RND-123abc-")]},
            {"id": "RND-456def", "stream": "separate", "current": False,
             "purpose": "separate round sentinel", "findings": [findings[3]]}]}
        reply = {"kind": "review", "task": {"id": "FID-123abc"}, "hold": {"id": "RCL-123abc"},
                 "review": {"stream": "primary", "required_profiles": ["code"], "findings": findings,
                            "handoff": {"id": "HOF-123abc", "head": "unused", "base": "unused", "pr": "unused"}}}
        shown = {"issue": {"id": "FID-123abc", "spec_md_path": None}, "handoff": None}
        def fid_reply(cwd, command, *args):
            return json.loads(json.dumps({"show": shown, "review": reviews,
                                          "heartbeat": {"heartbeat_interval_seconds": 300}}[command]))
        real_run = loop.run
        def run_reply(cwd, *args, **kwargs):
            if args[0] == "gh":
                self.assertEqual(role, "judge")
                self.assertEqual(args[:3], ("gh", "pr", "view"))
                self.assertEqual(args[3], work["review"]["handoff"]["pr"])
                return json.dumps(JUDGE_PR)
            return real_run(cwd, *args, **kwargs)

        with tempfile.TemporaryDirectory(prefix="fid-loop-context-") as tmp:
            root = Path(tmp)
            isolated = isolated_env(root)
            subprocess.run(["git", "init", "-q", "--template=", "-b", "main", str(root)],
                           env=isolated, check=True)
            with mock.patch.dict(os.environ, isolated, clear=True):
                install_role_prompts(root)
                loop.run(root, "git", "add", "loops/prompts")
                loop.run(root, "git", "-c", "user.name=fid test", "-c", "user.email=fid@example.test",
                         "commit", "-qm", "Default instructions")
                loop.run(root, "git", "update-ref", "refs/remotes/origin/main", "HEAD")
                loop.run(root, "git", "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
            child = root / "agent.py"
            child.write_text('import os, pathlib, sys\n'
                             'assert "GIT_CALLER_SENTINEL" not in os.environ\n'
                             'if sys.argv[1:] == ["--version"]: print("stub-agent 1")\n'
                             'else: pathlib.Path(os.environ["LOOP_REPORT"]).write_text(sys.stdin.read())\n')
            for role, stream in (("reviewer", "separate"), ("reviewer", "primary"),
                                 ("judge", "judge"), ("builder", "primary")):
                with self.subTest(role=role, stream=stream):
                    work = json.loads(json.dumps(reply))
                    work["review"]["stream"] = stream
                    work["kind"] = "judge" if role == "judge" else "rework" if role == "builder" else "review"
                    work.update({"worktree": str(root),
                                 "epic": {"id": "FID-epic", "title": "Selected epic", "summary": "Epic summary",
                                          "progress": {"done": 1, "total": 2}},
                                 "answer": {"question_id": "QST-123abc", "question": "Which option?",
                                            "text": "Use the first option", "decision_id": "PDN-123abc",
                                            "actor": "human:mark"},
                                 "waiting": None,
                                 "rework_allowance": {"decision_id": "PDN-456def", "rounds": 1,
                                                      "reason": "Address the findings", "actor": "human:mark",
                                                      "at": "2026-12-31T00:00:00Z"}})
                    if role == "builder":
                        work["rework"] = {"cause": "default-conflict", "default_ref": "origin/main",
                                          "default_commit": "base", "handoff_id": "HOF-123abc",
                                          "head": "head", "conflicting_paths": ["file.py"]}
                        work["ci_failure"] = {"handoff_id": "HOF-123abc", "head": "head", "check": "quality",
                                              "run_id": 123, "attempt": 1, "url": "https://example.test/run/123"}
                    expected_work = json.loads(json.dumps(work))
                    work["queue"] = [{"id": "FID-other", "summary": "Unrelated task queue sentinel",
                                      "reason": "held-elsewhere"}]
                    output = root / (role + "-" + stream)
                    output.mkdir()
                    env = {"LOOP_" + role.upper() + "_COMMAND": shlex.join([sys.executable, str(child)]),
                           "LOOP_" + role.upper() + "_USAGE": "none", **isolated}
                    original_work = json.dumps(work)
                    with mock.patch.object(loop, "fid", side_effect=fid_reply), mock.patch.object(loop, "run", side_effect=run_reply), mock.patch.dict(os.environ, env, clear=True):
                        context = loop.agent(root, role, "agent:test", "openai/test", work, output, worktrees=(root,))
                    saved = json.loads((output / "context.json").read_text())
                    prompt = (output / "prompt.md").read_text()
                    self.assertEqual(context, saved)
                    self.assertEqual(prompt, (output / "report.md").read_text())
                    self.assertIn(json.dumps(saved), prompt)
                    self.assertEqual(json.dumps(work), original_work, "context must not mutate the next reply")
                    self.assertNotIn("queue", saved["work"])
                    self.assertNotIn("Unrelated task queue sentinel", prompt)
                    expected = [findings[2], findings[3]] if stream == "separate" else findings
                    expected_work["review"]["findings"] = expected
                    self.assertEqual(saved["work"], expected_work)
                    for finding in findings:
                        for value in (finding["summary"], finding["evidence"], finding["fix"], finding["responses"][0]["text"]):
                            if finding in expected:
                                self.assertIn(value, prompt)
                            else:
                                self.assertNotIn(value, prompt)
                    if stream == "separate":
                        self.assertEqual(saved["reviews"]["rounds"], [reviews["rounds"][1]])
                        self.assertNotIn("primary round sentinel", prompt)
                    else:
                        self.assertEqual(saved["reviews"], reviews)
                    if role == "judge":
                        self.assertEqual(saved["receipts"], shown)
                        self.assertEqual(saved["pr"], JUDGE_PR)
                    else:
                        self.assertNotIn("pr", saved)

    def test_retryable_refusals(self):
        failure = {"contract_version":"fid-cli.v2", "operation":"task.start", "ok":False,
                   "error":{"code":"lock-unavailable", "retryable":True}}
        success = {"contract_version":"fid-cli.v2", "operation":"task.start", "ok":True,
                   "result":{"task_id":"FID-123abc", "hold_id":"HLD-123abc", "status":"in_progress"}}
        args = ("start", "--hold", "HLD-123abc", "--idempotency-key", "same-key")
        malformed_errors = {"missing-code": {"retryable": True},
                            "missing-retryable": {"code": "lock-unavailable"},
                            "null-error": None, "string-error": "lock-unavailable",
                            "list-error": [], "boolean-error": True, "number-error": 4}
        for field, values in (("code", (None, 4, True, [], {})),
                              ("retryable", (None, 0, 1, "true", [], {}))):
            for value in values:
                malformed_errors[f"{field}={value!r}"] = {**failure["error"], field: value}
        for scenario in ("success", "repository-other", "persistent", "nonretryable", "wrong-contract", "wrong-operation",
                         "missing-error", *malformed_errors):
            with self.subTest(scenario=scenario):
                envelope = json.loads(json.dumps(failure))
                if scenario == "repository-other":
                    envelope["error"].update(code="repository-unavailable", details={"reason": "not-a-repository"})
                if scenario == "nonretryable": envelope["error"]["retryable"] = False
                if scenario == "wrong-contract": envelope["contract_version"] = "fid-cli.future"
                if scenario == "wrong-operation": envelope["operation"] = "task.done"
                if scenario == "missing-error": del envelope["error"]
                if scenario in malformed_errors: envelope["error"] = malformed_errors[scenario]
                now, delays, calls = [0], [], []
                def execute(argv, **kwargs):
                    calls.append(argv)
                    self.assertLessEqual(len(calls), 16, "retry stop bound")
                    ok = scenario != "persistent" and len(calls) == (4 if scenario in ("success", "repository-other") else 2)
                    return subprocess.CompletedProcess(argv, 0 if ok else 4,
                        json.dumps(success) if ok else "", "" if ok else json.dumps(envelope))
                def sleep(delay):
                    delays.append(delay)
                    now[0] += delay
                output = io.StringIO()
                with mock.patch.object(loop.sp, "run", side_effect=execute), mock.patch.object(loop.time, "monotonic", side_effect=lambda:now[0]), mock.patch.object(loop.time, "sleep", side_effect=sleep), contextlib.redirect_stderr(output):
                    if scenario in ("success", "repository-other"):
                        self.assertEqual(loop.fid(".", *args), success["result"])
                    else:
                        with self.assertRaisesRegex(RuntimeError, "fid .*start"):
                            loop.fid(".", *args)
                if scenario in ("success", "repository-other"):
                    self.assertEqual(delays, [1,2,4])
                elif scenario == "persistent":
                    self.assertEqual(delays, [1,2,4,8,16,30,30,30,30,29])
                    self.assertEqual(sum(delays), 180)
                    self.assertIn("retry budget exhausted", output.getvalue())
                else:
                    self.assertEqual(delays, [])
                    self.assertEqual(len(calls), 1)
                self.assertTrue(all(call == calls[0] for call in calls))
                self.assertEqual(output.getvalue().count("retrying"), len(delays))

    def test_repository_capture_retry_is_once_with_a_fresh_check_key(self):
        failure = {"contract_version": "fid-cli.v2", "operation": "check.execute", "ok": False,
                   "error": {"code": "repository-unavailable", "retryable": True,
                             "details": {"reason": "changed-during-capture", "detail": "repository changed during capture"}}}
        success = {"contract_version": "fid-cli.v2", "operation": "check.execute", "ok": True,
                   "result": {"task_id": "FID-123abc", "checks": []}}
        args = ("check", "--hold", "HLD-123abc", "--actor", "agent:builder", "--idempotency-key", "first-key")
        for persistent in (False, True):
            with self.subTest(persistent=persistent):
                calls, now = [], [0]
                def execute(argv, **kwargs):
                    calls.append(argv)
                    # Checks can take far longer than the general retry budget.
                    now[0] += 600
                    self.assertLessEqual(len(calls), 2, "capture retry exceeded its own budget")
                    ok = len(calls) == 2 and not persistent
                    return subprocess.CompletedProcess(argv, 0 if ok else 4,
                        json.dumps(success) if ok else "", "" if ok else json.dumps(failure))
                output = io.StringIO()
                with mock.patch.object(loop.sp, "run", side_effect=execute), mock.patch.object(loop.time, "monotonic", side_effect=lambda: now[0]), mock.patch.object(loop.time, "sleep") as sleep, contextlib.redirect_stderr(output):
                    if persistent:
                        with self.assertRaisesRegex(loop.FidFailure, "changed-during-capture"):
                            loop.fid(".", *args)
                    else:
                        self.assertEqual(loop.fid(".", *args), success["result"])
                    sleep.assert_not_called()
                self.assertEqual(len(calls), 2)
                self.assertEqual(calls[0][:-1], calls[1][:-1])
                self.assertNotEqual(calls[0][-1], calls[1][-1])
                self.assertIn("changed-during-capture", output.getvalue())

    def test_repository_capture_retry_reuses_handoff_key(self):
        failure = {"contract_version": "fid-cli.v2", "operation": "task.handoff", "ok": False,
                   "error": {"code": "repository-unavailable", "retryable": True,
                             "details": {"reason": "changed-during-capture", "detail": "repository changed during capture"}}}
        success = {"contract_version": "fid-cli.v2", "operation": "task.handoff", "ok": True,
                   "result": {"task_id": "FID-123abc", "status": "in_review", "handoff_id": "HOF-123abc",
                              "pr": "https://github.com/example/project/pull/1", "head": "a" * 40, "base": "b" * 40,
                              "required_checks": [], "result_ids": []}}
        args = ("handoff", "--hold", "HLD-123abc", "--actor", "agent:builder", "--pr", success["result"]["pr"],
                "--idempotency-key", "handoff-key")
        for persistent in (False, True):
            with self.subTest(persistent=persistent):
                calls, now = [], [0]
                def execute(argv, **kwargs):
                    calls.append(argv)
                    now[0] += 600
                    self.assertLessEqual(len(calls), 2, "capture retry exceeded its own budget")
                    ok = len(calls) == 2 and not persistent
                    return subprocess.CompletedProcess(argv, 0 if ok else 4,
                        json.dumps(success) if ok else "", "" if ok else json.dumps(failure))
                with mock.patch.object(loop.sp, "run", side_effect=execute), mock.patch.object(loop.time, "monotonic", side_effect=lambda: now[0]), mock.patch.object(loop.time, "sleep") as sleep, contextlib.redirect_stderr(io.StringIO()):
                    if persistent:
                        with self.assertRaisesRegex(loop.FidFailure, "changed-during-capture") as raised:
                            loop.fid(".", *args)
                        self.assertEqual(raised.exception.code, "repository-unavailable")
                        self.assertIn("repository changed during capture", str(raised.exception))
                    else:
                        self.assertEqual(loop.fid(".", *args), success["result"])
                    sleep.assert_not_called()
                self.assertEqual(len(calls), 2)
                self.assertEqual(calls[0], calls[1])
                self.assertEqual(tuple(calls[1][-len(args):]), args)

    def test_repository_capture_retry_hands_off_or_parks(self):
        for behavior in ("settles", "persistent"):
            with self.subTest(behavior=behavior):
                result, calls = self.run_loop("default-behind", usage="none", settings={"STUB_CAPTURE_FAILURE": behavior})
                commands = [c[2][1] for c in calls if c[0] == "fid"]
                checks = [c[2] for c in calls if c[0] == "fid" and c[2][1] == "check"]
                self.assertEqual(len(checks), 2, calls)
                self.assertEqual(checks[0][:-1], checks[1][:-1])
                self.assertNotEqual(checks[0][-1], checks[1][-1])
                if behavior == "settles":
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual(commands.count("handoff"), 1)
                    self.assertNotIn("park", commands)
                else:
                    self.assertNotEqual(result.returncode, 0, result.stdout)
                    self.assertNotIn("handoff", commands)
                    self.assertEqual(commands[-2:], ["park", "backup"])
                    park = next(c[2] for c in calls if c[0] == "fid" and c[2][1] == "park")
                    self.assertIn("--interrupted", park)
                    self.assertIn("changed-during-capture", park[park.index("--reason") + 1])
                    self.assertIn("changed-during-capture", result.stderr)

    def test_judge_role(self):
        result,calls=self.run_loop("judge",usage="none")
        self.assertEqual(result.returncode,0,result.stderr)
        claims=[c[2] for c in calls if c[0]=="fid" and "--claim" in c[2]]
        self.assertIn("agent:sol-judge",claims[0])
        pr_read = next(i for i, call in enumerate(calls) if call[0] == "gh")
        agent_launch = next(i for i, call in enumerate(calls) if call[0] == "agent")
        self.assertLess(pr_read, agent_launch)
        self.assertTrue(any(c[0]=="fid" and c[2][1:3]==["review","record"] for c in calls))
        recorded = next(c[2] for c in calls if c[0] == "review-input")
        self.assertEqual(recorded["profiles"], ["merge"])
        self.assertEqual(recorded["verdict"], "HOLD")
        self.assertEqual(recorded["reason"], "Required merge evidence is incomplete.")
        self.assertTrue(recorded["purpose"])
        self.assertTrue(recorded["verification"])
        self.assertEqual(recorded["findings"], [])
        self.assertNotIn("review attribution replaced:", result.stdout)
        self.assertFalse(any(c[0]=="fid" and c[2][1] in ("check","handoff","start","park") for c in calls))

    def test_claude_judge_wrapper_with_separate_review_settings(self):
        selected = {"actor": "agent:opus-judge", "model": "claude/claude-opus-5-6"}
        result, calls = self.run_loop("judge-missing-attribution", settings={
            "LOOP_JUDGE_ACTOR": selected["actor"],
            "LOOP_JUDGE_MODEL": selected["model"],
            "LOOP_JUDGE_COMMAND": "agent {model} {output_dir}",
            "LOOP_JUDGE_USAGE": "claude",
            "LOOP_SEPARATE_REVIEWER_ACTOR": "agent:sol-separate",
            "LOOP_SEPARATE_REVIEWER_MODEL": "openai/gpt-6.2-sol",
            "LOOP_SEPARATE_REVIEWER_COMMAND": "agent --json --separate -m {model}",
            "LOOP_SEPARATE_REVIEWER_USAGE": "codex",
        })
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("usage record failed", result.stderr)
        claim = next(c[2] for c in calls if c[0] == "fid" and "--claim" in c[2])
        self.assertIn(selected["actor"], claim)
        self.assertIn(selected["model"], claim)
        usage = [c[2] for c in calls if c[0] == "fid" and c[2][1:3] == ["usage", "record"]]
        self.assertEqual(len(usage), 1)
        self.assertEqual(usage[0][usage[0].index("--tool") + 1], "claude")
        self.assertEqual(usage[0][usage[0].index("--actor") + 1], selected["actor"])
        original = next(c[2] for c in calls if c[0] == "agent-review")
        self.assert_attribution_replacement(result, original["reviewer"], selected)
        expected = {**original, "reviewer": {**original["reviewer"], **selected}}
        self.assertEqual([c[2] for c in calls if c[0] == "review-input"], [expected])

    def test_judge_pr_failure(self):
        for scenario, diagnostic in (("judge-pr-failure", "PR snapshot unavailable"),
                                     ("judge-pr-invalid", "Expecting property name")):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario, usage="none")
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(diagnostic, result.stderr)
                self.assertTrue(any(c[0] == "gh" for c in calls))
                self.assertFalse(any(c[0] == "agent" for c in calls))
                self.assertFalse(any(c[0] == "fid" and c[2][1:3] == ["review", "record"] for c in calls))

    def test_judge_markdown_guidance(self):
        prompt = " ".join((SOURCE / "prompts/judge.md").read_text().split())
        for instruction in ("GitHub Markdown", "in every text field", "`backticks`", "whole diff", "MERGE", "HOLD", "shadow", "LOOP_REVIEW",
                            "context.pr", "GitHub is not reachable from your sandbox", "`work.target`",
                            "fid publishes your call immediately", "HOLD stops the run with your reason",
                            "fid seals your call until the person's first call"):
            with self.subTest(instruction=instruction):
                self.assertIn(instruction, prompt)

    def test_reviewer_markdown_guidance(self):
        prompt = " ".join((SOURCE / "prompts/reviewer.md").read_text().split())
        for instruction in ("GitHub Markdown", "in every text field", "commands, file paths, test names, flags, identifiers and literal output",
                            "`backticks`", "short Markdown list", "one command per item with its result", "concise evidence"):
            with self.subTest(instruction=instruction):
                self.assertIn(instruction, prompt)

    def test_builder_check_guidance(self):
        prompt = " ".join((SOURCE / "prompts/builder.md").read_text().split())
        for instruction in ('targeted tests only', 'go test -run', 'internal/journal', 'cmd/fid', 'internal/export',
                            'Never run full suites', 'after the last commit',
                            '"$LOOP_FID" --json check --hold "$LOOP_HOLD" --actor "$LOOP_ACTOR"',
                            '--idempotency-key "$LOOP_SESSION-check-<n>"', 'attempts from 1', 'repository-unavailable', 'changed-during-capture', 'retry the same check command once', "put fid's reason first in the report",
                            'fix, commit and run it again', "each check's name, outcome and last output line",
                            'When a command such as `fid check` is still running, wait for up to 5 minutes in a single call',
                            'The wait ends as soon as the command does',
                            'Repeat only if the command is still running when the wait ends', 'Avoid frequent short checks',
                            'outside the task', 'exit nonzero', 'live ledger', 'own hold', 'waiting park'):
            with self.subTest(instruction=instruction):
                self.assertIn(instruction, prompt)
        self.assertNotIn("Run the repository's required checks", prompt)

    def test_ordinary_fallback_stops_after_preapproval_appears(self):
        for scenario in ("ordinary-approval-after-status", "ordinary-approval-during-retry", "ordinary-approval-during-agent",
                         "ordinary-approval-during-review", "ordinary-approval-during-judge"):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario, usage="none")
                approval = next(i for i, call in enumerate(calls) if call[0] == "approval-recorded")
                self.assertFalse(any(call[0] == "fid" for call in calls[approval+1:]),
                                 "an unaccepted executable ran after pre-approval")
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("requires an accepted fid executable", result.stderr)
                if scenario == "ordinary-approval-during-retry":
                    self.assertIn("lock-unavailable; retrying", result.stderr)
                if scenario.startswith("ordinary-approval-during-") and scenario != "ordinary-approval-during-retry":
                    replies = [call[2] for call in calls if call[0] == "agent-fid-reply"]
                    self.assertEqual(len(replies), 2)
                    for reply in replies:
                        self.assertNotEqual(reply["exit"], 0)
                        self.assertIn("requires an accepted fid executable", reply["stderr"])

    def test_builder_fid_default(self):
        result, calls = self.run_loop("answer-before-check", usage="none", default_fid=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("check-probe-stopped", result.stderr)
        self.assertTrue(any(c[0] == "fid" and c[2][1] == "check" for c in calls))

    def test_show_check_contract_guards(self):
        check = {"name": "test", "required": True, "satisfied": False}
        for missing in ("checks", "name", "required", "satisfied"):
            with self.subTest(missing=missing):
                result = {"issue": None, "handoff": None, "checks": [dict(check)]}
                if missing == "checks": del result[missing]
                else: del result["checks"][0][missing]
                reply = {"contract_version": "fid-cli.v2", "operation": "issue.show", "ok": True, "result": result}
                with mock.patch.object(loop.sp, "run", return_value=subprocess.CompletedProcess([], 0, json.dumps(reply), "")):
                    with self.assertRaisesRegex(RuntimeError, missing):
                        loop.fid(".", "show", "FID-123abc")

    def test_resume_answer_actor_is_optional(self):
        fixture = SOURCE.parent / "cmd/fid/testdata/waiting/resume.json"
        for claim in (False, True):
            for actor in (None, "human:mark", "agent:orchestrator"):
                with self.subTest(claim=claim, actor=actor):
                    reply = json.loads(fixture.read_text())
                    answer = reply["result"]["answer"]
                    if actor is None:
                        del answer["actor"]
                    else:
                        answer["actor"] = actor
                    args = ("next",)
                    if claim:
                        reply["operation"] = "next.claim"
                        reply["result"]["hold"] = {"id": "HLD-123abc", "model": "openai/test"}
                        args += ("--claim", "--actor", "agent:builder", "--model", "openai/test")
                    with mock.patch.object(loop.sp, "run", return_value=subprocess.CompletedProcess([], 0, json.dumps(reply), "")):
                        work = loop.fid(".", *args)
                    self.assertEqual(work["kind"], "resume")
                    self.assertEqual(work["answer"], answer)

    def test_codex_usage_requires_json_at_startup(self):
        for role in ("BUILDER", "REVIEWER", "JUDGE", "SEPARATE_REVIEWER"):
            for usage in ("codex", None):
                for command in ("--json", "agent", "agent --json=false", "agent --json-output", 'agent "text --json"'):
                    with self.subTest(role=role, usage=usage, command=command):
                        result, calls = self.run_loop("none", settings={
                            "LOOP_" + role + "_COMMAND": command,
                            "LOOP_" + role + "_USAGE": usage})
                        self.assertNotEqual(result.returncode, 0, result.stdout)
                        self.assertIn("loop stopped:", result.stderr)
                        self.assertIn("LOOP_" + role + "_COMMAND", result.stderr)
                        self.assertIn("LOOP_" + role + "_USAGE=codex", result.stderr)
                        self.assertIn("--json", result.stderr)
                        self.assertEqual(calls, [], "invalid settings must fail before fid, gh or agents run")

    def test_agent_usage_configuration_accepts_valid_commands(self):
        for role in ("BUILDER", "REVIEWER", "JUDGE", "SEPARATE_REVIEWER"):
            for usage, command in (("codex", None), (None, None), ("codex", 'agent "--json"'),
                                   ("none", "agent"), ("claude", "agent --output-format json")):
                with self.subTest(role=role, usage=usage, command=command):
                    result, calls = self.run_loop("none", settings={
                        "LOOP_" + role + "_COMMAND": command,
                        "LOOP_" + role + "_USAGE": usage})
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertTrue(any(c[0] == "fid" and c[2][1] == "next" for c in calls))

    def test_empty_agent_commands_refused_at_startup(self):
        for role in ("BUILDER", "REVIEWER", "JUDGE", "SEPARATE_REVIEWER"):
            for usage in ("codex", "claude", "none"):
                for command in ("", " \t\n", "''"):
                    with self.subTest(role=role, usage=usage, command=command):
                        setting = "LOOP_" + role + "_COMMAND"
                        result, calls = self.run_loop("none", settings={setting: command, "LOOP_" + role + "_USAGE": usage})
                        self.assertNotEqual(result.returncode, 0, result.stdout)
                        self.assertIn(setting + " must name an executable", result.stderr)
                        self.assertEqual(calls, [], "empty commands must fail before fid, gh or agents run")

    def run_loop(self, scenario, usage="codex", version_failure=False, usage_failure=False, default_fid=False, settings=None, held_model=None, review_text=None, inspect_runs=None, kept_build=False, disk_free=None, disk_after=()):
        with tempfile.TemporaryDirectory(prefix="fid-loop-selftest-") as tmp:
            root = Path(tmp) / "build"
            root.mkdir()
            git_env = isolated_env(root)
            subprocess.run(["git", "init", "-q", "--template=", "-b", "main", str(root)], env=git_env, check=True)
            install_role_prompts(root)
            journal = root / ".git/fid/journal"
            journal.mkdir(parents=True)
            (journal / "2026-12-26.jsonl").write_text('{"event_type":"project.initialized"}\n')
            subprocess.run(["git", "-C", str(root), "add", "loops/prompts"], env=git_env, check=True)
            subprocess.run(["git", "-C", str(root), "-c", "user.name=fid test", "-c", "user.email=fid@example.test",
                            "commit", "-qm", "fixture"], env=git_env, check=True)
            subprocess.run(["git", "-C", str(root), "update-ref", "refs/remotes/origin/main", "HEAD"], env=git_env, check=True)
            subprocess.run(["git", "-C", str(root), "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main"], env=git_env, check=True)
            if kept_build:
                kept = Path(tmp) / "kept build"
                subprocess.run(["git", "-C", str(root), "worktree", "add", "--detach", str(kept), "HEAD"], env=git_env, check=True, capture_output=True)
                (Path(tmp) / "kept alias").symlink_to(kept, target_is_directory=True)
            if scenario.startswith(("merge-", "default-behind", "ci-return", "unchanged-rework")):
                base = subprocess.check_output(["git", "-C", str(root), "rev-parse", "HEAD"], env=git_env, text=True).strip()
                (root / ".git/base").write_text(base)
                for key, value in (("user.name", "fid test"), ("user.email", "fid@example.test")):
                    subprocess.run(["git", "-C", str(root), "config", key, value], env=git_env, check=True)
                if scenario == "merge-default-moved" or scenario.startswith("default-behind"):
                    (root / "default.txt").write_text("New default commit\n")
                    subprocess.run(["git", "-C", str(root), "add", "default.txt"], env=git_env, check=True)
                    subprocess.run(["git", "-C", str(root), "commit", "-qm", "default update"], env=git_env, check=True)
                remote = Path(tmp) / "remote.git"
                subprocess.run(["git", "clone", "--bare", "-q", str(root), str(remote)], env=git_env, check=True)
                subprocess.run(["git", "-C", str(root), "remote", "add", "origin", str(remote)], env=git_env, check=True)
                if scenario.startswith(("default-behind", "unchanged-rework")):
                    subprocess.run(["git", "-C", str(root), "update-ref", "refs/remotes/origin/main", "HEAD"], env=git_env, check=True)
                subprocess.run(["git", "-C", str(root), "switch", "-qc", "reset-test-task", base], env=git_env, check=True)
                (root / "task.txt").write_text("Task commit\n")
                subprocess.run(["git", "-C", str(root), "add", "task.txt"], env=git_env, check=True)
                subprocess.run(["git", "-C", str(root), "commit", "-qm", "feat: task"], env=git_env, check=True)
            if scenario in ANSWER_SCENARIOS:
                subprocess.run(["git", "-C", str(root), "switch", "-qc", "reset-test-task"], env=git_env, check=True)
                for key, value in (("user.name", "fid test"), ("user.email", "fid@example.test")):
                    subprocess.run(["git", "-C", str(root), "config", key, value], env=git_env, check=True)
            if scenario in ANSWER_SCENARIOS or scenario.startswith("unchanged-rework"):
                (root / ".git/prior-head").write_text(subprocess.check_output(["git", "-C", str(root), "rev-parse", "HEAD"], env=git_env, text=True).strip())
            bin_dir = Path(tmp) / "stubs"
            bin_dir.mkdir()
            if review_text is not None:
                (root / ".git" / "stub-review.json").write_bytes(review_text.encode("utf-8"))
            if scenario in HEARTBEAT_SCENARIOS:
                for name in ("agent-ready", "renewing", "agent-exit"):
                    os.mkfifo(root / ".git" / name)
            names = ("fid", "gh", "agent", "codex", "claude")
            if scenario.startswith(("merge-", "default-behind", "ci-return", "unchanged-rework")): names += ("git",)
            for name in names:
                script = bin_dir / name
                script.write_text('#!/bin/sh\nexec ' + shlex.join([sys.executable, str(STUB_SOURCE), name]) + ' "$@"\n')
                script.chmod(0o700)
            env = {**git_env, "PATH": str(bin_dir) + os.pathsep + os.environ["PATH"],
                   "STUB_ROOT": str(root / ".git"),
                   "STUB_GIT": shutil.which("git"),
                   "LOOP_JUDGE_ACTOR": "agent:sol-judge", "LOOP_JUDGE_MODEL": "openai/gpt-6.1-sol",
                   "LOOP_BUILDER_USAGE": usage, "LOOP_REVIEWER_USAGE": usage, "LOOP_JUDGE_USAGE": "none",
                   "STUB_VERSION_FAILURE": str(int(version_failure)), "STUB_USAGE_FAILURE": str(int(usage_failure)), "STUB_SCENARIO": scenario, "LOOP_FID": str(bin_dir / "fid"),
                   "LOOP_BUILDER_COMMAND": shlex.join([str(bin_dir / "agent"), "--json"]), "LOOP_REVIEWER_COMMAND": shlex.join([str(bin_dir / "agent"), "--json"]), "LOOP_JUDGE_COMMAND": shlex.join([str(bin_dir / "agent"), "--json"]),
                   "LOOP_GH_REPO": "test/project", "XDG_CONFIG_HOME": str(root / "config")}
            env["LOOP_EPIC"] = ""
            if default_fid:
                del env["LOOP_FID"]
            if scenario == "same-actors":
                env["LOOP_REVIEWER_ACTOR"] = env["LOOP_BUILDER_ACTOR"] = "agent:same"
            if scenario == "epic":
                env["LOOP_EPIC"] = "FID-abcdef"
            if scenario in ("epic-verify", "ready-scoped"):
                env["LOOP_EPIC"] = "FID-epic"
            for key, value in (settings or {}).items():
                if value is None:
                    env.pop(key, None)
                else:
                    env[key] = value
            if scenario.startswith("review-held-") or scenario == "judge-held":
                stream = "judge" if scenario == "judge-held" else scenario.removeprefix("review-held-")
                role = "JUDGE" if stream == "judge" else "REVIEWER"
                actor = env.get("LOOP_" + role + "_ACTOR", "agent:sol-" + role.lower())
                model = env.get("LOOP_" + role + "_MODEL", "openai/gpt-6.1-sol")
                if stream == "separate":
                    actor = env.get("LOOP_SEPARATE_REVIEWER_ACTOR", actor)
                    model = env.get("LOOP_SEPARATE_REVIEWER_MODEL", model)
                (root / ".git/RCL-held").write_text(json.dumps({"actor": actor, "model": model if held_model is None else held_model, "stream": stream, "hold": "RCL-held"}))
            # The Go test/check owns the watchdog for the whole self-test.
            # A per-scenario wall-clock budget flakes when other work uses CPU.
            command = [sys.executable, "-E", "-s", str(SOURCE / "loop.py")]
            if disk_free is not None:
                # Inject observations explicitly in the loop process. The
                # production interpreter ignores PYTHONPATH, and the builder
                # guard asks this process to observe disk space.
                env["STUB_DISK_FREE"] = json.dumps(disk_free)
                env["STUB_DISK_AFTER"] = json.dumps(disk_after)
                observer = bin_dir / "disk_observer.py"
                observer.write_text(r"""
import errno, json, os
from pathlib import Path

# Once a guard observes a full filesystem, refuse new writes to the
# run directory in that process. A failed creation leaves no marker;
# a failed write may leave an empty one. Stub bookkeeping still works.
failure = os.getenv("STUB_DISK_STOP_FAILURE")
depleted = False
root = Path(os.environ["STUB_ROOT"])
runs = root / "fid-loop/runs"
if failure:
    original_open = Path.open
    def open_path(self, mode="r", *args, **kwargs):
        if depleted and self.is_relative_to(runs) and any(flag in mode for flag in "wax+"):
            if failure == "write" and mode == "w":
                original_open(self, mode, *args, **kwargs).close()
            raise OSError(errno.ENOSPC, os.strerror(errno.ENOSPC), self)
        return original_open(self, mode, *args, **kwargs)
    Path.open = open_path

free = json.loads(os.environ["STUB_DISK_FREE"])
changes = json.loads(os.environ["STUB_DISK_AFTER"])
log = root / "calls"
def statvfs(path):
    global depleted
    calls = [json.loads(line) for line in log.read_text().splitlines()] if log.exists() else []
    readings = free
    for name, prefix, updated in changes:
        if any(c[0] == name and (not prefix or c[2][:len(prefix)] == prefix) for c in calls):
            readings = updated
    available = readings[os.fspath(path)]
    depleted = available == 0
    with log.open("a") as stream:
        stream.write(json.dumps(["disk-probe", str(Path.cwd()), [os.fspath(path)]]) + "\n")
    if available is None:
        raise PermissionError("stub access denied")
    # POSIX statvfs result: block size and fragment size differ, and
    # root-only free blocks must not count as available to this user.
    return os.statvfs_result((8192, 4096, 2000 * 2**30 // 4096,
                              1000 * 2**30 // 4096, available // 4096,
                              2000, 1000, 1000, 0, 255))

os.statvfs = statvfs
""")
                harness = ("import runpy, sys; observer, script, source = sys.argv[1:]; "
                           "runpy.run_path(observer); sys.argv = [script]; sys.path.insert(0, source); "
                           "runpy.run_path(script, run_name='__main__')")
                command = [sys.executable, "-E", "-s", "-c", harness,
                           str(observer), str(SOURCE / "loop.py"), str(SOURCE)]
            result = subprocess.run(command, cwd=root, env=env, capture_output=True, text=True)
            calls_path = root / ".git" / "calls"
            calls = [json.loads(line) for line in calls_path.read_text().splitlines()] if calls_path.exists() else []
            if inspect_runs:
                inspect_runs(root / ".git" / "fid-loop" / "runs")
            return result, calls

    def test_merge_attempt_replies(self):
        commit = "b" * 40
        success = {"merged": True, "message": "Pull Request successfully merged", "sha": commit}

        def response(code, reply):
            return f"HTTP/2.0 {code} Status\n\n" + json.dumps(reply)

        cases = [("success", response(200, success), "merged", commit)]
        cases += [(f"HTTP {code}", response(code, success), "refused", "")
                  for code in (403, 404, 405, 409, 422)]
        cases += [(f"HTTP {code}", response(code, success), "unknown", "")
                  for code in (201, 401, 429, 500, 502)]
        for field, changes in (
            ("merged", [(False, "refused"), (1, "unknown"), ("true", "unknown"), (None, "unknown")]),
            ("message", [("Pull Request is already merged", "refused"), ("Merge queued", "unknown"),
                         ("", "unknown"), (None, "unknown"), (7, "unknown")]),
            ("sha", [("", "unknown"), ("b" * 39, "unknown"), ("B" * 40, "unknown"),
                     ("g" * 40, "unknown"), (None, "unknown"), (7, "unknown")]),
        ):
            missing = {key: value for key, value in success.items() if key != field}
            cases.append((f"missing {field}", response(200, missing), "unknown", ""))
            cases.extend((f"{field}={value!r}", response(200, {**success, field: value}), outcome, "")
                         for value, outcome in changes)
        cases += [
            ("no status line", json.dumps(success), "unknown", ""),
            ("empty reply", "", "unknown", ""),
            ("malformed body", "HTTP/2.0 200 OK\n\n{bad-json", "unknown", ""),
            ("non-object body", response(200, []), "unknown", ""),
        ]
        cases += [(error.__name__, error("lost reply"), "unknown", "")
                  for error in (RuntimeError, ValueError, TypeError, AttributeError, OSError)]
        for name, reply, outcome, sha in cases:
            with self.subTest(name=name):
                run = mock.Mock(side_effect=reply) if isinstance(reply, Exception) else mock.Mock(return_value=reply)
                got_outcome, got_sha, detail = attempt_merge("unused", "test/project", 17, "a" * 40, run)
                self.assertEqual((got_outcome, got_sha), (outcome, sha))
                run.assert_called_once()
                self.assertIsInstance(detail, str)

    def test_merge_attempt_receipts(self):
        for scenario, outcome in (("merge-standard", "merged"), ("merge-failed", "refused"),
                                  ("merge-head-race", "refused"), ("merge-lost-reply", "unknown"),
                                  ("merge-server-error", "unknown"),
                                  ("merge-already-merged", "refused"), ("merge-bad-merge-reply", "unknown"),
                                  ("merge-missing-message", "unknown")):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario, usage="none")
                self.assertEqual(result.returncode, 0, result.stderr)
                records = [c for c in calls if c[0] == "fid" and c[2][1:3] == ["merge", "record"]]
                endings = [c for c in calls if c[0] == "fid" and c[2][1:3] == ["merge", "finish"]]
                merges = [i for i, c in enumerate(calls) if c[0] == "gh" and c[2][:2] == ["api", "repos/test/project/pulls/17/merge"]]
                self.assertGreaterEqual(len(records), 1, result.stdout)
                self.assertEqual(len(endings), len(records), result.stdout)
                self.assertEqual(len(merges), len(records), result.stdout)
                keys = [c[2][c[2].index("--attempt") + 1] for c in records]
                self.assertEqual(len(set(keys)), len(keys))
                for key, record, merge, ending in zip(keys, records, merges, endings):
                    args = ending[2]
                    self.assertLess(calls.index(record), merge)
                    self.assertLess(merge, calls.index(ending))
                    self.assertEqual(args[3], "AMI-" + key[:6])
                    self.assertEqual(args[args.index("--outcome") + 1], outcome)
                    self.assertEqual("--merge-commit" in args, outcome == "merged")
                    if outcome == "merged":
                        self.assertEqual(args[args.index("--merge-commit") + 1], "b" * 40)
                self.assertEqual("merged automatically" in result.stdout, outcome == "merged")

    def test_automatic_merges(self):
        for scenario in ("merge-standard", "merge-routine", "merge-skipped-success", "merge-status-success"):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario, usage="none")
                self.assertEqual(result.returncode, 0, result.stderr)
                records = [c for c in calls if c[0] == "fid" and c[2][1:3] == ["merge", "record"]]
                merges = [c for c in calls if c[0] == "gh" and c[2][:2] == ["api", "repos/test/project/pulls/17/merge"]]
                self.assertEqual(len(records), 1, result.stdout + result.stderr)
                self.assertEqual(len(merges), 1, result.stdout + result.stderr)
                record, merge = records[0], merges[0]
                head = record[2][record[2].index("--head") + 1]
                self.assertEqual(merge[2], ["api", "repos/test/project/pulls/17/merge", "--hostname", "github.com", "--method", "PUT", "--include",
                                            "--raw-field", f"sha={head}", "--raw-field", "merge_method=merge"])
                self.assertEqual(record[2][:-1], ["--json", "merge", "record", "FID-123abc", "--handoff", "HOF-123abc",
                                             "--head", head, "--actor", "agent:sol-builder", "--attempt"])
                self.assertRegex(record[2][-1], r"^[0-9a-f]{32}$")
                fetch = next(c for c in calls if c[0] == "git" and c[2][:1] == ["fetch"])
                self.assertLess(calls.index(fetch), calls.index(record))
                self.assertLess(calls.index(record), calls.index(merge))
                self.assertIn("merged automatically", result.stdout)
                apis = [c[2] for c in calls if c[0] == "gh" and c[2][:1] == ["api"] and "/commits/" in c[2][1]]
                self.assertTrue(apis)
                self.assertTrue(all(head in a[1] and "--paginate" in a and "--slurp" in a for a in apis))

    def test_fid_workflow_checks_allow_automatic_merges(self):
        workflow = (SOURCE.parent / ".github/workflows/ci.yml").read_text()
        jobs = dict(re.findall(r"^  (\w+):\n(.*?)(?=^  \w+:\n|\Z)", workflow.split("\njobs:\n", 1)[1], re.M | re.S))
        shards = json.loads(re.search(r"^        shard: (\[.*\])$", jobs["tests"], re.M)[1])
        names = [job for job in jobs if job != "tests"] + [f"tests ({shard})" for shard in shards]
        reuse_condition = re.search(r"^    if: (.+)$", jobs["reuse"], re.M)[1]
        reuse_passes = workflow_runs(reuse_condition, "pull_request")
        checks = [{"name": name, "conclusion": "success" if name != "reuse" or reuse_passes else "skipped"}
                  for name in names]
        for lane, quality in (("routine", "success"), ("standard", "success"),
                              ("routine", "skipped"), ("standard", "skipped")):
            with self.subTest(lane=lane, quality=quality):
                reported = [{**check, "conclusion": quality} if check["name"] == "quality" else check for check in checks]
                result, calls = self.run_loop("merge-" + lane, usage="none",
                                              settings={"STUB_CHECK_RUNS": json.dumps(reported)})
                records = [c for c in calls if c[0] == "fid" and c[2][1:3] == ["merge", "record"]]
                merges = [c for c in calls if c[0] == "gh" and c[2][:2] == ["api", "repos/test/project/pulls/17/merge"]]
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(len(records), int(quality == "success"), result.stdout + result.stderr)
                self.assertEqual(len(merges), int(quality == "success"), result.stdout + result.stderr)
                if quality != "success":
                    self.assertIn("GitHub check quality: skipped", result.stdout)
                    continue
                head = records[0][2][records[0][2].index("--head") + 1]
                self.assertEqual(merges[0][2], ["api", "repos/test/project/pulls/17/merge", "--hostname", "github.com", "--method", "PUT", "--include",
                                               "--raw-field", f"sha={head}", "--raw-field", "merge_method=merge"])

    def test_fid_workflow_reuse_lookup_only_runs_on_pushes(self):
        workflow = (SOURCE.parent / ".github/workflows/ci.yml").read_text()
        reuse = re.search(r"^  reuse:\n(.*?)(?=^  \w+:\n)", workflow, re.M | re.S)[1]
        job_condition = re.search(r"^    if: (.+)$", reuse, re.M)[1]
        self.assertFalse(workflow_runs(job_condition, "pull_request", draft=True))
        self.assertTrue(workflow_runs(job_condition, "push"))
        steps = re.split(r"^      - name: ", reuse, flags=re.M)[1:]
        lookup = next(step for step in steps if "ci_tests.py reuse" in step)
        condition = re.search(r"^        if: (.+)$", lookup, re.M)
        self.assertIsNotNone(condition, "reuse lookup needs its own push guard")
        self.assertTrue(workflow_runs(condition[1], "push"))
        self.assertFalse(workflow_runs(condition[1], "pull_request"))
        self.assertFalse(workflow_runs(condition[1], "pull_request", draft=True, head="epic/FID-123abc"))

    def test_epic_draft_runs_every_ci_job_on_each_push(self):
        workflow = (SOURCE.parent / ".github/workflows/ci.yml").read_text()
        trigger = re.search(r"(?m)^  pull_request:\n    types: \[([^\]\n]+)\]$", workflow)
        self.assertIsNotNone(trigger, "pull requests must trigger CI")
        events = {event.strip() for event in trigger[1].split(",")}
        self.assertIn("opened", events, "opening a draft pull request must trigger CI")
        self.assertIn("synchronize", events, "pushes to open pull requests must trigger CI")
        jobs = dict(re.findall(r"^  (\w+):\n(.*?)(?=^  \w+:\n|\Z)", workflow.split("\njobs:\n", 1)[1], re.M | re.S))
        self.assertEqual(set(jobs), {"reuse", "checks", "tests", "quality"})
        self.assertEqual(json.loads(re.search(r"^        shard: (\[.*\])$", jobs["tests"], re.M)[1]), [0, 1, 2, 3])
        all_jobs = set(jobs)
        guards = {}
        for job, body in jobs.items():
            guard = re.search(r"(?m)^    if: (.+)((?:\n      .+)*)", body)
            guards[job] = " ".join((guard[2] if guard[1] == ">-" else guard[1]).split())
        cases = [
            ("epic draft", "pull_request", True, "epic/FID-123abc", "main", "", all_jobs),
            ("nested epic draft", "pull_request", True, "epic/team/FID-123abc", "main", "", all_jobs),
            ("ordinary draft", "pull_request", True, "task/FID-123abc", "main", "", set()),
            ("similar branch", "pull_request", True, "epic-work/FID-123abc", "main", "", set()),
            ("wrong base", "pull_request", True, "epic/FID-123abc", "epic/other", "", set()),
            ("task draft into epic", "pull_request", True, "task/FID-123abc", "epic/other", "", set()),
            ("ready task into epic", "pull_request", False, "task/FID-123abc", "epic/other", "", all_jobs),
            ("ready task", "pull_request", False, "task/FID-123abc", "main", "", all_jobs),
            ("main full run", "push", False, "", "", "", all_jobs),
            ("main reuse", "push", False, "", "", "https://example.test/run/1", {"reuse", "quality"}),
        ]
        for name, event, draft, head, base, reused_run, expected in cases:
            with self.subTest(name=name):
                actual = set()
                for job, condition in guards.items():
                    if workflow_runs(condition, event, draft, head=head, base=base, reused_run=reused_run,
                                     reuse_result="success" if "reuse" in actual else "skipped"):
                        actual.add(job)
                self.assertEqual(actual, expected)
        for job in ("checks", "tests", "quality"):
            with self.subTest(cancelled=job):
                self.assertEqual(workflow_runs(guards[job], "pull_request", True, head="epic/FID-123abc",
                                               cancelled=True, success=False), job == "quality")

    def test_epic_required_checks_must_all_succeed(self):
        # The same GitHub check reader can require all six check names for an
        # epic. GitHub counts skipped jobs as passing a branch rule, fid cannot.
        required = ["checks", "tests (0)", "tests (1)", "tests (2)", "tests (3)", "quality"]
        head = "a" * 40
        with tempfile.TemporaryDirectory(prefix="fid-epic-ci-") as root:
            for omitted in (None, *required):
                for conclusion in ("skipped", "missing") if omitted else ("success",):
                    with self.subTest(check=omitted, conclusion=conclusion):
                        checks = [{"name": name, "id": index, "head_sha": head, "status": "completed",
                                   "completed_at": "2026-12-26T12:00:00Z",
                                   "conclusion": conclusion if name == omitted else "success"}
                                  for index, name in enumerate(required) if name != omitted or conclusion != "missing"]

                        def run(cwd, *args):
                            self.assertEqual(cwd, root)
                            self.assertEqual(args[:2], ("gh", "api"))
                            if args[2].startswith(f"repos/practice/project/commits/{head}/check-runs?"):
                                return json.dumps([{"check_runs": checks}])
                            self.assertTrue(args[2].startswith(f"repos/practice/project/commits/{head}/status?"))
                            return json.dumps([{"sha": head, "statuses": []}])

                        if omitted:
                            with self.assertRaisesRegex(RuntimeError, re.escape(omitted)):
                                github_checks(root, head, required, run, "practice/project")
                        else:
                            github_checks(root, head, required, run, "practice/project")

    def test_draft_and_ready_checks_on_same_head(self):
        # PR #257, draft run 50914326722 and ready run 50917099276
        # (RND-266eb4-1): the skipped matrix is plain "tests", not a shard.
        # Preserve names/conclusions; normalize IDs, times and the isolated head.
        draft = [{"name": name, "conclusion": "skipped", "completed_at": "2026-12-21T21:00:00Z"}
                 for name in ("reuse", "checks", "tests", "quality")]
        ready = [{"name": name, "conclusion": "success", "completed_at": "2026-12-21T22:46:56Z"}
                 for name in ("reuse", "checks", "tests (0)", "tests (1)", "tests (2)", "tests (3)", "quality")]
        cases = [("passed", None, {}, True), ("required-missing", "quality", None, False)]
        for name in ("quality", "checks"):
            for conclusion in ("skipped", "failure", "cancelled", "timed_out", "action_required", "neutral", "stale"):
                cases.append((name + "-" + conclusion, name, {"conclusion": conclusion},
                              name == "checks" and conclusion == "skipped"))
            for status in ("queued", "in_progress"):
                cases.append((name + "-" + status, name,
                              {"status": status, "conclusion": None, "completed_at": None}, False))
        for lane in ("routine", "standard"):
            for case, name, update, allowed in cases:
                with self.subTest(lane=lane, case=case):
                    # Put the older run last; result order
                    # must not allow it to replace the ready run's result.
                    reported = [{**check, **(update if check["name"] == name else {})}
                                for check in ready if check["name"] != name or update is not None]
                    reported += [check for check in draft if check["name"] != name or update is not None]
                    result, calls = self.run_loop("merge-" + lane, usage="none",
                                                  settings={"STUB_CHECK_RUNS": json.dumps(reported)})
                    records = [c for c in calls if c[0] == "fid" and c[2][1:3] == ["merge", "record"]]
                    merges = [c for c in calls if c[0] == "gh" and c[2][:2] == ["api", "repos/test/project/pulls/17/merge"]]
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual(len(records), int(allowed), result.stdout + result.stderr)
                    self.assertEqual(len(merges), int(allowed), result.stdout + result.stderr)
                    if not allowed:
                        self.assertIn("GitHub check", result.stdout)
                        self.assertIn(name, result.stdout)
                        self.assertNotIn("merged automatically", result.stdout)
                        continue
                    head = records[0][2][records[0][2].index("--head") + 1]
                    self.assertEqual(merges[0][2], ["api", "repos/test/project/pulls/17/merge", "--hostname", "github.com", "--method", "PUT", "--include",
                                                   "--raw-field", f"sha={head}", "--raw-field", "merge_method=merge"])
                    self.assertLess(calls.index(records[0]), calls.index(merges[0]))
                    self.assertIn("merged automatically", result.stdout)

    def test_automatic_merge_refusals(self):
        cases = [("merge-" + reason, reason) for reason in MERGE_MISSING]
        cases += [("merge-" + scenario, diagnostic) for scenario, diagnostic in (
            ("no-readiness", "readiness"), ("assured-ready", "assured"), ("empty-checks", "github-checks-not-configured"),
            ("head-moved", "head"), ("handoff-moved", "head"), ("red", "quality"),
            ("pending", "quality"), ("queued", "quality"), ("missing-check", "quality"),
            ("skipped", "quality"), ("neutral", "quality"), ("cancelled", "quality"), ("timed-out", "quality"),
            ("later-failure", "quality"), ("later-skipped", "quality"), ("earlier-pending", "quality"),
            ("extra-red", "extra"), ("status-red", "legacy"), ("status-pending", "legacy"),
            ("wrong-check-head", "head"), ("closed", "OPEN"), ("api-failed", "API unavailable"),
            ("pr-failed", "PR unavailable"), ("pr-invalid", "Expecting"), ("missing-second", "security"),
            ("api-invalid", "GitHub"), ("fetch-failed", "fetch unavailable"), ("default-moved", "base-not-current"),
            ("record-refused", "merge-not-ready"), ("failed", "merge failed"), ("head-race", "head changed"))]
        for scenario, diagnostic in cases:
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario, usage="none")
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn(diagnostic, result.stdout)
                self.assertIn("Mark", result.stdout)
                records = [c for c in calls if c[0] == "fid" and c[2][1:3] == ["merge", "record"]]
                merges = [c for c in calls if c[0] == "gh" and c[2][:2] == ["api", "repos/test/project/pulls/17/merge"]]
                self.assertEqual(bool(records), scenario in ("merge-record-refused", "merge-failed", "merge-head-race"))
                self.assertEqual(bool(merges), scenario in ("merge-failed", "merge-head-race"))
                self.assertNotIn("merged automatically", result.stdout)

    def test_ci_observation_requires_current_failed_job_on_same_open_head(self):
        head = "a" * 40
        repo = "test/project"
        link = f"https://github.com/{repo}/actions/runs/123/job/456"
        candidate = {"pr": f"https://github.com/{repo}/pull/17", "head": head, "required_checks": ["quality"]}
        check = {"id": 42, "name": "quality", "head_sha": head, "status": "completed", "conclusion": "failure",
                 "completed_at": "2026-12-28T08:00:00Z", "details_url": link}
        pr = {"number": 17, "html_url": candidate["pr"], "state": "open", "head": {"sha": head}}
        workflow = {"id": 123, "head_sha": head, "run_attempt": 2}
        job = {"id": 456, "run_id": 123, "head_sha": head, "name": "quality", "status": "completed",
               "conclusion": "failure", "check_run_url": f"https://api.github.com/repos/{repo}/check-runs/42"}
        later = {**check, "id": 43, "completed_at": "2026-12-28T09:00:00Z"}
        good = {"pr": pr, "checks": [check], "workflow": workflow, "jobs": [job]}
        cases = [
            ("failed", good, good, True),
            ("missing", {**good, "checks": []}, good, False),
            ("unrequired", {**good, "checks": [{**check, "name": "optional"}]}, good, False),
            ("other head", {**good, "checks": [{**check, "head_sha": "b" * 40}]}, good, False),
            ("stale failure", {**good, "checks": [{**later, "conclusion": "success"}, check]}, good, False),
            ("new run unfinished", {**good, "checks": [check, {**later, "status": "queued", "completed_at": None}]}, good, False),
            ("old attempt", {**good, "jobs": []}, good, False),
            ("different job", {**good, "jobs": [{**job, "check_run_url": f"https://api.github.com/repos/{repo}/check-runs/41"}]}, good, False),
            ("wrong workflow head", {**good, "workflow": {**workflow, "head_sha": "b" * 40}}, good, False),
            ("wrong job head", {**good, "jobs": [{**job, "head_sha": "b" * 40}]}, good, False),
            ("head changed at confirmation", good, {**good, "pr": {**pr, "head": {"sha": "b" * 40}}}, False),
            ("PR closed at confirmation", good, {**good, "pr": {**pr, "state": "closed"}}, False),
            ("different PR", {**good, "pr": {**pr, "number": 18}}, good, False),
            ("green at confirmation", good, {**good, "checks": [{**later, "conclusion": "success"}, check]}, False),
            ("job running at confirmation", good, {**good, "jobs": [{**job, "status": "in_progress"}]}, False),
            ("job cancelled at confirmation", good, {**good, "jobs": [{**job, "conclusion": "cancelled"}]}, False),
            ("rerun at confirmation", good, {**good, "workflow": {**workflow, "run_attempt": 3}, "jobs": []}, False),
            ("attempt changed at confirmation", good, {**good, "workflow": {**workflow, "run_attempt": 3}}, False),
        ]
        for conclusion in ("cancelled", "skipped", "neutral", "timed_out", "success"):
            cases.append((conclusion, {**good, "checks": [{**check, "conclusion": conclusion}]}, good, False))
        for name, first, second, want in cases:
            with self.subTest(name=name):
                snapshots = iter((first, second))
                current = None
                def gh(_cwd, *args):
                    nonlocal current
                    self.assertIn("--hostname", args)
                    self.assertEqual(args[args.index("--hostname") + 1], "github.com")
                    endpoint = args[2]
                    if endpoint == f"repos/{repo}/pulls/17":
                        current = next(snapshots)
                        return json.dumps(current["pr"])
                    if endpoint == f"repos/{repo}/commits/{head}/check-runs?filter=all&per_page=100":
                        # Latest results need not appear on the last page.
                        return json.dumps([{"check_runs": [c]} for c in current["checks"]])
                    if endpoint == f"repos/{repo}/actions/runs/123":
                        return json.dumps(current["workflow"])
                    if endpoint == f"repos/{repo}/actions/runs/123/attempts/{current['workflow']['run_attempt']}/jobs?per_page=100":
                        return json.dumps([{"jobs": current["jobs"]}])
                    self.fail(f"unexpected GH endpoint {endpoint}")
                result = required_ci_failures(None, candidate, gh, repo)
                if want:
                    self.assertEqual(result, [{"check": "quality", "run_id": 123, "attempt": 2, "url": link, "check_run_id": 42}])
                else:
                    self.assertEqual(result, [])

    def test_ci_return_keeps_verified_failure_when_another_lookup_fails(self):
        repo, head = "test/project", "a" * 40
        pr = f"https://github.com/{repo}/pull/17"
        candidate = {"task_id": "FID-123abc", "epic_id": None, "handoff_id": "HOF-123abc",
                     "pr": pr, "head": head}
        pr_endpoint = f"repos/{repo}/pulls/17"
        checks_endpoint = f"repos/{repo}/commits/{head}/check-runs?filter=all&per_page=100"
        replies = {pr_endpoint: {"number": 17, "html_url": pr, "state": "open", "head": {"sha": head}}}
        checks = []
        for name, run_id, job_id, check_id in (("quality", 123, 456, 42), ("security", 124, 457, 43)):
            endpoint = f"repos/{repo}/actions/runs/{run_id}"
            link = f"https://github.com/{repo}/actions/runs/{run_id}/job/{job_id}"
            if name == "security":
                link = f"https://github.com/{repo}/runs/{job_id}"
            checks.append({"id": check_id, "name": name, "head_sha": head, "status": "completed",
                           "conclusion": "failure", "completed_at": "2026-12-28T08:00:00Z", "details_url": link})
            job = {"id": job_id, "run_id": run_id, "head_sha": head, "name": name, "status": "completed",
                   "conclusion": "failure", "check_run_url": f"https://api.github.com/repos/{repo}/check-runs/{check_id}"}
            replies[endpoint] = {"id": run_id, "head_sha": head, "run_attempt": 2}
            replies[endpoint + "/attempts/2/jobs?per_page=100"] = [{"jobs": [job]}]
            replies[f"repos/{repo}/actions/jobs/{job_id}"] = job
        replies[checks_endpoint] = [{"check_runs": checks}]
        quality_first = ["quality", "security"]
        security_first = ["security", "quality"]
        for endpoint, at, required, want_return in (
                (f"repos/{repo}/actions/runs/124", 1, security_first, True),
                (f"repos/{repo}/actions/runs/124", 2, quality_first, True),
                (f"repos/{repo}/actions/runs/124/attempts/2/jobs?per_page=100", 2, security_first, True),
                (f"repos/{repo}/actions/jobs/457", 2, security_first, True),
                (pr_endpoint, 2, quality_first, False),
                (checks_endpoint, 2, quality_first, False)):
            with self.subTest(endpoint=endpoint, observation=at):
                requests = 0
                def gh(_cwd, *args):
                    nonlocal requests
                    if args[2] == endpoint:
                        requests += 1
                        if requests == at:
                            raise RuntimeError("HTTP 404")
                    return json.dumps(replies[args[2]])
                record = mock.Mock(return_value={"returned": True})
                def fid_reply(cwd, *args):
                    if args == ("show", candidate["task_id"]):
                        return {"handoff": {"id": candidate["handoff_id"], "head": head, "pr": pr}}
                    return record(cwd, *args)
                with mock.patch.dict(os.environ, {"LOOP_EPIC": ""}), mock.patch.object(loop, "REPO", repo), \
                        mock.patch.object(loop, "run", side_effect=gh), \
                        mock.patch.object(loop, "fid", side_effect=fid_reply), \
                        contextlib.redirect_stdout(io.StringIO()) as output:
                    returned = loop.return_failed_ci(None, "agent:loop", {"ci_candidates": [{**candidate, "required_checks": required}]})
                self.assertGreaterEqual(requests, at)
                self.assertIn("HTTP 404", output.getvalue())
                if want_return:
                    self.assertEqual(returned, {"FID-123abc"})
                    self.assertIn("CI check security", output.getvalue())
                    record.assert_called_once_with(None, "rework", "ci-failure", "FID-123abc", "--actor", "agent:loop",
                                                   "--handoff", "HOF-123abc", "--head", head, "--check", "quality",
                                                   "--run", "123", "--attempt", "2", "--url",
                                                   f"https://github.com/{repo}/actions/runs/123/job/456")
                else:
                    self.assertEqual(returned, set())
                    record.assert_not_called()

    def test_ci_observation_accepts_documented_legacy_job_link(self):
        repo, head = "test/project", "a" * 40
        pr = f"https://github.com/{repo}/pull/17"
        candidate = {"pr": pr, "head": head, "required_checks": ["quality"]}
        job = {"id": 456, "run_id": 123, "head_sha": head, "name": "quality", "status": "completed",
               "conclusion": "failure", "check_run_url": f"https://api.github.com/repos/{repo}/check-runs/42"}
        for path, canonical in (
                ("/runs/123/jobs/456?check_suite_focus=true", "/runs/123/jobs/456?check_suite_focus=true"),
                ("/runs/456?check_suite_focus=true", "/actions/runs/123/job/456")):
            with self.subTest(path=path):
                link = f"https://github.com/{repo}{path}"
                replies = {
                    f"repos/{repo}/pulls/17": {"number": 17, "html_url": pr, "state": "open", "head": {"sha": head}},
                    f"repos/{repo}/commits/{head}/check-runs?filter=all&per_page=100": [{"check_runs": [
                        {"id": 42, "name": "quality", "head_sha": head, "status": "completed", "conclusion": "failure",
                         "completed_at": "2026-12-28T08:00:00Z", "details_url": link}]}],
                    f"repos/{repo}/actions/jobs/456": job,
                    f"repos/{repo}/actions/runs/123": {"id": 123, "head_sha": head, "run_attempt": 2},
                    f"repos/{repo}/actions/runs/123/attempts/2/jobs?per_page=100": [{"jobs": [job]}],
                }
                def gh(_cwd, *args):
                    return json.dumps(replies[args[2]])
                self.assertEqual(required_ci_failures(None, candidate, gh, repo),
                                 [{"check": "quality", "run_id": 123, "attempt": 2,
                                   "url": f"https://github.com/{repo}{canonical}", "check_run_id": 42}])

    def test_ci_return_tries_another_failed_check_after_duplicate(self):
        head = "a" * 40
        repo = "test/project"
        pr = f"https://github.com/{repo}/pull/17"
        candidate = {"task_id": "FID-123abc", "epic_id": None, "handoff_id": "HOF-123abc",
                     "pr": pr, "head": head, "required_checks": ["quality", "security"]}
        checks = [{"id": n, "name": name, "head_sha": head, "status": "completed",
                   "conclusion": "failure", "completed_at": "2026-12-28T08:00:00Z",
                   "details_url": f"https://github.com/{repo}/actions/runs/123/job/{n + 100}"}
                  for n, name in ((42, "quality"), (43, "security"))]
        jobs = [{"id": c["id"] + 100, "run_id": 123, "head_sha": head, "name": c["name"],
                 "status": "completed", "conclusion": "failure",
                 "check_run_url": f"https://api.github.com/repos/{repo}/check-runs/{c['id']}"} for c in checks]
        replies = {
            f"repos/{repo}/pulls/17": {"number": 17, "html_url": pr, "state": "open", "head": {"sha": head}},
            f"repos/{repo}/commits/{head}/check-runs?filter=all&per_page=100": [{"check_runs": checks}],
            f"repos/{repo}/actions/runs/123": {"id": 123, "head_sha": head, "run_attempt": 2},
            f"repos/{repo}/actions/runs/123/attempts/2/jobs?per_page=100": [{"jobs": jobs}],
        }
        recorded = []
        def record(_cwd, *args):
            if args == ("show", candidate["task_id"]):
                return {"handoff": {"id": candidate["handoff_id"], "head": head, "pr": pr}}
            recorded.append(args[args.index("--check") + 1])
            return {"task_id": candidate["task_id"], "id": "CFR-123abc", "returned": recorded[-1] == "security"}
        with mock.patch.dict(os.environ, {"LOOP_EPIC": ""}), mock.patch.object(loop, "REPO", repo), \
                mock.patch.object(loop, "run", side_effect=lambda _cwd, *args: json.dumps(replies[args[2]])), \
                mock.patch.object(loop, "fid", side_effect=record):
            returned = loop.return_failed_ci(None, "agent:loop", {"ci_candidates": [candidate]})
        self.assertEqual(returned, {"FID-123abc"})
        self.assertEqual(recorded, ["quality", "security"])

    def test_ci_observation_respects_scope(self):
        with mock.patch.dict(os.environ, {"LOOP_EPIC": "FID-selected"}), mock.patch.object(loop, "required_ci_failures") as observe:
            returned = loop.return_failed_ci(None, "agent:loop", {"ci_candidates": [
                {"task_id": "FID-other", "epic_id": "FID-unselected"},
                {"task_id": "FID-no-epic", "epic_id": None},
            ]})
            self.assertEqual(returned, set())
            observe.assert_not_called()

    def test_ci_return_skips_unrelated_candidates_before_selected(self):
        repo, head = "test/project", "a" * 40
        pr = f"https://github.com/{repo}/pull/17"
        link = f"https://github.com/{repo}/actions/runs/123/job/456"
        selected = {"task_id": "FID-123abc", "epic_id": "FID-selected", "handoff_id": "HOF-123abc",
                    "pr": pr, "head": head, "required_checks": ["quality"]}
        unrelated = {**selected, "task_id": "FID-other", "epic_id": "FID-unselected", "handoff_id": "HOF-aaaaaa",
                     "pr": f"https://github.com/{repo}/pull/18", "head": "b" * 40}
        replies = {
            f"repos/{repo}/pulls/17": {"number": 17, "html_url": pr, "state": "open", "head": {"sha": head}},
            f"repos/{repo}/commits/{head}/check-runs?filter=all&per_page=100": [{"check_runs": [
                {"id": 42, "name": "quality", "head_sha": head, "status": "completed", "conclusion": "failure",
                 "completed_at": "2026-12-28T08:00:00Z", "details_url": link}]}],
            f"repos/{repo}/actions/runs/123": {"id": 123, "head_sha": head, "run_attempt": 2},
            f"repos/{repo}/actions/runs/123/attempts/2/jobs?per_page=100": [{"jobs": [
                {"id": 456, "run_id": 123, "head_sha": head, "name": "quality", "status": "completed",
                 "conclusion": "failure", "check_run_url": f"https://api.github.com/repos/{repo}/check-runs/42"}]}],
        }
        record = mock.Mock(return_value={"returned": True})
        def fid_reply(cwd, *args):
            if args == ("show", selected["task_id"]):
                return {"handoff": {"id": selected["handoff_id"], "head": head, "pr": pr}}
            return record(cwd, *args)
        with mock.patch.dict(os.environ, {"LOOP_EPIC": "FID-selected"}), mock.patch.object(loop, "REPO", repo), \
                mock.patch.object(loop, "run", side_effect=lambda _cwd, *args: json.dumps(replies[args[2]])) as gh, \
                mock.patch.object(loop, "fid", side_effect=fid_reply):
            returned = loop.return_failed_ci(None, "agent:loop", {"ci_candidates": [unrelated, selected]})
        self.assertEqual(returned, {"FID-123abc"})
        self.assertCountEqual([call.args[3] for call in gh.call_args_list], list(replies) * 2)
        record.assert_called_once_with(None, "rework", "ci-failure", "FID-123abc", "--actor", "agent:loop",
                                       "--handoff", "HOF-123abc", "--head", head, "--check", "quality",
                                       "--run", "123", "--attempt", "2", "--url", link)

    def test_failed_required_ci_returns_assured_builder_in_same_loop(self):
        for scenario in ("ci-return", "ci-return-late", "ci-return-race"):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario, usage="none")
                self.assertEqual(result.returncode, 0, result.stderr)
                returns = [c for c in calls if c[0] == "fid" and c[2][1:3] == ["rework", "ci-failure"]]
                self.assertEqual(len(returns), 1, result.stdout + result.stderr)
                args = returns[0][2]
                self.assertEqual(args[3], "FID-123abc")
                flags = dict(zip(args[4::2], args[5::2]))
                self.assertEqual(flags["--handoff"], "HOF-123abc")
                self.assertEqual(flags["--check"], "quality")
                self.assertEqual(flags["--run"], "123")
                self.assertEqual(flags["--attempt"], "2")
                self.assertEqual(flags["--url"], "https://github.com/test/project/actions/runs/123/job/456")
                self.assertEqual(flags["--actor"], "agent:sol-builder")
                self.assertRegex(flags["--head"], r"^[0-9a-f]{40}$")
                observed = [c[2] for c in calls[:calls.index(returns[0])] if c[0] == "gh" and c[2][:1] == ["api"]]
                for endpoint in ("repos/test/project/pulls/17", f"repos/test/project/commits/{flags['--head']}/check-runs?filter=all&per_page=100",
                                 "repos/test/project/actions/runs/123", "repos/test/project/actions/runs/123/attempts/2/jobs?per_page=100"):
                    requests = [request for request in observed if request[1] == endpoint]
                    self.assertGreaterEqual(len(requests), 2)
                    self.assertTrue(all("--hostname" in request and request[request.index("--hostname") + 1] == "github.com" for request in requests))
                self.assertEqual(sum(c[0] == "agent-ci-fix" for c in calls), 1, result.stdout + result.stderr)
                handed = next(c for c in calls if c[0] == "fid" and c[2][1] == "handoff")
                self.assertTrue(any(c[0] == "gh" and c[2][:1] == ["api"] and "/check-runs?" in c[2][1]
                                    and flags["--head"] not in c[2][1] for c in calls[calls.index(handed):]))
                self.assertFalse(any(c[0] == "fid" and c[2][1:3] == ["review", "record"] for c in calls))
                self.assertIn("rework: FID-123abc", result.stdout)

    def test_merge_gate_ci_failure_returns_standard_builder_in_same_loop(self):
        gate = "ci-return-merge-gate"
        failed = {"id": 43, "name": "checks", "status": "completed", "conclusion": "failure",
                  "completed_at": "2026-12-28T07:59:00Z"}
        running = {"id": 44, "name": "extra", "status": "in_progress", "conclusion": None, "completed_at": None}
        cases = [(gate, [{}], True), (gate + "-race", [{}], True),
                 (gate + "-recovered", [{}], False), (gate + "-handoff-changed", [{}], False)]
        # An unrelated merge blocker must not hide the required failure,
        # regardless of which check the API lists first.
        for sibling in (failed, running):
            cases.extend([(gate, [sibling, {}], True), (gate, [{}, sibling], True)])
        # A newer successful run or an unfinished run of quality itself
        # means the old failure does not warrant a return.
        cases.extend([
            (gate, [{}, {**running, "name": "quality"}], False),
            (gate, [failed, {}, {"id": 44, "status": "completed", "conclusion": "success",
                                "completed_at": "2026-12-28T09:00:00Z"}], False),
        ])
        for scenario, checks, expect_return in cases:
            with self.subTest(scenario=scenario, checks=checks):
                result, calls = self.run_loop(scenario, usage="none",
                                              settings={"STUB_CI_CHECK_RUNS": json.dumps(checks)})
                self.assertEqual(result.returncode, 0, result.stderr)
                reads = [c[0].removeprefix("ci-check-") for c in calls if c[0].startswith("ci-check-")]
                recovered = scenario.endswith("-recovered")
                expected_reads = ["running"] * 3 + ["failure"]
                if expect_return or recovered:
                    expected_reads += ["failure", "success" if recovered else "failure"]
                self.assertEqual(reads, expected_reads, result.stdout)
                gate_reads = [i for i, c in enumerate(calls) if c[0] == "gh" and c[2][:2] == ["pr", "view"]
                              and "headRefOid,headRefName,baseRefName,isDraft,state,number" in c[2]]
                third_read, fourth_read = [i for i, c in enumerate(calls) if c[0].startswith("ci-check-")][2:4]
                self.assertEqual(len(gate_reads), 2)
                self.assertLess(third_read, gate_reads[-1])
                self.assertLess(gate_reads[-1], fourth_read)
                returns = [c for c in calls if c[0] == "fid" and c[2][1:3] == ["rework", "ci-failure"]]
                self.assertEqual(len(returns), int(expect_return), result.stdout)
                self.assertEqual(sum(c[0] == "agent-ci-fix" for c in calls), int(expect_return), result.stdout)
                self.assertEqual(sum(c[0] == "fid" and c[2][1] == "handoff" for c in calls), int(expect_return))
                self.assertFalse(any(c[0] == "fid" and c[2][1:3] in (["review", "record"], ["merge", "record"]) or
                                     c[0] == "gh" and "PUT" in c[2] for c in calls))
                if expect_return:
                    args = returns[0][2]
                    head = args[args.index("--head") + 1]
                    self.assertEqual(args, ["--json", "rework", "ci-failure", "FID-123abc", "--actor", "agent:sol-builder",
                                            "--handoff", "HOF-123abc", "--head", head, "--check", "quality", "--run", "123",
                                            "--attempt", "2", "--url", "https://github.com/test/project/actions/runs/123/job/456"])
                    confirmed = [c[2][1] for c in calls[fourth_read+1:calls.index(returns[0])] if c[0] == "gh" and c[2][:1] == ["api"]]
                    self.assertEqual(confirmed, ["repos/test/project/pulls/17", f"repos/test/project/commits/{head}/check-runs?filter=all&per_page=100",
                                                 "repos/test/project/actions/runs/123", "repos/test/project/actions/runs/123/attempts/2/jobs?per_page=100"] * 2)
                    self.assertIn("rework: FID-123abc", result.stdout)

    def test_duplicate_ci_return_stops_when_rework_unavailable(self):
        for scenario in ("ci-return-duplicate", "ci-return-race-capped"):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario, usage="none")
                self.assertEqual(result.returncode, 0, result.stderr)
                returns = [c for c in calls if c[0] == "fid" and c[2][1:3] == ["rework", "ci-failure"]]
                self.assertEqual(len(returns), 1, result.stdout + result.stderr)
                self.assertFalse(any(c[0] == "agent-ci-fix" or c[0] == "fid" and c[2][1] == "handoff" for c in calls))

    def test_automatic_merge_requires_merge_item_in_scope(self):
        for scenario, settings in (("merge-unlisted", {}), ("merge-approval", {}),
                                   ("merge-standard", {"LOOP_EPIC": "FID-other"})):
            with self.subTest(scenario=scenario, settings=settings):
                result, calls = self.run_loop(scenario, usage="none", settings=settings)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertFalse(any(c[0] == "fid" and c[2][1:3] == ["merge", "record"] or
                                     c[0] == "gh" and c[2][:2] == ["api", "repos/test/project/pulls/17/merge"] for c in calls))

    def test_automatic_merge_targets_default(self):
        result, calls = self.run_loop("merge-wrong-base", usage="none")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("PR base is not the default branch", result.stdout)
        self.assertFalse(any(c[0] == "fid" and c[2][1:3] == ["merge", "record"] or
                             c[0] == "gh" and c[2][:2] == ["api", "repos/test/project/pulls/17/merge"] for c in calls))

    def test_automatic_merge_targets_handoff_repository(self):
        # The hand-off's PR has the same number and head as the configured
        # repository's PR, but belongs to test/other instead of test/project.
        result, calls = self.run_loop("merge-wrong-repo", usage="none")
        self.assertEqual(result.returncode, 0, result.stderr)
        records = [c for c in calls if c[0] == "fid" and c[2][1:3] == ["merge", "record"]]
        puts = [c for c in calls if c[0] == "gh" and c[2][:1] == ["api"] and "PUT" in c[2]]
        self.assertEqual(records + puts, [], result.stdout + result.stderr)
        self.assertIn("PR identity differs from ready hand-off", result.stdout)
        self.assertNotIn("merged automatically", result.stdout)

    def test_automatic_merge_targets_github_host(self):
        result, calls = self.run_loop("merge-standard", usage="none", settings={"GH_HOST": "other.invalid"})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("merged automatically", result.stdout)
        record = next(c[2] for c in calls if c[0] == "fid" and c[2][1:3] == ["merge", "record"])
        head = record[record.index("--head") + 1]
        apis = [c[2] for c in calls if c[0] == "gh" and c[2][:1] == ["api"]]
        self.assertEqual([args[1] for args in apis], [
            f"repos/test/project/commits/{head}/check-runs?filter=all&per_page=100",
            f"repos/test/project/commits/{head}/status?per_page=100",
            "repos/test/project/pulls/17/merge",
        ])
        for args in apis:
            with self.subTest(endpoint=args[1]):
                self.assertEqual(args.count("--hostname"), 1, args)
                self.assertEqual(args[args.index("--hostname") + 1], "github.com", args)
        self.assertEqual(apis[-1][apis[-1].index("--method") + 1], "PUT")

    def test_unchanged_rework_requires_new_evidence_for_every_major(self):
        for case in ("empty", "partial", "repeated", "rejected", "repeated-rejected", "resume-empty", "nonzero", "all", "resume-all", "changed", "changed-back"):
            with self.subTest(case=case):
                result, calls = self.run_loop("unchanged-rework-" + case, usage="none")
                commands = [c[2][1] for c in calls if c[0] == "fid"]
                handoffs = [c for c in calls if c[0] == "fid" and c[2][1] == "handoff"]
                pushes = [c for c in calls if c[0] == "git" and c[2][0] == "push"]
                answers = [c[2][3] for c in calls if c[0] == "fid" and c[2][1:3] == ["finding", "answer"]]
                if case in ("all", "resume-all", "changed"):
                    self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                    self.assertEqual(len(handoffs), 1, calls)
                    self.assertEqual(len(pushes), 1, calls)
                    self.assertCountEqual(answers, [] if case == "changed" else
                                          ["RND-123abc-2"] if case == "resume-all" else ["RND-123abc-1", "RND-123abc-2"])
                    self.assertNotIn("park", commands)
                else:
                    self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                    self.assertIn("Builder could not reproduce the finding", result.stderr)
                    self.assertFalse(handoffs or pushes or answers, calls)
                    if case == "changed-back":
                        self.assertEqual(commands.count("check"), 1)
                    else:
                        self.assertNotIn("check", commands)
                    self.assertFalse(any(c[0] == "gh" for c in calls), calls)
                    self.assertEqual(commands[-2:], ["park", "backup"])
                    park = next(c[2] for c in calls if c[0] == "fid" and c[2][1] == "park")
                    self.assertIn("--interrupted", park)
                    self.assertIn("Builder could not reproduce the finding", park[park.index("--reason") + 1])
                    self.assertIn("agent failed" if case == "nonzero" else "unchanged", result.stderr)

    def test_unchanged_rework_without_open_majors_parks(self):
        result, calls = self.run_loop("unchanged-rework-no-open-majors", usage="none")
        self.assertTrue(any(c[0] == "agent-completed" for c in calls), calls)
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        commands = [c[2][1] for c in calls if c[0] == "fid"]
        self.assertNotIn("check", commands)
        self.assertNotIn("handoff", commands)
        self.assertNotIn("finding", commands)
        self.assertFalse(any(c[0] == "gh" or c[0] == "git" and c[2][0] == "push" for c in calls), calls)
        self.assertEqual(commands[-2:], ["park", "backup"])
        park = next(c[2] for c in calls if c[0] == "fid" and c[2][1] == "park")
        self.assertIn("--interrupted", park)
        for message in (result.stderr, park[park.index("--reason") + 1]):
            self.assertIn("unchanged rework has no open major findings to answer", message)
            self.assertIn("report.md", message)
            self.assertIn("Builder could not reproduce the finding", message)

    def test_unchanged_rework_head_returns_during_publication(self):
        result, calls = self.run_loop("unchanged-rework-publication-changed-back", usage="none")
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertTrue(any(c[0] == "gh" and c[2][:2] == ["pr", "edit"] for c in calls), calls)
        commands = [c[2][1] for c in calls if c[0] == "fid"]
        self.assertEqual(commands.count("check"), 1)
        self.assertNotIn("handoff", commands)
        self.assertEqual(commands[-2:], ["park", "backup"])
        park = next(c[2] for c in calls if c[0] == "fid" and c[2][1] == "park")
        for message in (result.stderr, park[park.index("--reason") + 1]):
            self.assertIn("HEAD returned", message)
            self.assertIn("report.md", message)
            self.assertIn("Builder could not reproduce the finding", message)

    def test_unchanged_rework_dirty_tree_reports_builder_stop(self):
        result, calls = self.run_loop("unchanged-rework-dirty", usage="none")
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        commands = [c[2][1] for c in calls if c[0] == "fid"]
        self.assertNotIn("handoff", commands)
        self.assertNotIn("check", commands)
        self.assertFalse(any(c[0] == "gh" or c[0] == "git" and c[2][0] == "push" for c in calls), calls)
        self.assertEqual(commands[-2:], ["park", "backup"])
        park = next(c[2] for c in calls if c[0] == "fid" and c[2][1] == "park")
        for message in (result.stderr, park[park.index("--reason") + 1]):
            self.assertIn("agent left uncommitted changes", message)
            self.assertIn("report.md", message)
            self.assertIn("Builder could not reproduce the finding", message)

    def test_disk_space_settings(self):
        gib = 2**30
        linux, windows = "/fixture/linux", "/fixture/windows drive"
        limits = [{"path": linux, "warn_gib": 4, "stop_gib": 2},
                  {"path": windows, "warn_gib": 20, "stop_gib": 10}]
        cases = (
            ("unset", None, {}, None),
            ("empty", [], {}, None),
            ("enough", limits, {linux: 4*gib, windows: 20*gib}, None),
            ("warning", limits, {linux: 4*gib, windows: 14*gib}, "warning"),
            ("at-stop", limits, {linux: 4*gib, windows: 10*gib}, "warning"),
            ("unreadable", limits, {linux: 4*gib, windows: None}, "unreadable"),
            ("stop", limits, {linux: 4*gib, windows: 9*gib}, "stop"),
            ("linux-stop", limits, {linux: 0, windows: 20*gib}, "stop"),
            ("both-stop", limits, {linux: gib, windows: 9*gib}, "stop"),
            ("unreadable-and-stop", limits, {linux: None, windows: 9*gib}, "stop"),
        )
        for name, setting, free, outcome in cases:
            with self.subTest(name=name):
                result, calls = self.run_loop("default-behind-edited", usage="none",
                    settings={"LOOP_DISK_SPACE": json.dumps(setting) if setting is not None else None},
                    disk_free=free)
                commands = [c[2] for c in calls if c[0] == "fid"]
                probes = [c[2][0] for c in calls if c[0] == "disk-probe"]
                self.assertEqual(set(probes), set(free))
                if outcome == "stop":
                    self.assertNotEqual(result.returncode, 0, result.stdout)
                    self.assertIn("loop stopped:", result.stderr)
                    if name in ("linux-stop", "both-stop"):
                        self.assertIn(linux, result.stderr)
                        self.assertIn("0.00 GiB" if name == "linux-stop" else "1.00 GiB", result.stderr)
                        self.assertIn("2 GiB", result.stderr)
                    if name != "linux-stop":
                        self.assertIn(windows, result.stderr)
                        self.assertIn("9.00 GiB", result.stderr)
                        self.assertIn("10 GiB", result.stderr)
                    self.assertIn("restart", result.stderr)
                    self.assertEqual(commands, [], "low storage at startup must stop before fid calls")
                    self.assertFalse(any(c[0] == "agent" or c[0] == "git" and c[2][:1] in (["merge"], ["worktree"]) for c in calls))
                    if name == "unreadable-and-stop":
                        self.assertIn(f"unreadable: {linux!r}", result.stderr)
                    continue
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertTrue(any(c[1] == "check" for c in commands), calls)
                self.assertTrue(any(c[1] == "handoff" for c in commands), calls)
                self.assertEqual(sum(c[0] == "agent" and c[2] != ["--version"] for c in calls), 1)
                if outcome == "warning":
                    lines = [line for line in result.stderr.splitlines() if "disk space warning:" in line]
                    self.assertEqual(len(lines), probes.count(windows), result.stderr)
                    self.assertTrue(all(windows in line and ("14.00 GiB" if name == "warning" else "10.00 GiB") in line for line in lines))
                elif outcome == "unreadable":
                    lines = [line for line in result.stderr.splitlines() if "unreadable:" in line]
                    self.assertEqual(len(lines), probes.count(windows), result.stderr)
                    self.assertTrue(all(windows in line and "stub access denied" in line for line in lines))
                    self.assertNotIn("disk space warning:", result.stderr)
                else:
                    self.assertNotIn("disk space", result.stderr)

    def test_disk_space_invalid_settings_stop_before_work(self):
        entry = {"path": "/fixture/drive", "warn_gib": 4, "stop_gib": 2}
        for setting in ("{invalid", "null", "{}", "[null]",
                        json.dumps([{"path": entry["path"], "warn_gib": 4}]),
                        json.dumps([{**entry, "path": ""}]),
                        json.dumps([{**entry, "stop_gib": -1}]),
                        json.dumps([{**entry, "stop_gib": 5}]),
                        json.dumps([{**entry, "warn_gib": True}]),
                        json.dumps([{**entry, "warn_gib": 4.5}])):
            with self.subTest(setting=setting):
                result, calls = self.run_loop("none", usage="none",
                    settings={"LOOP_DISK_SPACE": setting}, disk_free={entry["path"]: 8 * 2**30, "": 8 * 2**30})
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn("LOOP_DISK_SPACE", result.stderr)
                self.assertEqual(calls, [], "invalid settings must fail before any fid or agent call")

    def test_disk_space_rechecked_before_claim(self):
        path, gib = "/fixture/drive", 2**30
        setting = json.dumps([{"path": path, "warn_gib": 4, "stop_gib": 2}])
        # Storage is sufficient at startup. It drops during reconciliation,
        # before the loop would acquire a task or review hold.
        result, calls = self.run_loop("default-behind", usage="none",
            settings={"LOOP_DISK_SPACE": setting}, disk_free={path: 8*gib},
            disk_after=[("fid", ["--json", "status"], {path: gib})])
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn("low disk space", result.stderr)
        self.assertIn(path, result.stderr)
        self.assertTrue(any(c[0] == "fid" and c[2][1] == "status" for c in calls))
        self.assertFalse(any(c[0] == "fid" and "--claim" in c[2] for c in calls), calls)
        self.assertFalse(any(c[0] == "agent" or c[0] == "fid" and c[2][1] in ("start", "check", "park") for c in calls))

    def test_disk_space_stops_between_reviews(self):
        path, gib = "/fixture/drive", 2**30
        setting = json.dumps([{"path": path, "warn_gib": 4, "stop_gib": 2}])
        result, calls = self.run_loop("review-streams", usage="none",
            settings={"LOOP_DISK_SPACE": setting}, disk_free={path: 8*gib},
            disk_after=[("fid", ["--json", "review", "record"], {path: gib})])
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn("low disk space", result.stderr)
        commands = [c[2] for c in calls if c[0] == "fid"]
        self.assertEqual(sum(c[1:3] == ["review", "record"] for c in commands), 1)
        self.assertEqual(sum("--claim" in c for c in commands), 1, calls)
        self.assertEqual(sum(c[0] == "agent" and c[2] != ["--version"] for c in calls), 1)
        self.assertTrue(any(c[1] == "backup" for c in commands))

    def test_disk_space_rechecked_before_agent_launch(self):
        path, gib = "/fixture/drive", 2**30
        settings = {"LOOP_DISK_SPACE": json.dumps([{"path": path, "warn_gib": 4, "stop_gib": 2}])}
        for scenario, event, building, version_failure in (
                ("initial-heartbeat", ("fid", ["--json", "start"]), True, False),
                ("review-streams", ("fid", ["--json", "show"]), False, False),
                ("review-held-separate", ("fid", ["--json", "show"]), False, False),
                ("judge", ("fid", ["--json", "show"]), False, False),
                ("default-behind-edited", ("agent", ["--version"]), True, False),
                ("default-behind-edited", ("agent", ["--version"]), True, True),
                ("review-streams", ("agent", ["--version"]), False, False),
                ("review-streams", ("agent", ["--version"]), False, True)):
            with self.subTest(scenario=scenario, event=event, version_failure=version_failure):
                result, calls = self.run_loop(scenario, usage="codex", settings=settings,
                    version_failure=version_failure, disk_free={path: 8*gib},
                    disk_after=[(*event, {path: gib})])
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn("low disk space", result.stderr)
                self.assertIn("1.00 GiB", result.stderr)
                self.assertTrue(any(c[0] == "fid" and "--claim" in c[2] for c in calls), calls)
                # Depletion during the version probe permits that probe only.
                agent_calls = [c[2] for c in calls if c[0] == "agent"]
                self.assertEqual(agent_calls, [["--version"]] if event[0] == "agent" else [], calls)
                commands = [c[2] for c in calls if c[0] == "fid"]
                self.assertFalse(any(c[1:3] == ["review", "record"] or c[1] in ("check", "handoff", "usage") for c in commands))
                self.assertEqual(commands[-1][1], "backup")
                parks = [c for c in commands if c[1] == "park"]
                if building:
                    self.assertEqual(len(parks), 1)
                    self.assertIn("HLD-123abc", parks[0])
                    self.assertIn("--interrupted", parks[0])
                    self.assertIn("low disk space", parks[0][parks[0].index("--reason") + 1])
                else:
                    self.assertEqual(parks, [], "review holds remain available to resume")

    def test_disk_space_rechecked_before_loop_checks(self):
        path, gib = "/fixture/drive", 2**30
        setting = json.dumps([{"path": path, "warn_gib": 4, "stop_gib": 2}])
        for scenario, event, capture_retry, expected_checks in (
                ("default-behind", ("git", ["merge", "--no-edit"]), False, 0),
                ("default-behind-edited", ("agent", ["--json"]), False, 0),
                ("default-behind", ("fid", ["--json", "check"]), True, 1),
                ("epic-verify", ("fid", ["--json", "status"]), False, 0)):
            with self.subTest(scenario=scenario, event=event):
                def inspect_runs(runs):
                    if scenario != "epic-verify":
                        build = runs.parents[2]
                        self.assertEqual(loop.run(build, "git", "branch", "--show-current",
                                                  env=isolated_env(build)), "reset-test-task")
                        self.assertEqual((build / "default.txt").read_text(), "New default commit\n")
                        self.assertEqual((build / "task.txt").read_text(), "Task commit\n")
                result, calls = self.run_loop(scenario, usage="none",
                    settings={"LOOP_DISK_SPACE": setting, "STUB_CAPTURE_FAILURE": "settles" if capture_retry else None},
                    disk_free={path: 8*gib}, disk_after=[(*event, {path: gib})], inspect_runs=inspect_runs)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn("low disk space", result.stderr)
                commands = [c[2] for c in calls if c[0] == "fid"]
                self.assertEqual(sum(c[1] == "check" for c in commands), expected_checks, calls)
                self.assertFalse(any(c[1] in ("epic", "handoff") for c in commands), calls)
                self.assertFalse(any(c[0] == "git" and c[2][:1] == ["push"] for c in calls))
                if scenario == "epic-verify":
                    self.assertFalse(any("--claim" in c or c[1] == "park" for c in commands))
                else:
                    self.assertEqual([c[1] for c in commands[-2:]], ["park", "backup"])
                    self.assertIn("HLD-123abc", commands[-2])
                    self.assertIn("--interrupted", commands[-2])
                    self.assertIn("low disk space", commands[-2][commands[-2].index("--reason") + 1])
                self.assertEqual(sum(c[0] == "agent" and c[2] != ["--version"] for c in calls),
                                 int(scenario == "default-behind-edited"))

    def test_disk_space_rechecked_before_builder_checks(self):
        path, gib = "/fixture/drive", 2**30
        limits = [{"path": path, "warn_gib": 4, "stop_gib": 2}]
        for name, setting, event, capture_retry, free, expected_checks in (
                ("stop-first", limits, ("agent", ["--json"]), False, gib, 0),
                ("stop-retry", limits, ("fid", ["--json", "check"]), True, gib, 1),
                ("stop-latched", limits, ("agent", ["--json"]), False, gib, 0),
                ("stop-latched-create", limits, ("agent", ["--json"]), False, 0, 0),
                ("stop-latched-write", limits, ("agent", ["--json"]), False, 0, 0),
                ("enough", limits, None, True, 8*gib, 2),
                ("warning", limits, ("agent", ["--json"]), True, 3*gib, 2),
                ("unreadable", limits, ("agent", ["--json"]), True, None, 2),
                ("disabled", [], None, False, 8*gib, 1)):
            with self.subTest(name=name):
                stopped = name.startswith("stop")
                latched = name.startswith("stop-latched")
                fault = name.removeprefix("stop-latched-") if name in ("stop-latched-create", "stop-latched-write") else None
                def inspect_runs(runs):
                    build = runs.parents[2]
                    self.assertEqual(loop.run(build, "git", "branch", "--show-current",
                                              env=isolated_env(build)), "reset-test-task")
                    self.assertEqual((build / "default.txt").read_text(), "New default commit\n")
                    self.assertEqual((build / "task.txt").read_text(), "Task commit\n")
                    self.assertEqual(loop.run(build, "git", "status", "--porcelain",
                                              env=isolated_env(build)), "")
                changes = [(*event, {path: free})] if event else []
                if latched:
                    # Even if space is freed and the builder ignores the first
                    # refusal, the interrupted session must stop.
                    changes.append(("builder-check-reply", [], {path: 8*gib}))
                scenario = "default-behind-resume-edited" if name == "enough" else "default-behind-edited"
                result, calls = self.run_loop(scenario, usage="none", default_fid=name == "enough",
                    settings={"LOOP_DISK_SPACE": json.dumps(setting),
                              "STUB_BUILDER_CHECK": "continue" if latched else "1",
                              "STUB_DISK_STOP_FAILURE": fault,
                              "STUB_CAPTURE_FAILURE": "settles" if capture_retry else None},
                    disk_free={path: 8*gib}, disk_after=changes, inspect_runs=inspect_runs)
                checks = [c[2] for c in calls if c[0] == "fid" and c[2][1] == "check"]
                self.assertEqual(len(checks), expected_checks, calls)
                for attempt, check in enumerate(checks, 1):
                    self.assertIn("HLD-123abc", check)
                    self.assertTrue(check[check.index("--idempotency-key") + 1].endswith(f"-check-{attempt}"))
                replies = [c[2] for c in calls if c[0] == "builder-check-reply"]
                self.assertEqual(len(replies), 2 if capture_retry or latched else 1)
                if capture_retry:
                    self.assertEqual(json.loads(replies[0]["stderr"])["error"]["details"]["reason"],
                                     "changed-during-capture")
                commands = [c[2] for c in calls if c[0] == "fid"]
                if stopped:
                    self.assertNotEqual(replies[-1]["exit"], 0)
                    self.assertIn("low disk space", replies[-1]["stderr"])
                    if latched:
                        self.assertEqual(replies[0], replies[1])
                        self.assertTrue(any(c[0] == "agent-completed" for c in calls))
                    self.assertNotEqual(result.returncode, 0, result.stdout)
                    self.assertIn("loop stopped: low disk space", result.stderr)
                    self.assertIn(path, result.stderr)
                    available = f"{free / gib:.2f} GiB"
                    self.assertIn(available, result.stderr)
                    self.assertIn(available, replies[-1]["stderr"])
                    self.assertIn(replies[-1]["stderr"].strip(), result.stderr)
                    self.assertFalse(any(c[1] == "handoff" for c in commands), calls)
                    self.assertFalse(any(c[0] == "git" and c[2][:1] == ["push"] for c in calls))
                    self.assertEqual([c[1] for c in commands[-2:]], ["park", "backup"])
                    self.assertIn("HLD-123abc", commands[-2])
                    self.assertIn("--interrupted", commands[-2])
                    reason = commands[-2][commands[-2].index("--reason") + 1]
                    self.assertIn("low disk space", reason)
                    self.assertIn(path, reason)
                    self.assertIn(available, reason)
                    self.assertIn(replies[-1]["stderr"].strip(), reason)
                else:
                    self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                    self.assertEqual(replies[-1]["exit"], 0)
                    self.assertEqual(json.loads(replies[-1]["stdout"])["result"]["checks"][0]["outcome"], "passed")
                    self.assertEqual(replies[-1]["stderr"], "")
                    self.assertTrue(any(c[1] == "handoff" for c in commands))
                    if name in ("warning", "unreadable"):
                        agent = next(i for i, c in enumerate(calls) if c[0] == "agent" and c[2] == ["--json"])
                        probes = [c for c in calls[agent+1:] if c[0] == "disk-probe"]
                        prefix = f"disk space {name}: {path!r}"
                        lines = [line for line in result.stderr.splitlines() if line.startswith(prefix)]
                        self.assertEqual(len(lines), len(probes), result.stderr)
                        self.assertTrue(all(("3.00 GiB" if name == "warning" else "stub access denied") in line
                                            for line in lines))
                    else:
                        self.assertNotIn("disk space", result.stderr)

    def test_disk_space_builder_launcher_preserves_cwd_and_other_commands(self):
        with tempfile.TemporaryDirectory(prefix="fid-loop-disk-") as tmp:
            base = Path(tmp) / "loop base"
            task = Path(tmp) / "task worktree"
            launch = Path(tmp) / "agent launch"
            stubs = Path(tmp) / "stubs"
            for directory in (base, task, launch / ".git", stubs):
                directory.mkdir(parents=True)
            drive = base / "relative drive"
            def statvfs(path):
                self.assertEqual(path, str(drive))
                return os.statvfs_result((4096, 4096, 2**30, 2**30, 2**18, 1, 1, 1, 0, 255))
            script = stubs / "fid stub"
            stub = 'import json, os, sys; print(json.dumps([os.getcwd(), sys.argv[1:]]), file=sys.stderr); sys.exit(4)'
            script.write_text("#!/bin/sh\nexec " + shlex.join([sys.executable, "-c", stub]) + ' "$@"\n')
            script.chmod(0o700)
            env = isolated_env(task)
            settings = [{"path": "relative drive", "warn_gib": 4, "stop_gib": 2}]
            for args in (["check", "--json"], ["--project", "check", "--json", "check"],
                         ["--json=true", "--project=" + str(task), "check"]):
                with self.subTest(args=args):
                    with mock.patch.object(os, "statvfs", side_effect=statvfs), \
                            self.assertRaisesRegex(RuntimeError, "low disk space: 'relative drive': 1.00 GiB"), \
                            loop.builder_fid(launch, str(script), settings, base=base) as launcher:
                        refused = subprocess.run([launcher, *args], cwd=task, env=env, capture_output=True, text=True)
                        # A waiting park must still reach fid even after a stop.
                        park = ["--json", "park", "--hold", "HLD-123abc", "--waiting", "check"]
                        parked = subprocess.run([launcher, *park], cwd=task, env=env, capture_output=True, text=True)
                    self.assertEqual(refused.returncode, 1, refused.stderr)
                    self.assertIn("low disk space: 'relative drive': 1.00 GiB", refused.stderr)
                    self.assertEqual(refused.stdout, "")
                    self.assertEqual(parked.returncode, 4, parked.stderr)
                    self.assertEqual(json.loads(parked.stderr), [str(task), park])
                    self.assertEqual(parked.stdout, "")

    def test_disk_space_builder_launcher_guards_leading_check_flags(self):
        with tempfile.TemporaryDirectory(prefix="fid-loop-disk-") as tmp:
            launch = Path(tmp)
            (launch / ".git").mkdir()
            script = launch / "fid stub"
            stub = 'import json, sys; print(json.dumps(sys.argv[1:]))'
            script.write_text("#!/bin/sh\nexec " + shlex.join([sys.executable, "-c", stub]) + ' "$@"\n')
            script.chmod(0o700)
            env = isolated_env(launch)
            settings = [{"path": str(launch), "warn_gib": 4, "stop_gib": 2}]
            flags = {"--hold": "HLD-123abc", "--actor": "agent:builder",
                     "--idempotency-key": "session-check-1"}
            cases = []
            for flag, value in flags.items():
                rest = [arg for pair in flags.items() if pair[0] != flag for arg in pair]
                cases.extend(([flag, value, "check", *rest], [f"{flag}={value}", "check", *rest]))
            all_flags = [arg for pair in flags.items() for arg in pair]
            cases.extend([[*all_flags, "check"], ["--help=false", "check", *all_flags],
                          ["-h=false", "check", *all_flags]])
            for args in cases:
                with self.subTest(args=args):
                    free_gib = 8
                    def statvfs(path):
                        return os.statvfs_result((4096, 4096, 2**30, 2**30, free_gib * 2**18,
                                                  1, 1, 1, 0, 255))
                    with mock.patch.object(os, "statvfs", side_effect=statvfs), \
                            self.assertRaisesRegex(RuntimeError, "low disk space: .*1.00 GiB"), \
                            loop.builder_fid(launch, str(script), settings, base=launch) as launcher:
                        command = [launcher, "--json", *args]
                        admitted = subprocess.run(command, cwd=launch, env=env, capture_output=True,
                                                  text=True, timeout=30)
                        self.assertEqual(admitted.returncode, 0, admitted.stderr)
                        self.assertEqual(json.loads(admitted.stdout), command[1:])
                        free_gib = 1
                        command = [arg.replace("session-check-1", "session-check-2") for arg in command]
                        refused = subprocess.run(command, cwd=launch, env=env, capture_output=True,
                                                 text=True, timeout=30)
                        self.assertEqual(refused.returncode, 1, refused.stdout)
                        self.assertIn("low disk space", refused.stderr)
                        # A new key and recovered space still cannot admit a check in this session.
                        free_gib = 8
                        retry_command = [arg.replace("session-check-2", "session-check-3") for arg in command]
                        retry = subprocess.run(retry_command, cwd=launch, env=env, capture_output=True,
                                               text=True, timeout=30)
                        # A park with a flag value of "check" must still be forwarded after refusal.
                        park = ["--json", "--idempotency-key", "check", "park", "--hold", "HLD-123abc",
                                "--actor", "agent:builder", "--waiting", "check"]
                        parked = subprocess.run([launcher, *park], cwd=launch, env=env, capture_output=True,
                                                text=True, timeout=30)
                    self.assertEqual(refused.stdout, "")
                    self.assertEqual(retry.returncode, 1, retry.stdout)
                    self.assertEqual(retry.stdout, "")
                    self.assertEqual(retry.stderr, refused.stderr)
                    self.assertEqual(parked.returncode, 0, parked.stderr)
                    self.assertEqual(json.loads(parked.stdout), park)

    def test_disk_space_builder_launcher_does_not_reuse_abandoned_admission(self):
        with tempfile.TemporaryDirectory(prefix="fid-loop-disk-") as tmp:
            launch = Path(tmp)
            (launch / ".git").mkdir()
            sampled, release = threading.Event(), threading.Event()
            def statvfs(path):
                if not sampled.is_set():
                    sampled.set()
                    if not release.wait(30):
                        raise RuntimeError("test did not release the first disk observation")
                    free = 8 * 2**30 // 4096
                else:
                    free = 0
                return os.statvfs_result((4096, 4096, 2**30, 2**30, free, 1, 1, 1, 0, 255))
            settings = [{"path": str(launch), "warn_gib": 4, "stop_gib": 2}]
            with mock.patch.object(os, "statvfs", side_effect=statvfs), \
                    self.assertRaisesRegex(RuntimeError, "low disk space: .*0.00 GiB"), \
                    loop.builder_fid(launch, shutil.which("true"), settings, base=launch) as launcher:
                command = [launcher, "--json", "check"]
                env = isolated_env(launch)
                # Kill the first client before its successful admission
                # arrives. The next check must obtain its own reading.
                with subprocess.Popen(command, cwd=launch, env=env, stdout=subprocess.PIPE,
                                      stderr=subprocess.PIPE) as abandoned:
                    started = sampled.wait(30)
                    abandoned.kill()
                    abandoned.wait()
                    release.set()
                result = subprocess.run(command, cwd=launch, env=env, capture_output=True,
                                        text=True, timeout=30)
            self.assertTrue(started)
            self.assertEqual(result.returncode, 1, result.stderr)
            self.assertIn(f"low disk space: {str(launch)!r}: 0.00 GiB", result.stderr)
            self.assertEqual(result.stdout, "")

    def test_disk_space_builder_launcher_preserves_long_stop_reason(self):
        with tempfile.TemporaryDirectory(prefix="fid-loop-disk-") as tmp:
            launch = Path(tmp)
            (launch / ".git").mkdir()
            settings = [{"path": f"/fixture/{index}/" + "x" * 1000, "warn_gib": 4, "stop_gib": 2}
                        for index in range(20)]
            blocks = os.statvfs_result((4096, 4096, 2**30, 2**30, 0, 1, 1, 1, 0, 255))
            write = os.write
            def partial_write(fd, data):
                # A nonblocking pipe may accept only part of a long frame.
                return write(fd, data[:4096])
            result = None
            with mock.patch.object(os, "statvfs", return_value=blocks), \
                    mock.patch.object(os, "write", side_effect=partial_write), \
                    self.assertRaisesRegex(RuntimeError, "low disk space") as stopped, \
                    loop.builder_fid(launch, shutil.which("true"), settings, base=launch) as launcher:
                try:
                    result = subprocess.run([launcher, "--json", "check"], cwd=launch, env=isolated_env(launch),
                                            capture_output=True, text=True, timeout=30)
                except subprocess.TimeoutExpired:
                    pass
            self.assertIsNotNone(result, "launcher hung reading a long refusal")
            self.assertEqual(result.returncode, 1, result.stderr)
            self.assertEqual(result.stdout, "")
            self.assertEqual(result.stderr.strip(), str(stopped.exception))
            for setting in settings:
                self.assertIn(f"{setting['path']!r}: 0.00 GiB", result.stderr)

    def test_disk_space_builder_launcher_fails_if_guard_fails(self):
        with tempfile.TemporaryDirectory(prefix="fid-loop-disk-") as tmp:
            launch = Path(tmp)
            (launch / ".git").mkdir()
            settings = [{"path": str(launch), "warn_gib": 4, "stop_gib": 2}]
            with mock.patch.object(os, "statvfs", side_effect=RuntimeError("stub guard failure")), \
                    self.assertRaisesRegex(RuntimeError, "builder disk-space guard failed: stub guard failure"), \
                    loop.builder_fid(launch, shutil.which("true"), settings, base=launch) as launcher:
                result = None
                try:
                    result = subprocess.run([launcher, "--json", "check"], cwd=launch, env=isolated_env(launch),
                                            capture_output=True, text=True, timeout=30)
                except subprocess.TimeoutExpired:
                    pass
            self.assertIsNotNone(result, "launcher hung after the guard failed")
            self.assertEqual(result.returncode, 1, result.stderr)
            self.assertIn("builder disk-space guard unavailable", result.stderr)
            self.assertEqual(result.stdout, "")

    def test_default_behind_rework_checks_and_hands_off(self):
        result, calls = self.run_loop("default-behind", usage="none")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertFalse(any(c[0] == "agent" for c in calls), calls)
        merge = next(c for c in calls if c[0] == "git" and c[2][:2] == ["merge", "--no-edit"])
        self.assertEqual(merge[2][2], "refs/remotes/origin/main")
        check = next(c for c in calls if c[0] == "fid" and c[2][1] == "check")
        handoff = next(c for c in calls if c[0] == "fid" and c[2][1] == "handoff")
        self.assertLess(calls.index(merge), calls.index(check))
        self.assertLess(calls.index(check), calls.index(handoff))
        self.assertIn("HLD-123abc", check[2])
        self.assertIn("HLD-123abc", handoff[2])
        self.assertFalse(any(c[0] == "gh" and c[2][:2] == ["pr", "edit"] for c in calls))

    def test_default_update_falls_back_to_builder(self):
        for suffix in ("conflict", "edited", "unknown", "check-failed"):
            for kind in ("", "-resume"):
                scenario = "default-behind" + kind + "-" + suffix
                with self.subTest(scenario=scenario):
                    result, calls = self.run_loop(scenario, usage="none")
                    self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                    agents = [c for c in calls if c[0] == "agent" and c[2] != ["--version"]]
                    self.assertEqual(len(agents), 1, calls)
                    check = [c for c in calls if c[0] == "fid" and c[2][1] == "check"]
                    self.assertEqual(len(check), 2 if suffix == "check-failed" else 1)
                    if suffix == "check-failed":
                        self.assertLess(calls.index(check[0]), calls.index(agents[0]))
                    else:
                        self.assertLess(calls.index(agents[0]), calls.index(check[0]))

    def test_default_behind_resume_checks_and_hands_off(self):
        result, calls = self.run_loop("default-behind-resume", usage="none")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertFalse(any(c[0] == "agent" for c in calls), calls)
        for command in ("check", "handoff"):
            with self.subTest(command=command):
                commands = [c for c in calls if c[0] == "fid" and c[2][1] == command]
                self.assertEqual(len(commands), 1, calls)
                self.assertIn("HLD-123abc", commands[0][2])

    def test_default_behind_bound_waits(self):
        result, calls = self.run_loop("default-behind-capped", usage="none")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("default-behind-cap", result.stdout)
        self.assertFalse(any(c[0] == "agent" or c[0] == "git" and c[2][:1] == ["merge"] or
                             c[0] == "fid" and c[2][1] == "check" for c in calls))

    def test_deferral_summaries_and_retries(self):
        summary = "界" * 500
        entries = [
            {"finding_id": "F-good", "defer": "Good summary", "summary": "\u2003" + summary + "\n"},
            {"finding_id": "F-missing", "defer": "Missing summary"},
            {"finding_id": "F-invalid", "defer": "Long summary", "summary": "界" * 501},
            {"finding_id": "F-answer", "answer": "Fixed in `abc123`."},
        ]
        for stop_after in (None, 1, 2, 3, 4):
            with self.subTest(stop_after=stop_after), tempfile.TemporaryDirectory() as tmp:
                path = Path(tmp) / "answers.json"
                path.write_text(json.dumps(entries))
                recorded, attempts = {}, []
                def fid_reply(cwd, *args, before_attempt=None, deadline=None):
                    if args[:2] == ("review", "list"):
                        return {"rounds": [{"findings": [
                            {"id": entry["finding_id"], "severity": "minor" if "summary" in entry else "nit",
                             "open": "answer" in entry or entry["finding_id"] not in recorded,
                             "responses": [recorded[entry["finding_id"]]] if entry["finding_id"] in recorded else []}
                            for entry in entries]}]}
                    if args == ("status",): return {"warnings": []}
                    if args == ("show", "FID-source"): return {"issue": {"parent_id": "FID-source-epic"}}
                    if before_attempt is not None: before_attempt(180)
                    finding = args[2]
                    self.assertNotIn(finding, recorded, "retry must skip a recorded response")
                    attempts.append(args)
                    recorded[finding] = {"actor": "agent:builder", "handoff_id": "HOF-current",
                                         "text": args[args.index("--text") + 1] if args[1] == "answer" else "Deferral criterion"}
                    if args[1] == "defer": recorded[finding]["deferred_task"] = {"id": "FID-deferred"}
                    if len(recorded) == stop_after:
                        raise RuntimeError("lost reply after durable write")
                    return {"response": recorded[finding]}
                with mock.patch.dict(os.environ, {"LOOP_BACKLOG_EPIC": "FID-backlog"}), \
                     mock.patch.object(loop, "fid", side_effect=fid_reply), mock.patch("builtins.print") as output:
                    if stop_after:
                        with self.assertRaisesRegex(RuntimeError, "lost reply"):
                            loop.record_answers(tmp, "agent:builder", "FID-source", path, reviewed_epic="FID-source-epic")
                    loop.record_answers(tmp, "agent:builder", "FID-source", path, reviewed_epic="FID-source-epic")
                    loop.record_answers(tmp, "agent:builder", "FID-source", path, reviewed_epic="FID-source-epic")
                self.assertEqual(attempts, [
                    ("finding", "defer", "F-good", "--actor", "agent:builder", "--title", "Good summary", "--epic", "FID-backlog", "--summary", summary),
                    ("finding", "defer", "F-missing", "--actor", "agent:builder", "--title", "Missing summary", "--epic", "FID-backlog"),
                    ("finding", "defer", "F-invalid", "--actor", "agent:builder", "--title", "Long summary", "--epic", "FID-backlog"),
                    ("finding", "answer", "F-answer", "--actor", "agent:builder", "--text", "Fixed in `abc123`."),
                ])
                warnings = [c.args[0] for c in output.call_args_list if "without summary" in c.args[0]]
                self.assertEqual(len(warnings), 2)
                for finding in ("F-missing", "F-invalid"):
                    self.assertTrue(any(finding in warning for warning in warnings))

    def test_move_between_deferrals_refuses_remaining_deferral(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "answers.json"
            path.write_text(json.dumps([
                {"finding_id": "F-first", "defer": "First follow up"},
                {"finding_id": "F-next", "defer": "Next follow up"},
            ]))
            findings = {"rounds": [{"findings": [
                {"id": "F-first", "open": True, "severity": "minor"},
                {"id": "F-next", "open": True, "severity": "nit"},
            ]}]}
            recorded = []
            def fid_reply(cwd, *args, before_attempt=None, deadline=None):
                if args[:2] == ("review", "list"): return findings
                if args == ("show", "FID-source"):
                    # The person moves the task after the first response.
                    return {"issue": {"parent_id": "FID-backlog" if recorded else "FID-source-epic"}}
                if args == ("status",): return {"warnings": []}
                if before_attempt is not None: before_attempt(180)
                self.assertEqual(args[:2], ("finding", "defer"))
                recorded.append(args[2])
                return {"response": {}}
            with mock.patch.dict(os.environ, {"LOOP_BACKLOG_EPIC": "FID-backlog"}), \
                 mock.patch.object(loop, "fid", side_effect=fid_reply), mock.patch("builtins.print"):
                with self.assertRaisesRegex(RuntimeError, "LOOP_BACKLOG_EPIC is the reviewed task's epic FID-backlog"):
                    loop.record_answers(tmp, "agent:builder", "FID-source", path, reviewed_epic="FID-source-epic")
            self.assertEqual(recorded, ["F-first"])

    def test_deferral_parent_read_shares_retry_budget(self):
        findings = {"task_id": "FID-source", "rounds": [{
            "id": "RND-review", "handoff_id": "HOF-current", "stream": "primary",
            "profiles": ["code"], "verdict": "CHANGES", "current": True,
            "findings": [{"id": "F-later", "profile": "code", "severity": "minor",
                          "summary": "Follow up", "location": None, "evidence": "Example",
                          "fix": "Add example", "open": True}]}]}
        shown = {"issue": {"id": "FID-source", "parent_id": "FID-source-epic",
                           "title": "Source", "spec_md_path": None, "acceptance_criteria": []},
                 "checks": [], "handoff": None}
        for scenario in ("locked-read", "slow-read"):
            with self.subTest(scenario=scenario), tempfile.TemporaryDirectory() as tmp:
                path = Path(tmp) / "answers.json"
                path.write_text(json.dumps([{"finding_id": "F-later", "defer": "Follow up"}]))
                now, calls, delays = [0], [], []

                def execute(argv, **kwargs):
                    command = tuple(argv[2:4])
                    calls.append(command)
                    if command == ("review", "list"):
                        operation, result = "review.list", findings
                    elif command == ("show", "FID-source"):
                        operation, result = "issue.show", shown
                        if calls.count(command) > 1:
                            if scenario == "locked-read":
                                result = None
                            else:
                                now[0] += 1
                    else:
                        self.assertEqual(command, ("finding", "defer"))
                        self.assertEqual(calls.count(command), 1, "deferral retried after its deadline")
                        now[0] += 178
                        operation, result = "finding.defer", None
                    reply = {"contract_version": "fid-cli.v2", "operation": operation, "ok": result is not None}
                    if result is not None:
                        reply["result"] = result
                        return subprocess.CompletedProcess(argv, 0, json.dumps(reply), "")
                    reply["error"] = {"code": "lock-unavailable", "retryable": True}
                    return subprocess.CompletedProcess(argv, 4, "", json.dumps(reply))

                def sleep(delay):
                    delays.append(delay)
                    now[0] += delay
                    self.assertLessEqual(now[0], 180, "parent read extended the retry budget")

                with mock.patch.dict(os.environ, {"LOOP_BACKLOG_EPIC": "FID-backlog"}), \
                     mock.patch.object(loop.sp, "run", side_effect=execute), \
                     mock.patch.object(loop.time, "monotonic", side_effect=lambda: now[0]), \
                     mock.patch.object(loop.time, "sleep", side_effect=sleep), \
                     contextlib.redirect_stderr(io.StringIO()), mock.patch("builtins.print"):
                    with self.assertRaisesRegex(RuntimeError, "retry budget exhausted"):
                        loop.record_answers(tmp, "agent:builder", "FID-source", path, reviewed_epic="FID-source-epic")
                self.assertEqual(calls, [("review", "list"), ("show", "FID-source"),
                                         ("finding", "defer"), ("show", "FID-source")])
                self.assertEqual(delays, [1, 1] if scenario == "locked-read" else [1])
                self.assertEqual(now[0], 180)

    def test_deferral_summary_preflight(self):
        for value, expected in (
            (None, None), (42, None), (True, None), ([], None), ({}, None),
            (" \t\n", None), ("\x00inside", None), ("tab\tinside", None),
            ("\x1fleading", None), ("control\x85inside", None), ("line\nbreak", None),
            ("line\u2028break", None), ("paragraph\u2029break", None), ("\ud800", None),
            ("\t\u2028Valid text\u00a0\r\n", "Valid text"),
        ):
            with self.subTest(value=value), tempfile.TemporaryDirectory() as tmp:
                path = Path(tmp) / "answers.json"
                path.write_text(json.dumps([{"finding_id": "F-minor", "defer": "Task", "summary": value}]))
                findings = {"rounds": [{"findings": [{"id": "F-minor", "open": True, "severity": "minor"}]}]}
                def fid_reply(cwd, *args, before_attempt=None, deadline=None):
                    if args[:2] == ("review", "list"): return findings
                    if args == ("show", "FID-source"): return {"issue": {"parent_id": None}}
                    if args == ("status",): return {"warnings": []}
                    if before_attempt is not None: before_attempt(180)
                    return {}
                with mock.patch.dict(os.environ), \
                     mock.patch.object(loop, "fid", side_effect=fid_reply) as fid, \
                     mock.patch("builtins.print") as output:
                    os.environ.pop("LOOP_BACKLOG_EPIC", None)
                    loop.record_answers(tmp, "agent:builder", "FID-source", path, reviewed_epic=None)
                args = ("finding", "defer", "F-minor", "--actor", "agent:builder", "--title", "Task", "--epic", "FID-383e4e")
                if expected is not None: args += ("--summary", expected)
                writes = [call.args[1:] for call in fid.call_args_list if call.args[1:3] == ("finding", "defer")]
                self.assertEqual(writes, [args])
                self.assertEqual(fid.call_count, 4)
                warnings = [c.args[0] for c in output.call_args_list if "without summary" in c.args[0]]
                self.assertEqual(len(warnings), int(expected is None))

    def test_invalid_backlog_refuses_answers_file_with_deferral(self):
        for epic in ("", " \t", "FID-source-epic"):
            for severity in ("minor", "nit"):
                with self.subTest(epic=epic, severity=severity), tempfile.TemporaryDirectory() as tmp:
                    path = Path(tmp) / "answers.json"
                    path.write_text(json.dumps([
                        {"finding_id": "F-major", "answer": "Fixed."},
                        {"finding_id": "F-later", "defer": "Follow up"},
                    ]))
                    findings = {"rounds": [{"findings": [
                        {"id": "F-major", "open": True, "severity": "major"},
                        {"id": "F-later", "open": True, "severity": severity},
                    ]}]}
                    with mock.patch.dict(os.environ, {"LOOP_BACKLOG_EPIC": epic}), \
                         mock.patch.object(loop, "fid", return_value=findings) as fid:
                        with self.assertRaisesRegex(RuntimeError, "LOOP_BACKLOG_EPIC"):
                            loop.record_answers(tmp, "agent:builder", "FID-source", path, reviewed_epic="FID-source-epic")
                    fid.assert_called_once_with(tmp, "review", "list", "FID-source")

    def test_blank_backlog_allows_answers_without_new_deferrals(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "answers.json"
            path.write_text(json.dumps([{"finding_id": "F-major", "answer": "Fixed."}]))
            findings = {"rounds": [{"findings": [{"id": "F-major", "open": True, "severity": "major"}]}]}
            with mock.patch.dict(os.environ, {"LOOP_BACKLOG_EPIC": ""}), \
                 mock.patch.object(loop, "fid", side_effect=[findings, {}, {"warnings": []}]) as fid, \
                 mock.patch("builtins.print"):
                loop.record_answers(tmp, "agent:builder", "FID-source", path, reviewed_epic="FID-source-epic")
            self.assertEqual(fid.call_args_list[1].args, (tmp, "finding", "answer", "F-major", "--actor", "agent:builder", "--text", "Fixed."))
            self.assertEqual(fid.call_count, 3)

    def test_backlog_retry_skips_recorded_deferral(self):
        for epic in ("", "FID-source-epic"):
            with self.subTest(epic=epic), tempfile.TemporaryDirectory() as tmp:
                path = Path(tmp) / "answers.json"
                path.write_text(json.dumps([
                    {"finding_id": "F-later", "defer": "Follow up"},
                    {"finding_id": "F-major", "answer": "Fixed."},
                ]))
                answer = {"id": "F-major", "open": True, "severity": "major", "responses": []}
                findings = {"rounds": [{"findings": [
                    {"id": "F-later", "open": False, "severity": "minor",
                     "responses": [{"actor": "agent:builder", "deferred_task": {"id": "FID-deferred"}}]},
                    answer,
                ]}]}
                writes = []
                def fid_reply(cwd, *args):
                    if args[:2] == ("review", "list"): return findings
                    if args == ("status",): return {"warnings": []}
                    writes.append(args)
                    response = {"actor": "agent:builder", "text": "Fixed."}
                    answer["responses"].append(response)
                    return {"response": response}
                with mock.patch.dict(os.environ, {"LOOP_BACKLOG_EPIC": epic}), \
                     mock.patch.object(loop, "fid", side_effect=fid_reply), mock.patch("builtins.print"):
                    loop.record_answers(tmp, "agent:builder", "FID-source", path, reviewed_epic="FID-source-epic")
                    loop.record_answers(tmp, "agent:builder", "FID-source", path, reviewed_epic="FID-source-epic")
                self.assertEqual(writes, [
                    ("finding", "answer", "F-major", "--actor", "agent:builder", "--text", "Fixed."),
                ])

    def test_deferral_summary_only_allowed_on_deferrals(self):
        for entry in (
            {"finding_id": "F-second", "answer": "Fixed.", "summary": "Unexpected."},
            {"finding_id": "F-second", "defer": "Task", "summary": "Text.", "extra": True},
            {"finding_id": "F-second", "answer": "Fixed.", "defer": "Task", "summary": "Text."},
        ):
            with self.subTest(entry=entry), tempfile.TemporaryDirectory() as tmp:
                path = Path(tmp) / "answers.json"
                path.write_text(json.dumps([{"finding_id": "F-first", "defer": "Task", "summary": "Text."}, entry]))
                findings = {"rounds": [{"findings": [{"id": finding, "open": True, "severity": "minor"}
                                                    for finding in ("F-first", "F-second")]}]}
                with mock.patch.object(loop, "fid", return_value=findings) as fid:
                    with self.assertRaisesRegex(RuntimeError, "invalid answers file"):
                        loop.record_answers(tmp, "agent:builder", "FID-source", path, reviewed_epic="FID-source-epic")
                fid.assert_called_once_with(tmp, "review", "list", "FID-source")

    def test_finding_recording_guards(self):
        for scenario, diagnostic in (("answers-missing", "answers.json"), ("answers-invalid", "answers.json"),
                                     ("answer-refused", "invalid-argument"), ("answer-wrong-operation", "unexpected operation"),
                                     ("answer-missing-field", "text"), ("answer-before-check", "check-probe-stopped"),
                                     ("answer-other-actor", "check-probe-stopped")):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario, usage="none")
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(diagnostic, result.stderr)
                commands = [c[2][1] for c in calls if c[0] == "fid"]
                if scenario in ("answer-before-check", "answer-other-actor"):
                    self.assertLess(commands.index("finding"), commands.index("check"))
                else:
                    self.assertNotIn("check", commands)
                self.assertEqual(commands[-2:], ["park", "backup"])

    def test_guards(self):
        for scenario, diagnostic in (("version", "fid-cli.future"), ("unknown", "future-work"),
                                     ("unknown-wait", "future-wait"), ("empty", "empty"),
                                     ("malformed", "{bad-json"), ("missing", "answer"),
                                     ("wrong-operation", "operation"),
                                     ("missing-nested", "id"), ("empty-done", "empty"),
                                     ("nonzero", "internal-error"),
                                     ("heartbeat", "hold-not-current")):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn(diagnostic, result.stderr)
                if scenario == "heartbeat":
                    self.assertGreaterEqual(sum(c[0] == "fid" and "heartbeat" in c[2] for c in calls), 2)
                else:
                    self.assertFalse(any(c[0] == "agent" for c in calls))
                    # Missing installation evidence requires a status probe
                    # before selection. Invalid replies still stop before any
                    # further operation, claim or agent session.
                    expected = (["status"] if scenario in ("version", "nonzero") else
                                ["status", "next", "done"] if scenario == "empty-done" else
                                ["status", "next"])
                    self.assertEqual([c[2][1] for c in calls if c[0] == "fid"], expected)

    def test_usage_is_attempted_after_failed_agent_before_park(self):
        result, calls = self.run_loop("slow-heartbeat")
        self.assertNotEqual(result.returncode, 0)
        commands = [c[2][1] for c in calls if c[0] == "fid"]
        self.assertIn("usage", commands)
        self.assertLess(commands.index("usage"), commands.index("park"))
        usage = next(c[2] for c in calls if c[0] == "fid" and c[2][1] == "usage")
        self.assertEqual(usage[2], "record")
        self.assertIn("usage:", result.stdout)
        self.assertNotIn("usage record failed", result.stderr)
        self.assertEqual(usage[usage.index("--tool-version") + 1], "codex-cli 0.172.0")
        self.assertEqual(usage[usage.index("--hold") + 1], "HLD-123abc")
        self.assertEqual(usage[usage.index("--tool") + 1], "codex")

    def test_usage_none_version_failure_and_record_failure(self):
        result, calls = self.run_loop("slow-heartbeat", usage="none")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any(c[0] == "fid" and c[2][1] == "usage" for c in calls))
        result, calls = self.run_loop("slow-heartbeat", version_failure=True)
        usage = next(c[2] for c in calls if c[0] == "fid" and c[2][1] == "usage")
        self.assertNotIn("--tool-version", usage)
        self.assertIn("usage:", result.stdout)
        result, calls = self.run_loop("slow-heartbeat", usage_failure=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("usage record failed", result.stderr)
        self.assertIn("agent failed", result.stderr)
        self.assertEqual([c[2][1] for c in calls if c[0] == "fid"][-2:], ["park", "backup"])

    def test_epic_verify_once_and_in_scope(self):
        result, calls = self.run_loop("epic-verify")
        self.assertEqual(result.returncode, 0, result.stderr)
        attempts = [c for c in calls if c[0] == "fid" and "epic" in c[2]]
        self.assertEqual(len(attempts), 1, attempts)
        self.assertIn("FID-epic", attempts[0][2])
        self.assertIn("agent:sol-builder", attempts[0][2])
        self.assertIn("failed", result.stdout)

    def test_none_and_every_done_outcome(self):
        result, calls = self.run_loop("none")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("waiting-for-you", result.stdout)
        for status in ("waiting", "completed", "refused", "github-unavailable"):
            self.assertIn(status, result.stdout)
        self.assertEqual(sum(c[0] == "fid" and "done" in c[2] for c in calls), 2)
        self.assertFalse(any(c[0] == "agent" for c in calls))

    def test_transport_and_selection_guards(self):
        for scenario, diagnostic in (("nonzero-success", "exit 7"), ("false-ok", "command failure"),
                                     ("result-null", "result must be an object"),
                                     ("none-task", "missing task/hold"), ("none-hold", "missing task/hold"),
                                     ("work-no-task", "missing task/hold"), ("claim-no-hold", "missing task/hold"),
                                     ("unknown-done", "unknown done outcome"),
                                     ("same-actors", "actors must differ"), ("role-change", "work selection changed roles")):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn(diagnostic, result.stderr)
                self.assertFalse(any(c[0] == "agent" for c in calls))
                if scenario in ("nonzero-success", "false-ok", "result-null", "none-task", "none-hold", "work-no-task"):
                    self.assertIn("reply=", result.stderr)

    def test_epic_scopes_every_selection(self):
        result, calls = self.run_loop("epic")
        self.assertEqual(result.returncode, 0, result.stderr)
        selections = [c for c in calls if c[0] == "fid" and c[2][1] == "next"]
        self.assertEqual(len(selections), 5)
        self.assertEqual(len({c[1] for c in selections}), 2)
        for _, _, args in selections:
            self.assertIn("--epic", args)
            self.assertEqual(args[args.index("--epic") + 1], "FID-abcdef")

    def test_draft_readiness_scope_at_startup_and_idle(self):
        for scenario in ("ready-scoped", "ready-unscoped"):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario)
                self.assertEqual(result.returncode, 0, result.stderr)
                batches = [[]]
                for name, _, args in calls:
                    if name == "fid" and args[1] == "status":
                        batches.append([])
                    elif name == "gh":
                        batches[-1].append(args)
                expected = {task for task, (kind, epic, _) in READY_TASKS.items()
                            if kind in ("merge", "approval") and (scenario == "ready-unscoped" or epic == "FID-epic")}
                self.assertEqual(len(batches), 4, "acceptance probe, startup and idle status reads")
                self.assertEqual(batches[:2], [[], []], "no GitHub calls during the acceptance probe")
                startup, idle = batches[2:]
                for batch in (startup, idle):
                    viewed = {args[2].rsplit("/", 1)[1] for args in batch if args[:2] == ["pr", "view"]}
                    self.assertEqual(viewed, expected)
                    self.assertTrue(all(args[3:5] == ["--repo", "test/project"] for args in batch))
                readied = [args[2].rsplit("/", 1)[1] for args in startup if args[:2] == ["pr", "ready"]]
                self.assertCountEqual(readied, expected - {"FID-already-ready"})
                self.assertFalse(any(args[:2] == ["pr", "ready"] for args in idle), "idle must leave ready PRs alone")

    def test_heartbeat_finishes_before_parking(self):
        result, calls = self.run_loop("slow-heartbeat")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("agent failed", result.stderr)
        events = [c[0] for c in calls]
        self.assertLess(events.index("agent-ready"), events.index("heartbeat-started"))
        self.assertLess(events.index("heartbeat-started"), events.index("agent-exiting"))
        self.assertLess(events.index("agent-exiting"), events.index("heartbeat-finished"))
        finished = next((i for i, c in enumerate(calls) if c[0] == "heartbeat-finished"), None)
        park = next((i for i, c in enumerate(calls) if c[0] == "fid" and c[2][1] == "park"), None)
        self.assertIsNotNone(finished, calls)
        self.assertIsNotNone(park, calls)
        self.assertLess(finished, park, calls)

    def test_heartbeat_failure_stops_a_waiting_agent(self):
        result, calls = self.run_loop("heartbeat")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("hold-not-current", result.stderr)
        events = [c[0] for c in calls]
        self.assertLess(events.index("agent-ready"), events.index("heartbeat-failed"))
        self.assertNotIn("agent-completed", events)

    def test_agent_waits_for_in_flight_heartbeat_before_usage(self):
        for exit_code in (42, 0):
            with self.subTest(exit_code=exit_code):
                self.assert_agent_waits_for_renewal(exit_code)

    def test_failed_renewal_after_successful_agent_blocks_publishing(self):
        self.assert_agent_waits_for_renewal(0, renewal_fails=True)

    def assert_agent_waits_for_renewal(self, exit_code, renewal_fails=False):
        renewing, release, finished = threading.Event(), threading.Event(), threading.Event()
        workers, observations, publishing = [], [], []
        real_thread = threading.Thread

        class HeldRenewal(real_thread):
            def __init__(self, **kwargs):
                super().__init__(**kwargs)
                workers.append(self)

            def join(self):
                # Hold the renewal in flight until cleanup waits for it. This
                # proves ordering without relying on the scheduler or a sleep.
                release.set()
                super().join()

        def fid_reply(cwd, command, *args):
            if command == "next":
                return work
            if command == "done":
                return {"outcomes": []}
            if command == "status":
                return {"needs_you": []}
            if command == "start":
                return {}
            if command == "show":
                return {"issue": {"id": "FID-123abc", "spec_md_path": None, "title": "Test task"},
                        "checks": [{"name": "test", "required": True, "satisfied": True}]}
            if command == "review":
                return {"rounds": []}
            if command == "heartbeat":
                if threading.current_thread() is not threading.main_thread():
                    renewing.set()
                    release.wait()
                    finished.set()
                    if renewal_fails:
                        raise RuntimeError("hold-not-current after agent exit")
                return {"heartbeat_interval_seconds": 0}
            if command == "usage":
                observations.append(finished.is_set())
                return {}
            if command == "handoff":
                publishing.append(command)
            raise AssertionError(command)

        def run_reply(cwd, *args):
            if args[:2] == ("git", "push") or args[0] == "gh":
                publishing.append(args)
                raise AssertionError("publishing began")
            if args[:3] == ("git", "status", "--porcelain"):
                return ""
            if args[:3] == ("git", "branch", "--show-current"):
                return "reset-FID-123abc-test-task"
            if args[:3] == ("git", "symbolic-ref", "refs/remotes/origin/HEAD"):
                return "refs/remotes/origin/main"
            return tmp

        child = mock.Mock(pid=1, returncode=exit_code)
        def exited_agent():
            renewing.wait()
            return exit_code
        child.poll.side_effect = exited_agent
        def launch_agent(*args, **kwargs):
            Path(kwargs["env"]["LOOP_REPORT"]).write_text("Report\n")
            return child
        with tempfile.TemporaryDirectory(prefix="fid-loop-join-") as tmp:
            root = Path(tmp)
            install_role_prompts(root)
            env = isolated_env(root)
            work = {"kind": "new", "task": {"id": "FID-123abc"}, "hold": {"id": "HLD-123abc"}}
            try:
                with mock.patch.dict(os.environ, env, clear=True), \
                     mock.patch.object(loop, "REPO", "test/project"), \
                     mock.patch.object(loop, "ACTIVE", None), \
                     mock.patch.object(loop, "fid", side_effect=fid_reply), \
                     mock.patch.object(loop, "run", side_effect=run_reply), \
                     mock.patch.object(loop, "agent_settings", return_value=(["stub-agent"], "codex")), \
                     mock.patch.object(loop, "instruction_checkout", return_value=contextlib.nullcontext((root, "trusted", env, [root]))), \
                     mock.patch.object(loop.sp, "run", return_value=subprocess.CompletedProcess([], 0, "stub 1", "")), \
                     mock.patch.object(loop.sp, "Popen", side_effect=launch_agent), \
                     mock.patch.object(loop.os, "killpg"), \
                     mock.patch.object(loop.threading, "Thread", HeldRenewal), \
                     contextlib.redirect_stdout(io.StringIO()):
                    if renewal_fails:
                        with self.assertRaisesRegex(RuntimeError, "hold-not-current after agent exit"):
                            loop.main(accepted=True)
                    elif exit_code:
                        with self.assertRaisesRegex(RuntimeError, "agent failed"):
                            loop.agent(root, "builder", "agent:test", "openai/test", work, root, worktrees=(root,))
                    else:
                        loop.agent(root, "builder", "agent:test", "openai/test", work, root, worktrees=(root,))
            finally:
                release.set()
                for worker in workers:
                    real_thread.join(worker)
        self.assertEqual(observations, [True], "usage was recorded before the renewal finished")
        self.assertEqual(publishing, [], "a failed renewal must stop before publishing")

    def test_scenario_survives_scheduler_pause(self):
        # Model the harness losing CPU for a minute between subprocess polls.
        # This is not a deadline the loop promises; its real deadlines stay real.
        now = [0]
        def clock():
            now[0] += 60
            return now[0]
        with mock.patch.object(subprocess, "_time", side_effect=clock):
            result, calls = self.run_loop("none")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(any(c[0] == "fid" for c in calls))

    def test_one_backup_timeout_allows_the_next_loop_step(self):
        result, calls = self.run_loop("review-streams", settings={"STUB_BACKUP_OUTCOMES": "timeout,pushed"})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("backup-timeout", result.stderr)
        self.assertIn("continuing", result.stderr)
        commands = [c[2][1] for c in calls if c[0] == "fid"]
        backups = [i for i, command in enumerate(commands) if command == "backup"]
        self.assertEqual(len(backups), 2, commands)
        self.assertIn("review", commands[backups[0]+1:backups[1]])

    def test_backup_timeout_with_concurrent_success_allows_the_next_loop_step(self):
        for outcome in ("pushed", "unchanged"):
            with self.subTest(outcome=outcome):
                result, calls = self.run_loop("review-streams", settings={
                    "STUB_BACKUP_OUTCOMES": f"timeout-recovered-{outcome},pushed"})
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("backup timed out; continuing", result.stderr)
                self.assertIn("backup-timeout", result.stderr)
                commands = [c[2][1] for c in calls if c[0] == "fid"]
                backups = [i for i, command in enumerate(commands) if command == "backup"]
                self.assertEqual(len(backups), 2, commands)
                self.assertEqual(commands[backups[0]+1], "status")
                self.assertIn("review", commands[backups[0]+1:backups[1]])

    def test_two_consecutive_backup_timeouts_stop_the_loop(self):
        result, calls = self.run_loop("review-streams", settings={"STUB_BACKUP_OUTCOMES": "timeout,timeout"})
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn("backup timed out; continuing", result.stderr)
        self.assertIn("loop stopped:", result.stderr)
        self.assertIn("backup-timeout", result.stderr)
        commands = [c[2][1] for c in calls if c[0] == "fid"]
        backups = [i for i, command in enumerate(commands) if command == "backup"]
        self.assertEqual(len(backups), 2, commands)
        self.assertIn("review", commands[backups[0]+1:backups[1]])
        self.assertNotIn("next", commands[backups[1]+1:])

    def test_backup_timeout_after_an_earlier_loop_failed_stops(self):
        result, calls = self.run_loop("review-streams", settings={"STUB_BACKUP_OUTCOMES": "timeout",
                                                                 "STUB_BACKUP_PREVIOUS_FAILURES": "1"})
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn("loop stopped:", result.stderr)
        self.assertNotIn("continuing", result.stderr)
        commands = [c[2][1] for c in calls if c[0] == "fid"]
        self.assertEqual(commands.count("backup"), 1, commands)

    def test_nonretryable_backup_timeout_stops_without_checking_status(self):
        result, calls = self.run_loop("review-streams", settings={"STUB_BACKUP_OUTCOMES": "timeout-nonretryable"})
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn("backup-timeout", result.stderr)
        self.assertNotIn("continuing", result.stderr)
        commands = [c[2][1] for c in calls if c[0] == "fid"]
        self.assertEqual(commands[commands.index("backup"):], ["backup"])

    def test_status_requires_backup_record_fields(self):
        status = {"needs_you": [], "backup": {"consecutive_failures": 1, "record_error": None,
                                             "latest": {"outcome": "failed", "failure": {"kind": "timeout"}}}}
        def reply(result):
            envelope = {"contract_version": "fid-cli.v2", "ok": True, "operation": "project.status", "result": result}
            return subprocess.CompletedProcess([], 0, json.dumps(envelope), "")
        for path in ("backup", "backup.consecutive_failures", "backup.record_error", "backup.latest",
                     "backup.latest.outcome", "backup.latest.failure", "backup.latest.failure.kind"):
            with self.subTest(path=path):
                result = json.loads(json.dumps(status))
                parent = result
                *parents, key = path.split(".")
                for part in parents:
                    parent = parent[part]
                del parent[key]
                with mock.patch.object(loop.sp, "run", return_value=reply(result)):
                    with self.assertRaisesRegex(RuntimeError, "fid .*status"):
                        loop.fid(".", "status")
        for latest in (None, {"outcome": "pushed", "failure": None}, status["backup"]["latest"]):
            with self.subTest(latest=latest):
                result = {"needs_you": [], "backup": {**status["backup"], "latest": latest}}
                with mock.patch.object(loop.sp, "run", return_value=reply(result)):
                    self.assertEqual(loop.fid(".", "status"), result)

    def test_backup_timeout_without_a_record_stops_the_loop(self):
        result, calls = self.run_loop("review-streams", settings={"STUB_BACKUP_OUTCOMES": "timeout-unrecorded"})
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn("backup-timeout", result.stderr)
        self.assertNotIn("continuing", result.stderr)
        commands = [c[2][1] for c in calls if c[0] == "fid"]
        self.assertEqual(commands[commands.index("backup"):], ["backup", "status"])

    def test_failure_cleanup_reports_errors_and_attempts_backup(self):
        for scenario in ("park-failure", "backup-failure"):
            with self.subTest(scenario=scenario):
                result, calls = self.run_loop(scenario)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("park/backup failed", result.stderr)
                self.assertIn(scenario.split("-")[0] + "-probe-failed", result.stderr)
                self.assertEqual([c[2][1] for c in calls if c[0] == "fid"][-2:], ["park", "backup"])

    def test_initial_heartbeat_precedes_agent(self):
        result, calls = self.run_loop("initial-heartbeat")
        names = [c[2][1] if c[0] == "fid" else c[0] for c in calls]
        self.assertIn("heartbeat", names)
        self.assertIn("agent", names)
        self.assertLess(names.index("heartbeat"), names.index("agent"), calls)


if __name__ == "__main__":
    main()
