#!/usr/bin/env python3
"""Split one package's tests into shards for parallel CI jobs.

Each test lands in exactly one shard, chosen by a stable hash of its name, so a
shard's content does not move when an unrelated test is added. `--check` proves
the split covers the package: a test that fell out of every shard would be a
check silently skipped, and a green run would say nothing about it.
"""

import argparse
from collections import Counter
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys


def tests(package, go, race):
    flags = ["-race"] if race else []
    result = subprocess.run([go, "test", *flags, "-list", ".", package], stdout=subprocess.PIPE, check=True, text=True)
    names = [line for line in result.stdout.splitlines() if re.fullmatch(r"(Test|Fuzz|Example)\w*", line)]
    if not names:
        sys.exit(f"test-shard: {package} lists no tests; a split of nothing checks nothing")
    if len(names) != len(set(names)):
        sys.exit(f"test-shard: {package} lists duplicate test names")
    return sorted(names)


def shard_of(name, shards):
    return int(hashlib.sha256(name.encode()).hexdigest(), 16) % shards


def pattern(names):
    return "^(" + "|".join(re.escape(name) for name in names) + ")$"


def check_log(path, expected):
    actual = Counter()
    with path.open(encoding="utf-8") as log:
        for line in log:
            event = json.loads(line)
            test = event.get("Test")
            if test and "/" not in test and event["Action"] in ("pass", "skip"):
                actual[test] += 1
    wanted = Counter(expected)
    if actual != wanted:
        sys.exit(f"test-shard: test results differ from selection. "
                 f"Missing: {dict(wanted - actual)}. Extra or repeated: {dict(actual - wanted)}.")
    print(f"test-shard: checked {len(wanted)} completed top-level tests")


def main():
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--package", default="./internal/runtime")
    parser.add_argument("--go", default="go")
    parser.add_argument("--race", action="store_true", help="enumerate with the race build tag")
    parser.add_argument("--check-log", type=Path, help="check test results for the requested shard")
    parser.add_argument("--shards", type=int, required=True)
    group = parser.add_mutually_exclusive_group(required=True)
    group.add_argument("--shard", type=int, help="print the -run pattern of this shard (0-based)")
    group.add_argument("--check", action="store_true", help="prove the shards cover every test exactly once")
    args = parser.parse_args()
    if args.shards < 1:
        sys.exit("test-shard: --shards must be at least 1")
    if args.check_log is not None and args.shard is None:
        parser.error("--check-log requires --shard")

    names = tests(args.package, args.go, args.race)
    buckets = [[] for _ in range(args.shards)]
    for name in names:
        buckets[shard_of(name, args.shards)].append(name)

    if args.check or args.race:
        patterns = [re.compile(pattern(bucket)) for bucket in buckets if bucket]
        invalid = [name for name in names if sum(bool(regex.fullmatch(name)) for regex in patterns) != 1]
        if invalid:
            sys.exit(f"test-shard: {args.package} tests must match exactly one shard: {', '.join(invalid[:10])}")
        sizes = ", ".join(str(len(bucket)) for bucket in buckets)
        print(f"test-shard: {len(names)} tests of {args.package} in {args.shards} shards ({sizes}), each exactly once",
              file=sys.stdout if args.check else sys.stderr)
    if args.check:
        return 0

    if not 0 <= args.shard < args.shards:
        sys.exit(f"test-shard: --shard must be in 0..{args.shards - 1}")
    bucket = buckets[args.shard]
    if args.check_log is not None:
        check_log(args.check_log, bucket)
        return 0
    # An empty shard would match every test with an empty pattern; say so instead.
    print(pattern(bucket) if bucket else "^$")
    return 0


if __name__ == "__main__":
    sys.exit(main())
