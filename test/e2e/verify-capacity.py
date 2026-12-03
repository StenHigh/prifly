#!/usr/bin/env python3
"""What a second Run meets while the first one is still running.

Parallel Runs are opened by the claim rule, and two more things stand between a
second Run and the machine: one authority drives one Run at a time, and it
admits a bounded number of attempts. The first is what a reader actually hits,
and its refusal carried no message at all until this check was written.

The fixture's shell step holds its admission slot until the test signals it.
The fixture uses a native worker and observes how another Run meets a full
authority while the first worker is still running.

Requires an explicitly built binary. Pass --target to keep the project for inspection.
"""

import argparse
import hashlib
import json
from pathlib import Path
import shlex
import subprocess
import sys
import tempfile
import time

from fixture_environment import cli_environment, scratch_root

READY_TIMEOUT_SECONDS = 30
WORKER_TIMEOUT_SECONDS = 120
STATE_REFUSAL, USAGE_REFUSAL = 3, 2


def main():
    if not __debug__:
        raise RuntimeError("Verification requires enabled Python assertions")
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True, type=Path)
    parser.add_argument("--target", type=Path, help="absent or empty directory; otherwise a new temporary project")
    args = parser.parse_args()
    binary = args.binary.resolve(strict=True)
    binary_digest = hashlib.sha256(binary.read_bytes()).hexdigest()
    target = (args.target or Path(tempfile.mkdtemp(prefix="prifly-capacity-", dir=scratch_root()))).resolve()
    if target.exists() and (not target.is_dir() or any(target.iterdir())):
        parser.error("target must be absent or empty; no existing project files were changed")
    fixture = Path(__file__).resolve().parents[2] / "test/fixtures/foundation/create-demo.py"
    subprocess.run([sys.executable, "-B", str(fixture), "--binary", str(binary), "--target", str(target)], check=True, timeout=120, stdout=subprocess.PIPE)

    signal = target / "release-holder"
    (target / "scripts/slow-step.sh").write_text(f"""#!/bin/sh
set -eu
cat >/dev/null
while [ ! -f {shlex.quote(str(signal))} ]; do
  sleep 0.05
done
printf '{{"schema_version":"1","run_id":"%s","step_instance_id":"%s","attempt_id":"%s","envelope_digest":"%s","verdict":"pass","outputs":{{}},"evidence_refs":[],"effect_receipt_refs":[],"summary":"Slow process completed."}}\\n' \\
  "$PRIFLY_RUN_ID" "$PRIFLY_STEP_ID" "$PRIFLY_ATTEMPT_ID" "$PRIFLY_ENVELOPE_DIGEST" >&3
""")
    settings_path = target / "prifly.json"
    settings = json.loads(settings_path.read_text())
    executor = settings["configuration"]["executors"]["demo:step/shell"]
    executor["args"] = ["slow-step.sh"]
    executor["files"] = {"slow-step.sh": "scripts/slow-step.sh"}
    executor["timeout_ms"] = WORKER_TIMEOUT_SECONDS * 1000
    settings_path.write_text(json.dumps(settings, ensure_ascii=False, indent=2) + "\n")

    def cli(*arguments, expect=0, timeout=120):
        command = subprocess.run([str(binary), "--project", str(target), "--json", *arguments], env=cli_environment(), capture_output=True, text=True, timeout=timeout)
        assert command.returncode == expect, f"CLI {arguments[:2]} exited {command.returncode}, wanted {expect}: {command.stderr[:400]}"
        stream = command.stdout if expect == 0 else command.stderr
        return json.loads(stream.strip().splitlines()[-1]) if stream.strip() else {}

    # The whole answer is pinned, so a new key cannot arrive unnoticed and an old
    # one cannot leave. `would_refuse` is the reading that used to be obtainable
    # only by attempting a start -- and that refusal creates and queues a Run, so
    # asking the question changed its answer, which is why nothing compared this
    # refusal between releases.
    idle = cli("capacity", "show")
    assert idle == {"schema_version": "1", "capacity": 1, "held": {}, "waiting": {}, "available": 1, "would_refuse": "", "resources": {}}, f"a fresh authority does not admit exactly one attempt: {idle}"

    holder = subprocess.Popen([str(binary), "--project", str(target), "--json", "run", "start", "--workflow", "workflows/shell.json",
                               "--brief", "brief.json", "--command-id", "command:capacity-holder", "--drive"],
                              env=cli_environment(), stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    try:
        deadline, held = time.monotonic() + READY_TIMEOUT_SECONDS, {}
        while time.monotonic() < deadline:
            if holder.poll() is not None:
                break
            held = cli("capacity", "show")["held"]
            if held:
                break
            time.sleep(0.2)
        assert len(held) == 1, f"a driven attempt never took the single slot: {held}"
        # With the only slot taken, the read must name the refusal a start would
        # meet -- while creating nothing, unlike the start that would prove it.
        full = cli("capacity", "show")
        assert full["available"] == 0 and full["would_refuse"] == "capacity_conflict", f"a full authority did not name the refusal: {full}"
        assert full["waiting"] == {}, f"reading the capacity joined the admission queue: {full['waiting']}"

        # A second Run is no longer held back by the first one's driver: until
        # 0.13.71 one driver lock served the whole authority and this start was
        # refused as driver_already_active. It now reaches admission, which
        # refuses on the single slot -- and says the Run was created and waits.
        refused = cli("run", "start", "--workflow", "workflows/shell.json", "--brief", "brief.json",
                      "--command-id", "command:capacity-second", "--drive", expect=STATE_REFUSAL, timeout=60)
        assert refused["code"] == "capacity_conflict", refused
        assert refused["violations"] == [], refused["violations"]
        detail = refused["message"]
        assert "admits 1 attempt at a time" in detail, detail
        assert "was created and keeps its place in the admission queue" in detail, detail
        assert "flock" not in detail and "resource temporarily unavailable" not in detail.lower(), f"the cause's own text leaked: {detail}"
    finally:
        try:
            signal.touch()
            _, stderr = holder.communicate(timeout=WORKER_TIMEOUT_SECONDS + 10)
        except (OSError, subprocess.TimeoutExpired):
            holder.kill()
            holder.communicate()
            raise
    assert holder.returncode == 0, f"the holding Run failed: {stderr[:300]}"
    freed = cli("capacity", "show")
    assert freed["held"] == {}, "a settled attempt kept its slot"
    assert freed["available"] == 1 and freed["would_refuse"] == "", f"a freed slot still reads as refused: {freed}"

    # The bound is authority state: it moves only with a stated reason, and a
    # refused change leaves it where it was.
    assert cli("capacity", "set", "--capacity", "4", expect=USAGE_REFUSAL)["code"] == "invalid_usage"
    assert cli("capacity", "show")["capacity"] == 1, "a refused capacity change still moved the bound"
    cli("capacity", "set", "--capacity", "2", "--reason", "verification: two attempts side by side")
    assert cli("capacity", "show")["capacity"] == 2, "the raised bound was not recorded"

    report = {"binary_sha256": binary_digest, "project": str(target), "release": "signal", "outcome": "passed"}
    results = target / "verification"
    results.mkdir()
    (results / "summary.json").write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
    print(json.dumps(report, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
