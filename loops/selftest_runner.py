"""Run the loop's unittest cases."""
from collections import Counter
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest


def main():
    if sys.argv[1:2] == ["--worker"]:
        sys.exit(run_worker(Path(sys.argv[2]), sys.argv[3:]))
    if sys.argv[1:]:
        # Preserve unittest's named-test selection and options for hand runs.
        unittest.main()
    jobs = os.environ.get("FID_SELFTEST_JOBS") or "4"
    if jobs not in ("1", "2", "3", "4"):
        sys.exit("FID_SELFTEST_JOBS must be an integer from 1 to 4")

    start = time.monotonic()
    suite = unittest.defaultTestLoader.loadTestsFromModule(sys.modules["__main__"])
    names = [test.id() for test in test_cases(suite)]
    if not names:
        sys.exit("loop selftest: no tests discovered")
    if len(names) != len(set(names)):
        sys.exit("loop selftest: duplicate test IDs discovered")
    count = min(int(jobs), len(names))
    parts = [names[index::count] for index in range(count)]
    if not run_parts(parts):
        sys.exit(1)
    print(f"Ran {len(names)} tests in {time.monotonic() - start:.3f}s (workers={count})\n\nOK",
          file=sys.stderr)


def test_cases(suite):
    for item in suite:
        if isinstance(item, unittest.TestSuite):
            yield from test_cases(item)
        else:
            yield item


class WorkerResult(unittest.TextTestResult):
    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)
        self.completed = []

    def stopTest(self, test):
        super().stopTest(test)
        self.completed.append(test.id())


def run_worker(report, names):
    suite = unittest.defaultTestLoader.loadTestsFromNames(names)
    result = unittest.TextTestRunner(verbosity=2, resultclass=WorkerResult).run(suite)
    report.write_text(json.dumps(result.completed), encoding="utf-8")
    return int(not result.wasSuccessful() or bool(result.skipped or result.expectedFailures))


def run_parts(parts):
    with tempfile.TemporaryDirectory(prefix="fid-loop-parts-") as directory:
        workers = []
        try:
            for index, names in enumerate(parts, 1):
                log = Path(directory) / f"{index}.log"
                report = log.with_suffix(".json")
                with log.open("wb") as output:
                    process = subprocess.Popen([sys.executable, "-u", sys.argv[0], "--worker", str(report), *names],
                                               stdout=output, stderr=subprocess.STDOUT)
                workers.append((process, log, report, names))

            passed = True
            for index, (process, log, report, names) in enumerate(workers, 1):
                error = part_error(process.wait(), report, names)
                if error:
                    print(f"loop selftest: part {index}: {error}", file=sys.stderr)
                    print(log.read_text(encoding="utf-8", errors="replace"), end="", file=sys.stderr)
                    passed = False
            return passed
        finally:
            for process, *_ in workers:
                if process.poll() is None:
                    process.kill()
                    process.wait()


def part_error(status, report, names):
    if status != 0:
        return f"exited with status {status}"
    try:
        completed = json.loads(report.read_text(encoding="utf-8"))
        if not isinstance(completed, list) or any(not isinstance(name, str) for name in completed):
            raise ValueError("expected a list of test IDs")
    except (OSError, ValueError) as error:
        return f"no valid test report ({error})"

    expected, actual = Counter(names), Counter(completed)
    problems = []
    for label, difference in (("missing tests", expected - actual), ("extra tests", actual - expected)):
        if difference:
            problems.append(f"{label}: {', '.join(sorted(difference.elements()))}")
    return "\n".join(problems)
