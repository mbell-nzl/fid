# Validate the test and CI speedup

The orchestrator gathers evidence for epic [FID-ad060c](../briefs/FID-ad060c.md)
after its last task merges. Mark records the human passes from the live fid
checkout. If a sample or other starting condition is missing, leave the
validation open. If V2 or V3 misses its target, keep the epic open and bring
Mark the measured gap and what would close it.

From the live fid checkout, refresh the default ref and save the commits used
throughout this recipe. The scratch clone has its own Git directory and config.

```sh
git fetch origin
main=$(git rev-parse origin/main)
before=9cbc89b803f01c79a43fedab0f6cc0078ffa8144  # First commit of the epic brief
timing_merge=5f40415ad39aacd6c7513e6e9a51dce505589a21  # FID-39a61a merge
cutoff=$(git show -s --format=%cI "$timing_merge")
scratch=$(mktemp -d)
mkdir "$scratch/config"
git clone "$(git remote get-url origin)" "$scratch/main"
git -C "$scratch/main" switch --detach "$main"
```

Before recording a validation that uses the main checkout, compare
`git rev-parse origin/main` with `$main`. If the ref has moved, use the
new main commit for that validation's evidence and pass.

## V1. A cached pass follows its inputs

Run the freshness check on main. Then warm and reuse the loop package's cache
in the scratch clone before changing a file the self-test uses. Keep the
command and environment the same for all three runs.

```sh
(
  set -e
  cd "$scratch/main"
  export XDG_CONFIG_HOME="$scratch/config"
  make check-fresh-test-results
  go test -run '^TestV9LoopSelftest$' ./loops
  go test -run '^TestV9LoopSelftest$' ./loops
  trap 'git restore -- loops/selftest.py' EXIT
  printf '\n# V1 cache probe.\n' >> loops/selftest.py
  go test -run '^TestV9LoopSelftest$' ./loops
)
```

Pass when the freshness check succeeds, the unchanged repeat prints
`(cached)`, and the edited run passes with an elapsed time. Record the main
commit and output reference.

```sh
fid epic validation pass FID-ad060c V1 --actor human:mark --reason 'Freshness check, cache hit and edit rerun on <commit>, output in <reference>'
```

## V2. Local test receipts on real changes

Read receipts from the canonical journal. To check overlap on the same
machine, add the other projects' checkout paths after `.` in this command.
Each output row names its journal and check ID. A row with no result has no
known finish or duration, even if it began before the cutoff. Keep the
reader's warnings with the receipt list.

```sh
(
  set -e
  python3 - "$cutoff" . > "$scratch/receipts.jsonl" <<'PY'
import base64
from datetime import datetime
import json
import os
from pathlib import Path
import re
import subprocess
import sys

cutoff = datetime.fromisoformat(sys.argv[1])
uncached_pass = re.compile(r"ok\s+\S+/cmd/fid\s+\d+(?:\.\d+)?s\s*")

def timestamp(value):
    return datetime.fromisoformat(value.replace("Z", "+00:00"))

def journal_files(journal):
    try:
        paths = sorted(path for path in journal.iterdir() if path.suffix == ".jsonl")
    except OSError as error:
        print(f"warning: cannot list journal {journal}: {error.strerror}", file=sys.stderr)
        return []
    if not paths:
        print(f"warning: no journal files under {journal}", file=sys.stderr)
    return paths

for checkout in sys.argv[2:]:
    common = subprocess.check_output(
        ["git", "-C", checkout, "rev-parse", "--path-format=absolute", "--git-common-dir"],
        text=True,
    ).strip()
    journal = Path(common) / "fid" / "journal"
    starts, results = {}, {}
    for path in journal_files(journal):
        try:
            stream = path.open()
        except OSError as error:
            print(f"warning: cannot read {path}: {error.strerror}", file=sys.stderr)
            continue
        with stream:
            for line in stream:
                for effect in json.loads(line).get("effects", []):
                    if effect["op"] != "insert":
                        continue
                    if effect["table"] == "check_starts":
                        starts[effect["pk"]["id"]] = json.loads(effect["values"]["start_json"])
                    if effect["table"] == "check_results":
                        results[effect["pk"]["check_id"]] = json.loads(effect["values"]["result_json"])
    for check_id, start in sorted(starts.items(), key=lambda item: timestamp(item[1]["started_at"])):
        result = results.get(check_id, {})
        began = timestamp(start["started_at"])
        end = result.get("finished_at")
        finished = timestamp(end) if end else None
        if finished is not None and finished < cutoff:
            continue
        cmd_fid = [line for line in result.get("output_excerpt", "").splitlines()
                   if re.match(r"^(ok|FAIL)\s+\S+/cmd/fid(?:\s|$)", line)]
        print(json.dumps({
            "journal": str(journal), "check": check_id, "task": start["task_id"],
            "name": start["name"], "head": start["tree"]["head"],
            "start": start["started_at"], "finish": end,
            "started_since_cutoff": began >= cutoff,
            "seconds": (finished - began).total_seconds() if finished else None,
            "outcome": result.get("outcome"),
            "paths": [os.fsdecode(base64.b64decode(p)) for p in start.get("changed_path_bytes", [])],
            "cmd_fid": cmd_fid,
            "cmd_fid_uncached_pass": any(uncached_pass.fullmatch(line) for line in cmd_fid),
        }))
PY
  journal=$(git rev-parse --path-format=absolute --git-common-dir)/fid/journal
  jq -c --arg journal "$journal" '
    select(.journal == $journal and .name == "test" and .started_since_cutoff)
  ' "$scratch/receipts.jsonl"
)
```

Use the filtered fid `test` receipts and order changes by their first
attempt's start time. If fid's own journal could not be read in full,
recover it before selecting samples. Receipts only list paths when the
check raised the lane.
Use `fid show <task>` to find the PR for each change and
`gh pr diff "$pr" --name-only` to list its paths. If the PR head changed,
check the recorded head's diff with `git diff --name-only "$base...$head"`,
using the default-branch base of that attempt. A Go change touches a `.go`
file and has at least one receipt showing that a `cmd/fid` test executed.
For the normal `make test` invocation, `cmd_fid_uncached_pass: true` is
evidence of that. A timed `FAIL` can come from `TestMain` before any test
runs. To inspect an ambiguous summary, set `check` to its receipt ID and
read the retained output from the journal:

```sh
journal=$(git rev-parse --path-format=absolute --git-common-dir)/fid/journal
jq -r --arg check "$check" '
  .effects[]? | select(.op == "insert" and .table == "check_results" and .pk.check_id == $check)
  | .values.result_json | fromjson | .output_excerpt
' "$journal"/*.jsonl
```

Look for a named test that ran in the `cmd/fid` output, such as an
attributable `--- FAIL: Test…` line, or use another receipt for the same
change. When the excerpt is truncated, inspect full output if it was saved
when the check ran. If evidence still leaves the first five Go changes
uncertain, leave V2 open. A docs-only change touches no Go, Python,
migration, test fixture, `loops/` or `.github/` paths.

Take the first five qualifying Go changes since the cutoff, and the
first three docs-only changes built on FID-703fd0. A docs-only change
counts when `git merge-base --is-ancestor "$rerun_fix" "$head"` succeeds
for its first `test` receipt's head, where `rerun_fix` is FID-703fd0's
merge commit from `fid show FID-703fd0`. FID-b4de79 came before that
fix, so it doesn't count. Include every run for those changes after the
cutoff, including failed attempts, retries with cached results and
timeouts. Compare each run's start and finish against the other
projects' check intervals in the unfiltered `receipts.jsonl`. Record a
possible overlap when the other check started before the sampled run
finished and its finish is unknown. If a project's journal could not be
read in full, record the overlap evidence as incomplete. Keep the
receipt IDs, seconds and outcomes for each sample. If a selected run
lacks a result, resolve it before recording a pass.

Pass when the median of the Go change runs is at most 420 seconds and the
median of the docs-only runs is at most 180 seconds, with zero timeouts.
Record both medians and the sample reference.

```sh
fid epic validation pass FID-ad060c V2 --actor human:mark --reason 'Go median <seconds>s, docs-only median <seconds>s, zero timeouts, receipts and overlaps in <reference>'
```

## V3. Full pull request CI time

List pull request runs of `ci` since the cutoff. Inspect the attempts and
take each run's first full attempt, in start order. A full attempt ran
`checks` and all four test shards to completion and reached `quality`.
Include red runs that meet those conditions. Drafts, cancelled attempts
and partial reruns lack a full run's timing.

```sh
since=${cutoff%%T*}
gh api --method GET --paginate 'repos/{owner}/{repo}/actions/workflows/ci.yml/runs' \
  -f event=pull_request -f "created=>=$since" -F per_page=100 \
  --jq '.workflow_runs[] | [.id, .run_started_at, .run_attempt, .html_url] | @tsv'
# For each candidate, set run and attempt to the IDs being inspected.
gh api "repos/{owner}/{repo}/actions/runs/$run/attempts/$attempt" --jq .run_started_at
gh api --paginate "repos/{owner}/{repo}/actions/runs/$run/attempts/$attempt/jobs" \
  --jq '.jobs[] | [.name, .conclusion, .started_at, .completed_at] | @tsv'
```

Filter using the exact merge time in `$cutoff`. For each of the first ten
full runs, subtract its attempt start time from its final job's completion
time. Keep the run URLs, attempt numbers and elapsed times. Pass when the
median is at most 300 seconds.

```sh
fid epic validation pass FID-ad060c V3 --actor human:mark --reason 'Ten full PR runs, median <seconds>s, run URLs and timings in <reference>'
```

## V4. Test inventory, execution and coverage

Compare the first commit with a successful full CI run of main. For main, use
a full push run on `$main` or a full PR run whose `ci-tree-<tree>` artifact
matches `git rev-parse "$main^{tree}"`. Set `main_run` to its ID. The first
commit's run is PR #268's. Its artifacts have expired, so list its tests again
and read its coverage for each function from the `quality` job's log.

```sh
git -C "$scratch/main" worktree add --detach "$scratch/before" "$before"
gh run list --workflow ci.yml --status success --json databaseId,event,headSha,url
before_run=51200084552
```

```sh
(
  set -e
  : "${main_run:?set main_run}"
  go test -C "$scratch/before" -list . -json ./... > "$scratch/before-tests"
  job=$(gh api "repos/{owner}/{repo}/actions/runs/$before_run/jobs" \
    --jq '.jobs[] | select(.name == "quality") | .id')
  gh api "repos/{owner}/{repo}/actions/jobs/$job/logs" > "$scratch/before-functions"
  mkdir "$scratch/main-evidence"
  gh run download "$main_run" --pattern 'shard-*' --dir "$scratch/main-evidence"
  gh run download "$main_run" --name coverage --dir "$scratch/main-evidence"
  cd "$scratch/main"
  go tool cover -func="$scratch/main-evidence/coverage.out" > "$scratch/main-functions"
)
```

Move aside a partial `main-evidence` directory before retrying. The comparison
needs all four of main's shard manifests. It prints the missing Go tests, then
the coverage of the code that was there at the start: the functions listed in
both runs, weighted by their statements on main. It leaves out names listed
twice in one file.

```sh
(
  set -e
  python3 - "$scratch" <<'PY'
from bisect import bisect_right
from collections import Counter, defaultdict
import json
from pathlib import Path
import re
import sys

scratch = Path(sys.argv[1])
module = "github.com/mbell-nzl/fid/"

before = set()
for line in (scratch / "before-tests").read_text().splitlines():
    event = json.loads(line)
    name = event.get("Output", "").strip()
    if re.fullmatch(r"(Test|Fuzz|Example)\w*", name):
        before.add((event["Package"], name))
main = set()
for shard in range(4):
    manifest = json.loads((scratch / f"main-evidence/shard-{shard}/manifest.json").read_text())
    if manifest["index"] != shard or manifest["count"] != 4:
        sys.exit(f"expected shard {shard} of 4")
    main.update((package, target) for package, target in manifest["executed"])
if not before or not main:
    sys.exit("no Go tests listed")
print(f"{len(before)} Go tests at the start, {len(main)} run on main, missing:")
for package, target in sorted(before - main):
    print(f"{package}\t{target}")

def functions(name):
    found = defaultdict(list)
    for line in (scratch / name).read_text().splitlines():
        match = re.search(re.escape(module) + r"(\S+?):(\d+):\s+(\S+)\s+([\d.]+)%", line)
        if match:
            found[match[1], match[3]].append((int(match[2]), float(match[4])))
    return found

old, new = functions("before-functions"), functions("main-functions")
starts = defaultdict(list)
for (path, name), places in new.items():
    starts[path].extend((line, name) for line, _ in places)
for places in starts.values():
    places.sort()
statements = Counter()
for line in (scratch / "main-evidence/coverage.out").read_text().splitlines()[1:]:
    position, count, _ = line.split()
    path, _, span = position.removeprefix(module).partition(":")
    place = bisect_right(starts[path], (int(span.split(".")[0]), chr(0x10FFFF))) - 1
    statements[path, starts[path][place][1]] += int(count)
both = [key for key in old if len(old[key]) == len(new.get(key, ())) == 1]
total = sum(statements[key] for key in both)
start, now = (sum(side[key][0][1] * statements[key] for key in both) / total for side in (old, new))
print(f"{len(both)} functions in both: {start:.2f}% at the start, {now:.2f}% on main")
PY
)
```

If main's artifacts have expired, regenerate its shard manifests and profiles.
From `$scratch/main`, set `evidence` to `$scratch/main-evidence` and run the
same commands as CI.

```sh
(
  set -e
  export XDG_CONFIG_HOME="$scratch/config"
  for shard in 0 1 2 3; do
    python3 .github/scripts/ci_tests.py run --count 4 --index "$shard" --out "$evidence/shard-$shard"
  done
  python3 .github/scripts/ci_tests.py merge --count 4 --root "$evidence" --out "$evidence/coverage.out"
  python3 -m unittest discover -s .github/scripts -p test_ci_tests.py -v
)
```

Compare the Python cases in the loop self-test and CI's script test suite
using their test loaders. This lists cases without running them.

```sh
(
  set -e
  for side in before main; do
    (
      cd "$scratch/$side"
      python3 -B - <<'PY'
import sys
import unittest

sys.path[:0] = ["loops", ".github/scripts"]
import selftest
import test_ci_tests

def ids(suite):
    for case in suite:
        if isinstance(case, unittest.TestSuite):
            yield from ids(case)
        else:
            yield case.id()

names = []
for module in (selftest, test_ci_tests):
    names.extend(ids(unittest.defaultTestLoader.loadTestsFromModule(module)))
print(*sorted(names), sep="\n")
PY
    ) > "$scratch/$side-python"
  done
  LC_ALL=C comm -23 "$scratch/before-python" "$scratch/main-python"
)
```

Verify that `TestV9LoopSelftest` passes in main's shard logs and that the
CI script tests pass in the `checks` job. Inspect the shard JSON logs and
the Python test output for newly skipped cases. For every missing or
renamed test, trace the surviving case or find the PR that explains its
removal for a reason other than speed. Pass when every original test is
accounted for, retained tests still run in CI, and code that was there at
the start is covered no more than 0.5 points less.

```sh
fid epic validation pass FID-ad060c V4 --actor human:mark --reason 'Test inventory and CI execution compared in <reference>, coverage of the starting code <start>% to <main>%, removals <PR references or none>'
```

## V5. CI flags slow tests and shards

Find the latest full CI run with all four test shards and open its summary.

```sh
gh run list --workflow ci.yml --status completed
gh run view "$run" --web
```

Pass when the **Test timings** section shows all four shard times, the ten
slowest tests and any tests over 5 seconds missing from `durations.json`.
If a shard exceeded 240 seconds or a test exceeded 60 seconds, check that
the corresponding warning appears.

```sh
fid epic validation pass FID-ad060c V5 --actor human:mark --reason 'Checked shard times, slow tests, missing weights and applicable warnings in <CI run URL>'
```

## V6. The loop self-test passes on main

This validation uses `check:loop-selftest`. From the live checkout, with the
epic's tasks complete and `origin/main` refreshed, run the check and record
its outcome in one command.

```sh
fid --json epic validation verify FID-ad060c --actor human:mark \
  --idempotency-key "FID-ad060c-loop-selftest-$(date -u +%s)"
```

Pass when the result for V6 names `loop-selftest`, shows `outcome: passed`
and verifies the expected main commit. Inspect the result even if fid
exits successfully.

## V7. Git process starts stay under the approved limits

From the scratch checkout of main, run the named test and read its limits.

```sh
(
  set -e
  cd "$scratch/main"
  export XDG_CONFIG_HOME="$scratch/config"
  python3 .github/scripts/named_test.py ./cmd/fid TestGitStartsStayWithinLimits
  rg -A 38 '^func TestGitStartsStayWithinLimits' cmd/fid/git_starts_test.go
)
```

Pass when the named test passes and all six limits are at or below the table
under [FID-e21647](../briefs/FID-ad060c.md#fid-e21647-ask-git-several-questions-per-process).
Record the main commit and the test output and limit comparison reference.

```sh
fid epic validation pass FID-ad060c V7 --actor human:mark --reason 'Git start test passed on <commit> and all six limits met the brief, output and comparison in <reference>'
```
