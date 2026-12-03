"""Report package times and the longest tests from a Go JSON test stream."""

import json
from pathlib import Path
import sys


def main(path):
    packages, tests = [], []
    for line in path.read_text(encoding="utf-8").splitlines():
        event = json.loads(line)
        if event["Action"] not in ("pass", "fail", "skip") or "Elapsed" not in event:
            continue
        if "Test" in event:
            tests.append((event["Elapsed"], f'{event["Package"]} {event["Test"]}'))
        else:
            packages.append((event["Elapsed"], event["Package"]))
    if not packages:
        sys.exit("test-timings: no Go package results")
    print(f"Go package times ({len(packages)} results):")
    for seconds, name in sorted(packages, reverse=True):
        print(f"{seconds:8.3f}s  {name}")
    print(f"Longest Go tests (of {len(tests)} results):")
    for seconds, name in sorted(tests, reverse=True)[:15]:
        print(f"{seconds:8.3f}s  {name}")


if __name__ == "__main__":
    main(Path(sys.argv[1]))
