#!/usr/bin/env python3
"""Run exact Go tests; a missing or skipped named test cannot qualify a check."""
import argparse
import json
import re
import subprocess
import sys


def run(package, tests, tags=None):
    pattern = "^(" + "|".join(re.escape(name) for name in tests) + ")$"
    command = ["go", "test", "-json", "-count=1", "-run", pattern]
    if tags:
        command += ["-tags", tags]
    command.append(package)
    ran, passed = set(), set()
    failed = False
    with subprocess.Popen(command, stdout=subprocess.PIPE, text=True) as process:
        for line in process.stdout:
            event = json.loads(line)
            if event.get("Action") == "output":
                print(event.get("Output", ""), end="", flush=True)
            name, action = event.get("Test"), event.get("Action")
            if action == "fail":
                failed = True
            if name in tests:
                if action == "run":
                    ran.add(name)
                if action == "pass":
                    passed.add(name)
        status = process.wait()
    missing = set(tests) - (ran & passed)
    if status != 0 or failed or missing:
        print(f"named tests failed: go exit={status}; did not run and pass: {', '.join(sorted(missing)) or '(none)'}", file=sys.stderr)
        return 1
    print("named tests passed: " + ", ".join(tests))
    return 0


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--tags")
    parser.add_argument("package")
    parser.add_argument("tests", nargs="+")
    args = parser.parse_args()
    try:
        return run(args.package, args.tests, args.tags)
    except (OSError, ValueError) as error:
        print(f"named tests failed: {error}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
