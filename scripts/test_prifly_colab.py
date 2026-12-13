import fcntl
import hashlib
import io
import json
import os
from pathlib import Path
import re
import signal
import sys
import subprocess
import tarfile
import tempfile
from concurrent.futures import ThreadPoolExecutor
import time
import unittest
from unittest.mock import patch

from prifly_colab import BeforeDispatch, Colab, CommandTimeout, Refusal, recover, run_job, settings
import prifly_colab_remote as remote
from prifly_colab_snapshot import confirmed_no_dispatch, identity, save, strict_json, verify_archive
from prifly_colab_worker import cloud_result, dispatch, local_result, result_for


IDLE_SAMPLE = {"balance": 900, "assignments": 0, "rate": 0}
ACTIVE_SAMPLE = {"balance": 880, "assignments": 1, "rate": 80}


def fixture_report(job, snapshot, code=0):
    stdout = "--- PASS: TestConciseWorkflowYAMLCompilesToTheSameRevision (0.01s)"
    if snapshot and snapshot["suite"] == "go-test":
        stdout = "ok  github.com/stenhigh/prifly/internal/flow  0.01s"
    return {"job": job, "snapshot": snapshot, "outcome": "tests", "exit_code": code,
            "test_uid": 1000, "test_gid": 1000, "cpu_count": 2, "temporary_directory_mode": "0750",
            "setup_seconds": 2, "test_seconds": 0.1, "stderr": "",
            "stdout": stdout}


FAKE = """#!/usr/bin/env python3
import ast
import hashlib
import json
from pathlib import Path
import shutil
import sys
import time

root = Path(sys.argv[2]).parent
state = root / 'fake-session'
mode = (root / 'mode').read_text()
with (root / 'calls').open('a') as log:
    log.write(' '.join(sys.argv[3:]) + '\\n')
command, *args = sys.argv[3:]
name = state.read_text() if state.exists() else ''
if command in {'usage', 'sessions'}:
    if (root / 'stopped').exists():
        point = 'after-stop'
    elif (root / 'uploaded').exists():
        point = 'running'
    elif name:
        point = 'allocated'
    else:
        point = 'preflight'
    if command == 'sessions' and point == 'running' and mode == 'slow_cancel':
        time.sleep(6)
    if command == 'usage' and point == 'running' and not (root / 'checked-upload').exists():
        point = 'upload'
        (root / 'checked-upload').touch()
    if command == 'usage' and point == 'running' and mode in {'wait_for_usage', 'late_limit', 'cancel'}:
        while not (root / 'executing').exists():
            time.sleep(0.01)
    fault = root / (command + '-' + point)
    if fault.exists():
        if fault.read_text() == 'once':
            fault.unlink()
        (root / ('delayed-' + fault.name)).touch()
        raise SystemExit(124)
    if command == 'usage' and point == 'running':
        (root / 'sampled').touch()
def line(status=False):
    return f'[{name}] endpoint-1 | Hardware: CPU | Shape: Standard | Variant: DEFAULT'
if mode == 'update_banner' and command in {'sessions', 'status', 'usage'}:
    print('[colab] A new version of Colab CLI is available: 0.8.1 (current: v1)')
    print("[colab] Run 'colab update' to update.")
    print('[colab] To silence this check, set "enable_update_check": false in ~/.config/colab-cli/settings.json')
    print()
if mode == 'unknown_inventory' and command == 'sessions':
    print('[colab] Unable to enumerate assignments')
if command == 'version':
    print('Version: v1')
elif command == 'usage':
    balance = '599.99' if name and mode == 'exhausted' else '600.00'
    if (root / 'stopped').exists():
        balance = '599.98' if mode == 'wait_for_usage' and (root / 'remote-report').exists() else '599.99'
    print(f'Current balance: {balance} compute units')
    limited = mode == 'limit' or (mode == 'late_limit' and point == 'running') or (mode == 'upload_limit' and point == 'upload')
    idle = '0.09' if mode == 'nonzero_rate' or (mode == 'rate_changed' and (root / 'baseline').exists()) else '0.00'
    if mode == 'rate_changed':
        (root / 'baseline').touch()
    print('Usage rate: ' + (('0.09' if limited else '0.08') if name else idle) + '/hr')
    print('Active assignments: ' + ('1' if name else '0'))
elif command == 'sessions':
    nearby = (root / 'nearby').exists()
    if not name and not nearby:
        print('[colab] No active sessions found on server.')
    if name:
        print(line())
    if nearby:
        print('[another] endpoint-2 | Hardware: CPU | Shape: Standard | Variant: DEFAULT')
elif command == 'new':
    assert args[0] == '-s'
    if mode == 'declined':
        print('[colab] Allocation refused (precondition failed).', file=sys.stderr)
        raise SystemExit(1)
    if mode == 'replace_source':
        (root.parent / 'snapshot' / 'source.tar').write_bytes(b'changed after admission')
    if mode == 'unknown_create':
        state.write_text('?')
        raise SystemExit(1)
    state.write_text(args[1])
elif command == 'status':
    assert args == ['-s', name]
    if mode == 'resume' and not (root / 'observed').exists():
        (root / 'observed').touch()
        print(line(True) + ' | Status: BUSY')
        raise SystemExit(0)
    if mode == 'lost_status' and (root / 'uploaded').exists():
        raise SystemExit(124)
    if mode == 'changed_binding' and (root / 'uploaded').exists():
        print(line(True).replace('endpoint-1', 'endpoint-2') + ' | Status: IDLE')
    else:
        print(line(True) + ' | Status: IDLE')
elif command == 'upload':
    (root / 'uploaded').touch()
    assert args[0:2] == ['-s', name] and args[-1].startswith(name + '-source-')
    if mode == 'replace_source':
        expected = json.loads((root.parent / 'snapshot' / 'source.json').read_text())['sha256']
        assert hashlib.sha256(Path(args[-2]).read_bytes()).hexdigest() == expected
elif command == 'exec':
    assert args[0:2] == ['-s', name] and args[2:4] == ['--timeout', '0']
    (root / 'executing').touch()
    if mode in {'late_limit', 'cancel', 'slow_cancel'}:
        time.sleep(15)
    if mode == 'wait_for_usage':
        while not (root / 'sampled').exists():
            time.sleep(0.01)
    if mode == 'nearby':
        (root / 'nearby').touch()
    if mode == 'interrupted':
        state.unlink()
        raise SystemExit(1)
    request = ast.literal_eval(Path(args[-1]).read_text().splitlines()[0].split(' = ', 1)[1])
    report = FIXTURE_REPORT
    report.update(job=request['job'], snapshot=request['snapshot'], exit_code=1 if mode == 'tests_fail' else 0)
    if mode == 'partial':
        del report['stderr']
    if mode == 'lost_exec':
        (root / 'delayed').write_text(json.dumps(report))
        raise SystemExit(1)
    data = json.dumps(report)
    if mode == 'ambiguous_report':
        data = '{"exit_code":1,' + data[1:]
    (root / 'remote-report').write_text(data)
elif command == 'download':
    assert args[0:2] == ['-s', name]
    if mode == 'download_once' and not (root / 'downloaded').exists():
        (root / 'downloaded').touch()
        Path(args[-1]).write_text('partial')
        raise SystemExit(1)
    if mode in {'download_fails', 'cancel', 'limit'}:
        raise SystemExit(1)
    shutil.copyfile(root / 'remote-report', args[-1])
elif command == 'stop':
    assert args == ['-s', 'endpoint-1']
    if mode != 'stop_unknown':
        state.unlink()
        (root / 'stopped').touch()
        if mode == 'lost_stop_reply':
            raise SystemExit(124)
else:
    raise AssertionError(command)
"""


class ColabPilotTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        root = Path(self.temp.name)
        self.snapshot = root / "snapshot"
        self.snapshot.mkdir()
        self.archive = self.snapshot / "source.tar"
        self.write_archive("prifly/go.mod")
        self.manifest = {
            "revision": "a" * 40, "sha256": hashlib.sha256(self.archive.read_bytes()).hexdigest(), "suite": "go-smoke",
        }
        (self.snapshot / "source.json").write_text(json.dumps(self.manifest))
        cli = root / "colab"
        cli.write_text(FAKE.replace("FIXTURE_REPORT", repr(fixture_report(None, None))))
        cli.chmod(0o700)
        config = root / "account.json"
        config.write_text(json.dumps({
            "cli": str(cli), "version": "v1", "auth_home": str(root), "account_state": str(root / "state"),
            "max_rate_milliunits_per_hour": 80, "no_paid_overage": True, "snapshot": self.manifest,
        }))
        self.colab = Colab(settings(config))
        self.mode("ok")

    def mode(self, value):
        (self.colab.root / "mode").write_text(value)

    def write_archive(self, name):
        with tarfile.open(self.archive, "w") as archive:
            data = b"module example.org/prifly\n"
            entry = tarfile.TarInfo(name)
            entry.size = len(data)
            archive.addfile(entry, io.BytesIO(data))

    def run_job(self, activation="activation:a"):
        return run_job(self.colab, self.snapshot, "run:test", activation, 120, 40)

    def operations(self):
        return [line.split()[0] for line in (self.colab.root / "calls").read_text().splitlines()]

    def test_cleanup_write_failure_cannot_suppress_stop_or_release_reservation(self):
        def fail_cleanup(path, record):
            if record["phase"] in ("stopping", "stopped"):
                raise OSError("disk full")
            save(path, record)

        with patch("prifly_colab.save", side_effect=fail_cleanup), self.assertRaises(OSError):
            self.run_job()
        self.assert_single_submission()
        self.assertTrue(self.colab.unsettled())
        self.assertEqual(self.run_job()["phase"], "stopped")
        self.assertFalse(self.colab.unsettled())
        self.assert_single_submission()

    def managed_command(self):
        script = Path(__file__).with_name("prifly_colab.py")
        job = identity("run:test", "activation:a", self.manifest)
        return [sys.executable, "-B", str(script), "execute", "--profile", "cpu", "--auth-ref",
                   str(self.colab.root.parent / "account.json"), "--snapshot", str(self.snapshot),
                   "--run-id", "run:test", "--activation-id", "activation:a", "--attempt-id", "one",
                   "--job-id", job, "--timeout-seconds", "120", "--budget-milliunits", "40"]

    def test_pre_dispatch_refusals_identify_the_admitted_job(self):
        command = self.managed_command()
        job = command[command.index("--job-id") + 1]
        for seconds in ("1", "50", "120"):
            command[command.index("--timeout-seconds") + 1] = seconds
            if seconds == "120":
                config = self.colab.root.parent / "account.json"
                save(config, {**self.colab.config, "snapshot": {**self.manifest, "suite": "go-test"}})
            result = json.loads(subprocess.check_output(command))
            self.assertEqual((result["job"], result["outcome"], result["reservation"]), (job, "provider_declined", 0))
        self.assertFalse((self.colab.root / "calls").exists())

    def test_lock_race_returns_decline_only_before_dispatch(self):
        command = self.managed_command()
        job = command[command.index("--job-id") + 1]
        with (self.colab.root / "account.lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            result = subprocess.run(command, capture_output=True, check=True)
            self.assertEqual(json.loads(result.stdout)["outcome"], "provider_declined")
            save(self.colab.root / (job + ".job.json"),
                 {"job": job, "phase": "stopped", "outcome": "provider_declined", "reservation": 0, "attempt": "old"})
            self.assertEqual(json.loads(subprocess.check_output(command))["outcome"], "provider_declined")
            self.executing_job(100)
            result = subprocess.run(command, capture_output=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(result.stdout, b"")
        self.assertFalse((self.colab.root / "calls").exists())

    def test_unconfirmed_overage_ban_blocks_cli(self):
        config = Path(self.temp.name) / "account.json"
        config.write_text(json.dumps({**self.colab.config, "no_paid_overage": False}))
        with self.assertRaisesRegex(Refusal, "paid overage disabled"):
            settings(config)
        self.assertFalse((self.colab.root / "calls").exists())

    def test_pass_and_test_failure_preserve_exit_codes_and_cleanup(self):
        for i, mode, code in [(1, "ok", 0), (2, "tests_fail", 1)]:
            with self.subTest(mode=mode):
                self.mode(mode)
                record = self.run_job(f"activation:{i}")
                self.assertEqual(record["report"]["exit_code"], code)
                self.assertEqual(record["profile"], "cpu")
                self.assertEqual(record["phase"], "stopped")
                calls = self.operations()
                filtered = [op for op in calls if op not in {"usage", "sessions", "version"}]
                self.assertEqual(filtered[-6:], ["new", "status", "upload", "exec", "download", "stop"])
                self.assertGreaterEqual(len(record["samples"]), 3)
                self.assertEqual(self.run_job(f"activation:{i}"), record)
                self.assertEqual(self.operations().count("new"), i)

    def test_update_banner_does_not_hide_session_state(self):
        self.mode("update_banner")
        record = self.run_job()
        self.assertEqual(record["outcome"], "passed")
        self.assertEqual(record["phase"], "stopped")
        self.assertEqual(self.operations().count("stop"), 1)

    def test_unrecognized_inventory_still_blocks_allocation(self):
        self.mode("unknown_inventory")
        with self.assertRaisesRegex(Refusal, "session inventory is unknown"):
            self.run_job()
        self.assertNotIn("new", self.operations())

    def test_unknown_creation_blocks_other_runs_and_does_not_repeat(self):
        self.mode("unknown_create")
        with self.assertRaisesRegex(Refusal, "creation outcome is unknown"):
            self.run_job()
        with self.assertRaisesRegex(Refusal, "creation outcome is unknown"):
            self.run_job()
        with self.assertRaisesRegex(Refusal, "unsettled reservation"):
            self.run_job("activation:other")
        calls = self.operations()
        self.assertEqual(calls.count("new"), 1)
        self.assertNotIn("stop", calls)

    def test_stop_reconciliation_retains_the_report_without_second_execution(self):
        self.mode("stop_unknown")
        with self.assertRaisesRegex(Refusal, "stop is unconfirmed"):
            self.run_job()
        self.mode("ok")
        self.archive.unlink()
        job = next(self.colab.root.glob("*.job.json")).name.removesuffix(".job.json")
        recovered = recover(self.colab, job)
        self.assertEqual(recovered["report"]["exit_code"], 0)
        self.assertEqual(recovered["phase"], "stopped")
        self.assertEqual(self.operations().count("new"), 1)
        self.assertEqual(self.operations().count("exec"), 1)
        self.assertEqual(self.operations().count("stop"), 2)

    def test_transient_report_failure_retries_only_download(self):
        self.mode("download_once")
        record = self.run_job()
        self.assertEqual(record["outcome"], "passed")
        self.assertEqual(record["phase"], "stopped")
        calls = self.operations()
        for op in ("new", "exec", "stop"):
            self.assertEqual(calls.count(op), 1)
        self.assertEqual(calls.count("download"), 2)
        self.assertLess(calls.index("download") + 1, calls.index("stop"))

    def test_interruption_and_download_failure_are_not_results(self):
        for i, mode in enumerate(["interrupted", "download_fails"]):
            with self.subTest(mode=mode):
                self.mode(mode)
                record = self.run_job(f"activation:{i}")
                self.assertEqual(record["phase"], "stopped")
                self.assertIsNone(record["report"])

    def test_cancel_stops_the_owned_session(self):
        self.mode("cancel")
        with ThreadPoolExecutor(max_workers=1) as executor:
            future = executor.submit(self.run_job)
            deadline = time.monotonic() + 70
            while not (self.colab.root / "executing").exists() and not future.done() and time.monotonic() < deadline:
                time.sleep(0.01)
            self.assertTrue((self.colab.root / "executing").exists())
            self.colab.interrupted = True
            record = future.result(timeout=50)
        self.assertEqual(record["outcome"], "cloud_failed")
        self.assertEqual(record["phase"], "stopped")
        self.assertIn("stop", self.operations())

    def test_usage_monitor_allows_slow_cli_within_execution_deadline(self):
        call = self.colab.call
        observed = []

        def slow_usage(command, *args, timeout=8):
            if command == "usage" and (self.colab.root / "fake-session").exists():
                observed.append(timeout)
                if timeout < 9:
                    raise Refusal("usage timed out")
            return call(command, *args, timeout=timeout)

        with patch.object(self.colab, "call", side_effect=slow_usage), patch("prifly_colab.time") as clock:
            clock.monotonic.return_value = 0
            record = run_job(self.colab, self.snapshot, "run:test", "activation:slow", 65, 40)
        self.assertEqual(record["outcome"], "passed")
        self.assertTrue(observed)
        self.assertLessEqual(max(observed), 15)
        self.assertEqual(self.operations().count("exec"), 1)
        self.assertEqual(self.operations().count("stop"), 1)

    def delayed_reads(self, **faults):
        # Have the fake CLI select the exact failing call. Inject TimeoutExpired at
        # the subprocess boundary so these tests don't depend on host startup time.
        for point, duration in faults.items():
            (self.colab.root / point.replace("_", "-")).write_text(duration)
        run = subprocess.run

        def run_with_timeout(args, **kwargs):
            try:
                return run(args, **kwargs)
            except subprocess.CalledProcessError as exc:
                if exc.returncode != 124:
                    raise
                raise subprocess.TimeoutExpired(args, kwargs["timeout"]) from exc

        return patch("subprocess.run", side_effect=run_with_timeout)

    def assert_single_submission(self):
        calls = self.operations()
        for op in ("new", "upload", "exec", "stop"):
            self.assertEqual(calls.count(op), 1, calls)
        stops = [line for line in (self.colab.root / "calls").read_text().splitlines() if line.startswith("stop ")]
        self.assertEqual(stops, ["stop -s endpoint-1"])
        self.assertFalse((self.colab.root / "fake-session").exists())

    def test_transient_timeouts_resume_the_same_execution_and_reservation(self):
        self.mode("wait_for_usage")
        self.colab.config["max_rate_milliunits_per_hour"] = 100
        with self.delayed_reads(usage_running="once", sessions_allocated="once", sessions_running="once",
                                sessions_after_stop="once", usage_after_stop="once"):
            result = run_job(self.colab, self.snapshot, "run:test", "activation:a", 2160, 60)
        self.assertEqual(result["outcome"], "passed")
        self.assertEqual(result["phase"], "stopped")
        self.assertEqual(result["reservation"], 60)
        self.assertEqual(result["measured_milliunits"], 20)
        self.assertEqual(len(list(self.colab.root.glob("delayed-*"))), 5)
        self.assertEqual(len(list(self.colab.root.glob("*.job.json"))), 1)
        self.assertLess(self.operations().index("download"), self.operations().index("stop"))
        self.assertFalse(self.colab.unsettled())
        self.assertEqual(self.run_job(), result)
        self.assert_single_submission()

    def test_inventory_outage_stops_only_saved_endpoint_and_holds_budget_until_confirmed(self):
        self.mode("nearby")
        with self.delayed_reads(sessions_running="always", sessions_after_stop="always"):
            with self.assertRaises(Refusal):
                self.run_job()
        self.assert_single_submission()
        journal = next(self.colab.root.glob("*.job.json"))
        pending = json.loads(journal.read_text())
        self.assertEqual(pending["reservation"], 10)
        self.assertTrue(self.colab.unsettled())
        with self.assertRaisesRegex(Refusal, "unsettled reservation"):
            self.run_job("activation:another")
        (self.colab.root / "sessions-after-stop").unlink()
        with self.delayed_reads(usage_after_stop="always"):
            with self.assertRaises(Refusal):
                recover(self.colab, pending["job"])
        self.assertTrue(self.colab.unsettled())
        (self.colab.root / "usage-after-stop").unlink()
        recovered = recover(self.colab, pending["job"])
        self.assertEqual(recovered["outcome"], "passed")
        self.assertEqual(recovered["reservation"], pending["reservation"])
        self.assertIsNone(recovered["measured_milliunits"])
        self.assertFalse(self.colab.unsettled())
        self.assertEqual(self.colab.sessions(), [("another", "endpoint-2", "CPU")])
        self.assert_single_submission()

    def test_persistent_usage_timeout_aborts_instead_of_running_unmonitored(self):
        self.mode("wait_for_usage")
        with self.delayed_reads(usage_running="always"):
            result = self.run_job()
        self.assertEqual(result["phase"], "stopped")
        self.assertEqual(result["outcome"], "cloud_failed")
        self.assertIn("usage", result["execution_error"])
        self.assertEqual(self.operations().count("usage"), 7)
        self.assert_single_submission()

    def test_rate_limit_still_applies_after_usage_timeout(self):
        self.mode("late_limit")
        with self.delayed_reads(usage_running="once"):
            result = self.run_job()
        self.assertEqual(result["outcome"], "cloud_failed")
        self.assertIn("rate ceiling", result["execution_error"])
        self.assert_single_submission()

    def test_lost_stop_reply_is_confirmed_without_another_stop(self):
        self.mode("lost_stop_reply")
        with self.delayed_reads(sessions_after_stop="once"):
            record = self.run_job()
        self.assertEqual(record["phase"], "stopped")
        self.assertEqual(record["outcome"], "passed")
        self.assertFalse(self.colab.unsettled())
        self.assert_single_submission()

    def test_changed_binding_never_redirects_download_or_stop(self):
        self.mode("changed_binding")
        with self.delayed_reads(sessions_running="always"):
            record = self.run_job()
        self.assertEqual(record["outcome"], "cloud_failed")
        self.assertNotIn("download", self.operations())
        self.assert_single_submission()

    def test_stop_uses_saved_id_when_inventory_and_status_time_out(self):
        self.mode("lost_status")
        with self.delayed_reads(sessions_running="always"):
            record = self.run_job()
        self.assertEqual(record["phase"], "stopped")
        self.assertEqual(record["outcome"], "cloud_failed")
        self.assertNotIn("download", self.operations())
        self.assert_single_submission()

    def test_inventory_timeout_after_new_uses_verified_status_only_for_cleanup(self):
        with self.delayed_reads(sessions_allocated="always"):
            result = self.run_job()
        self.assertEqual(result["phase"], "stopped")
        self.assertEqual(result["outcome"], "cloud_failed")
        self.assertEqual(result["endpoint"], "endpoint-1")
        self.assertEqual(self.operations().count("new"), 1)
        self.assertNotIn("exec", self.operations())
        self.assertEqual(self.operations().count("stop"), 1)
        self.assertFalse((self.colab.root / "fake-session").exists())

    def test_unknown_budget_prevents_submission_after_preflight_timeouts(self):
        with self.delayed_reads(usage_preflight="always"):
            with self.assertRaisesRegex(Refusal, "usage"):
                self.run_job()
        self.assertEqual(self.operations(), ["version", "usage", "usage"])
        self.assertFalse(self.colab.unsettled())

    def test_timeout_recovery_does_not_raise_the_budget(self):
        with self.delayed_reads(usage_preflight="once", sessions_preflight="once"):
            with self.assertRaisesRegex(Refusal, "insufficient budget"):
                run_job(self.colab, self.snapshot, "run:test", "activation:a", 2160, 47)
        self.assertNotIn("new", self.operations())
        self.assertFalse(self.colab.unsettled())

    def test_deadline_stops_the_owned_session(self):
        self.mode("wait_for_usage")
        # Advance only the adapter clock when the monitoring call times out.
        # A loaded host may take more than a second just to start the fake CLI.
        with patch("prifly_colab.time") as clock, self.delayed_reads(usage_running="once"):
            delayed = self.colab.root / "delayed-usage-running"
            clock.monotonic.side_effect = lambda: 70 if delayed.exists() else 0
            record = self.run_job()
        self.assertEqual(record["outcome"], "cloud_failed")
        self.assertEqual(record["phase"], "stopped")
        self.assertIn("deadline", record["execution_error"])
        self.assertFalse((self.colab.root / "sampled").exists())
        self.assert_single_submission()

    def test_late_cleanup_prioritizes_stop_and_keeps_reservation_for_later_checks(self):
        self.mode("wait_for_usage")
        with patch("prifly_colab.time") as clock, self.delayed_reads(usage_running="once"):
            delayed = self.colab.root / "delayed-usage-running"
            # The host resumes with five seconds left, too late for all final reads.
            clock.monotonic.side_effect = lambda: 115 if delayed.exists() else 0
            with self.assertRaisesRegex(Refusal, "sessions"):
                self.run_job()
        self.assert_single_submission()
        self.assertTrue(self.colab.unsettled())
        self.assertEqual(self.run_job()["phase"], "stopped")
        self.assertFalse(self.colab.unsettled())
        self.assert_single_submission()

    def test_nonzero_rate_prevents_probe_and_allocation(self):
        self.mode("nonzero_rate")
        self.assertEqual(self.colab.probe()["availability"], "busy")
        with self.assertRaises(BeforeDispatch):
            self.run_job()
        self.assertNotIn("new", self.operations())
        self.assertFalse(list(self.colab.root.glob("*.job.json")))

    def test_rate_changed_after_probe_blocks_new(self):
        self.mode("rate_changed")
        with self.assertRaises(BeforeDispatch):
            self.run_job()
        self.assertEqual(self.operations().count("usage"), 2)
        self.assertNotIn("new", self.operations())
        self.assertFalse(list(self.colab.root.glob("*.job.json")))

    def test_ambiguous_download_still_stops_session(self):
        self.mode("ambiguous_report")
        result = self.run_job()
        self.assertEqual(result["outcome"], "cloud_failed")
        self.assertEqual(result["phase"], "stopped")
        self.assertIsNone(result["report"])
        self.assert_single_submission()

    def test_duplicate_overage_setting_or_journal_never_permits_execution(self):
        path = self.colab.root.parent / "account.json"
        path.write_text('{"no_paid_overage":false,' + path.read_text()[1:])
        with self.assertRaises(ValueError):
            settings(path)
        job = identity("run:test", "activation:a", self.manifest)
        (self.colab.root / (job + ".job.json")).write_text(
            '{"phase":"executing","phase":"stopped","reservation":0,"outcome":"provider_declined"}')
        with self.assertRaises(ValueError):
            self.run_job()
        self.assertFalse((self.colab.root / "calls").exists())

    def test_rate_ceiling_stops_the_owned_session(self):
        self.mode("limit")
        record = self.run_job()
        self.assertEqual(record["outcome"], "cloud_failed")
        self.assertEqual(record["phase"], "stopped")
        self.assertIn("rate ceiling", record["execution_error"])

        self.assertNotIn("upload", self.operations())
        self.assertNotIn("exec", self.operations())
        self.assertEqual(self.operations().count("stop"), 1)

    def test_rate_checked_during_upload_before_execution(self):
        self.mode("upload_limit")
        record = self.run_job()
        self.assertEqual(record["outcome"], "cloud_failed")
        self.assertEqual(self.operations().count("upload"), 1)
        self.assertNotIn("exec", self.operations())
        self.assertEqual(self.operations().count("stop"), 1)

    def test_reserved_budget_exhausted_before_upload(self):
        self.mode("exhausted")
        record = self.run_job()
        self.assertEqual(record["outcome"], "cloud_failed")
        self.assertEqual(record["measured_milliunits"], record["reservation"])
        self.assertNotIn("upload", self.operations())
        self.assertNotIn("exec", self.operations())
        self.assertEqual(self.operations().count("stop"), 1)

    def executing_job(self, remaining):
        self.mode("resume")
        job = identity("run:test", "activation:a", self.manifest)
        name = "prifly-" + job[:30]
        root = self.colab.root
        (root / "fake-session").write_text(name)
        record = {"phase": "executing", "name": name, "endpoint": "endpoint-1", "job": job,
                  "snapshot": self.manifest, "report": None, "rate_cap": 80, "reservation": 10,
                  "samples": [{"balance": 600000}], "expires_at": time.time() + remaining,
                  "monotonic_end": time.monotonic() + remaining}
        (root / (job + ".job.json")).write_text(json.dumps(record))

        return record

    def test_inconsistent_refusal_keeps_account_blocked(self):
        job = identity("run:test", "activation:a", self.manifest)
        save(self.colab.root / (job + ".job.json"), {
            "phase": "stopped", "job": job, "attempt": "old", "outcome": "provider_declined",
            "exec_exit_code": 0, "reservation": 99, "stop_requested": True,
        })
        self.assertTrue(self.colab.unsettled())
        with self.assertRaisesRegex(Refusal, "contradicts"):
            run_job(self.colab, self.snapshot, "run:test", "activation:a", 120, 40, attempt="new")
        self.assertFalse((self.colab.root / "calls").exists())

    def test_usage_after_allocation_blocks_refusal_and_redispatch(self):
        job = identity("run:test", "activation:a", self.manifest)
        save(self.colab.root / (job + ".job.json"), {
            "phase": "stopped", "job": job, "attempt": "old", "outcome": "provider_declined",
            "reservation": 0, "samples": [IDLE_SAMPLE, ACTIVE_SAMPLE],
        })
        self.assertTrue(self.colab.unsettled())
        with self.assertRaisesRegex(Refusal, "contradicts"):
            run_job(self.colab, self.snapshot, "run:test", "activation:a", 120, 40, attempt="new")
        self.assertFalse((self.colab.root / "calls").exists())

    def test_approved_version_is_published_by_probe(self):
        self.assertEqual(self.colab.probe()["version"], self.colab.config["version"])
        self.colab.config["version"] = "wrong"
        with self.assertRaisesRegex(Refusal, "approved version"):
            self.colab.probe()
        self.assertNotIn("new", self.operations())

    def test_version_timeout_cannot_strand_an_owned_session(self):
        for left in (-1, 110):
            with self.subTest(left=left):
                record = self.executing_job(left)
                (self.colab.root / "calls").write_text("")
                with patch.object(self.colab, "version", side_effect=CommandTimeout("version timeout")) as version:
                    result = recover(self.colab, record["job"])
                    self.assertEqual(version.call_count, int(left > 0))
                self.assertEqual(self.operations(), ["stop", "sessions", "usage"])
                self.assertEqual(result["phase"], "stopped")
                self.assertFalse(self.colab.unsettled())

    def worker_env(self):
        return {
            "PRIFLY_TEST_PROVIDER": "fake", "PRIFLY_TEST_PROFILE": "cpu",
            "PRIFLY_TEST_PROVIDER_CLI": str(Path(__file__).resolve().with_name("prifly_colab.py")),
            "PRIFLY_TEST_AUTH_REF": str(self.colab.root.parent / "account.json"),
            "PRIFLY_TEST_TIMEOUT_SECONDS": "120", "PRIFLY_TEST_BUDGET_MILLIUNITS": "40",
            "PRIFLY_TEST_STATE": str(self.colab.root.parent / "routes"),
            "PRIFLY_TEST_SNAPSHOT": json.dumps(self.manifest),
        }

    def test_bad_archive_is_a_settled_input_error_without_fallback(self):
        env = self.worker_env()
        env["PRIFLY_TEST_ALTERNATES"] = '[{"name":"must-not-run"}]'
        envelope = {"run_id": "run:test", "stage_activation_id": "activation:a", "attempt_id": "one"}
        archive = self.archive.read_bytes()
        self.archive.write_bytes(b"damaged")
        with patch.dict(os.environ, env, clear=True), patch("prifly_colab_worker.alternate_refusal") as probe:
            rejected = cloud_result(self.snapshot, envelope)
            self.assertEqual(rejected["outcome"], "input_rejected")
            self.assertEqual(rejected["reservation"], 0)
            self.assertFalse((self.colab.root / "calls").exists())
            self.archive.write_bytes(archive)
            self.assertEqual(cloud_result(self.snapshot, envelope), rejected)
            result = cloud_result(self.snapshot, {**envelope, "attempt_id": "two"})
            self.assertEqual(result["outcome"], "passed")
            probe.assert_not_called()
        self.assert_single_submission()

    def test_worker_recovers_failed_tests_after_missing_stop_confirmation(self):
        self.mode("tests_fail")
        envelope = {"run_id": "run:test", "stage_activation_id": "activation:a", "attempt_id": "one"}
        (self.colab.root / "sessions-after-stop").write_text("once")
        with patch.dict(os.environ, self.worker_env(), clear=True):
            # The child sees a failed inventory. Only the pinned recover
            # process sees the now empty inventory.
            result = cloud_result(self.snapshot, envelope)
            self.assertEqual(result["outcome"], "tests_failed")
            self.assertEqual(result["report"]["exit_code"], 1)
            self.assertEqual(self.operations().count("version"), 2)
            self.assertEqual(cloud_result(self.snapshot, envelope), result)
        self.assert_single_submission()

    def test_expiry_applies_to_every_unsettled_phase(self):
        for phase in ("creating", "allocated", "executing", "stopping", "execution_error"):
            with self.subTest(phase=phase):
                record = self.executing_job(120)
                record["expires_at"] = time.time() - 1
                expected = ["stop", "sessions", "usage"]
                if phase == "execution_error":
                    record["execution_error"] = "failed"
                else:
                    record["phase"] = phase
                if phase == "creating":
                    del record["endpoint"]
                    expected.insert(0, "sessions")
                save(self.colab.root / (record["job"] + ".job.json"), record)
                (self.colab.root / "calls").write_text("")
                result = recover(self.colab, record["job"])
                self.assertEqual(result["phase"], "stopped")
                self.assertEqual(result["outcome"], "cloud_failed")
                self.assertEqual(self.operations(), expected)

    def test_lost_exec_reply_waits_for_report_even_when_idle(self):
        self.mode("lost_exec")
        root = self.colab.root
        def finish(delay):
            self.assertFalse((root / "stopped").exists())
            (root / "delayed").replace(root / "remote-report")
        with patch("prifly_colab.time", wraps=time) as clock:
            clock.sleep.side_effect = finish
            result = self.run_job()
        self.assertEqual(result["outcome"], "passed")
        self.assertEqual(result["exec_exit_code"], 1)
        self.assertEqual(result["report"]["exit_code"], 0)
        self.assertEqual(self.operations().count("download"), 2)
        self.assert_single_submission()

    def test_lost_exec_reply_cannot_extend_work_or_reservation(self):
        self.mode("lost_exec")
        with patch("prifly_colab.time") as clock:
            clock.monotonic.return_value = 0
            def advance(delay):
                clock.monotonic.return_value += delay
            clock.sleep.side_effect = advance
            result = run_job(self.colab, self.snapshot, "run:test", "activation:a", 56, 40)
        self.assertEqual(clock.monotonic.return_value, 6)
        self.assertEqual(result["reservation"], 10)
        self.assertEqual(result["monotonic_end"], 56)
        self.assertEqual(result["outcome"], "cloud_failed")
        self.assertEqual(result["phase"], "stopped")
        self.assertEqual(self.run_job(), result)
        self.assert_single_submission()

    def test_expired_creation_cannot_stop_an_unrelated_session(self):
        record = self.executing_job(-1)
        record["phase"] = "creating"
        del record["endpoint"]
        save(self.colab.root / (record["job"] + ".job.json"), record)
        (self.colab.root / "fake-session").write_text("unrelated")
        with self.assertRaisesRegex(Refusal, "creation outcome is unknown"):
            recover(self.colab, record["job"])
        self.assertTrue(self.colab.unsettled())
        self.assertEqual(self.operations(), ["sessions"])

    def test_incomplete_report_is_never_successful(self):
        self.mode("partial")
        self.assertEqual(self.run_job()["outcome"], "cloud_failed")
        self.assert_single_submission()

    def test_restart_monitors_busy_session_without_redispatch(self):
        record = self.executing_job(110)
        root = self.colab.root
        job = record["job"]

        def finish(delay):
            self.assertLessEqual(delay, 5)
            (root / "remote-report").write_text(json.dumps(fixture_report(job, self.manifest, 1)))

        with patch("prifly_colab.time", wraps=time) as clock:
            clock.sleep.side_effect = finish
            result = self.run_job()
        self.assertEqual(result["outcome"], "tests_failed")
        self.assertEqual(result["reservation"], 10)
        self.assertEqual(result["expires_at"], record["expires_at"])
        self.assertEqual(self.operations(), ["version", "status", "usage", "download", "status", "usage",
                                             "download", "sessions", "stop", "sessions", "usage"])

    def test_worker_group_killed_during_slow_cleanup_keeps_owner_alive(self):
        self.mode("slow_cancel")
        root = self.colab.root
        worker = Path(__file__).resolve().parent
        env = {
            "PATH": os.defpath, "PRIFLY_TEST_PROVIDER": "fake",
            "PRIFLY_TEST_PROVIDER_CLI": str(worker / "prifly_colab.py"),
            "PRIFLY_TEST_AUTH_REF": str(root.parent / "account.json"),
            "PRIFLY_TEST_PROFILE": "cpu", "PRIFLY_TEST_TIMEOUT_SECONDS": "120",
            "PRIFLY_TEST_BUDGET_MILLIUNITS": "40", "PRIFLY_TEST_STATE": str(root.parent / "routes"),
            "PRIFLY_TEST_SNAPSHOT": json.dumps(self.manifest),
        }
        code = """from prifly_colab_worker import cloud_result, Path, sys
cloud_result(Path(sys.argv[1]), {"run_id":"run:test","stage_activation_id":"activation:a","attempt_id":"one"})
"""
        child = subprocess.Popen([sys.executable, "-B", "-c", code, str(self.snapshot)], cwd=worker,
                                 start_new_session=True, env=env)
        try:
            deadline = time.monotonic() + 35
            while not (root / "executing").exists():
                self.assertIsNone(child.poll())
                self.assertLess(time.monotonic(), deadline)
                time.sleep(0.05)
            os.killpg(child.pid, signal.SIGKILL)
            child.wait(timeout=5)
            journal = next(root.glob("*.job.json"))
            deadline = time.monotonic() + 40
            while json.loads(journal.read_text())["phase"] != "stopped":
                self.assertLess(time.monotonic(), deadline)
                time.sleep(0.1)
            self.assert_single_submission()
            self.assertEqual(json.loads(journal.read_text())["outcome"], "cloud_failed")
        finally:
            if child.poll() is None:
                child.kill()
                child.wait()

    def test_local_archive_rejection_allows_repair_without_execution(self):
        archive = self.archive.read_bytes()
        self.archive.write_bytes(b"damaged")
        with patch.dict(os.environ, self.worker_env(), clear=True), patch("prifly_colab_worker.execute") as run:
            rejected = local_result(self.snapshot, {"attempt_id": "one"})
            self.assertEqual(rejected["site"], "local")
            self.assertEqual(rejected["outcome"], "input_rejected")
            self.assertTrue(confirmed_no_dispatch(rejected, "one"))
            run.assert_not_called()
            self.archive.write_bytes(archive)
            run.return_value = fixture_report("two", self.manifest)
            self.assertEqual(local_result(self.snapshot, {"attempt_id": "two"})["outcome"], "passed")
            run.assert_called_once()

    def test_local_rejects_changed_suite_and_revision(self):
        with patch.dict(os.environ, {"PRIFLY_TEST_SNAPSHOT": json.dumps(self.manifest)}), patch("prifly_colab_worker.execute") as run:
            for change in ({"suite": "go-test"}, {"revision": "b" * 40}, {"sha256": "0" * 64}):
                (self.snapshot / "source.json").write_text(json.dumps({**self.manifest, **change}))
                with self.assertRaisesRegex(ValueError, "unapproved"):
                    local_result(self.snapshot, {"attempt_id": "attempt:a"})
            run.assert_not_called()

    def test_definitive_allocation_refusal_releases_the_reservation(self):
        self.mode("declined")
        record = self.run_job()
        self.assertEqual(record["outcome"], "provider_declined")
        self.assertFalse(self.colab.unsettled())
        self.assertNotIn("stop", self.operations())

    def test_only_new_attempt_can_recheck_a_declined_allocation(self):
        self.mode("declined")
        args = (self.colab, self.snapshot, "run:test", "activation:a", 120, 40)
        declined = run_job(*args, attempt="first")
        self.mode("ok")
        self.assertEqual(run_job(*args, attempt="first"), declined)
        accepted = run_job(*args, attempt="second")
        self.assertEqual(accepted["outcome"], "passed")
        self.assertEqual(run_job(*args, attempt="third"), accepted)
        self.assertEqual(accepted["job"], declined["job"])
        self.assertEqual(self.operations().count("new"), 2)
        self.assertEqual(self.operations().count("exec"), 1)
        self.assertEqual(self.operations().count("stop"), 1)

    def test_unrelated_session_remains_active(self):
        self.mode("nearby")
        record = self.run_job()
        self.assertEqual(record["outcome"], "passed")
        self.assertIsNone(record["measured_milliunits"])
        self.assertEqual(self.colab.sessions(), [("another", "endpoint-2", "CPU")])

    def test_upload_uses_the_verified_copy_after_source_changes(self):
        self.mode("replace_source")
        result = self.run_job()
        self.assertEqual(result["outcome"], "passed")
        self.assertEqual(self.archive.read_bytes(), b"changed after admission")

    def test_concurrent_operation_never_reaches_colab(self):
        with (self.colab.root / "account.lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            with self.assertRaisesRegex(Refusal, "active Colab operation"):
                self.run_job()
        self.assertFalse((self.colab.root / "calls").exists())

    def test_tampered_archive_or_forbidden_member_is_refused_before_allocation(self):
        self.write_archive("prifly/.git/config")
        with self.assertRaisesRegex(ValueError, "SHA-256"):
            self.run_job()
        digest = hashlib.sha256(self.archive.read_bytes()).hexdigest()
        with self.assertRaisesRegex(ValueError, "unapproved member"):
            verify_archive(self.archive, digest)
        self.assertFalse((self.colab.root / "calls").exists())


class RemoteUserTests(unittest.TestCase):
    def run_fixture(self, suite="go-test"):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = root / "source.tar"
            makefile = (
                b"test:\n"
                b"\t@id -u\n"
                b"\t@test $$(id -u) -ne 0\n"
                b"\t@mkdir -p .cache/go-build .cache/go-mod \"$$HOME/tmp\"\n"
                b"\t@mkdir \"$$HOME/locked\" && chmod 500 \"$$HOME/locked\"\n"
                b"\t@! touch \"$$HOME/locked/file\" 2>/dev/null\n"
            )
            with tarfile.open(source, "w") as archive:
                entry = tarfile.TarInfo("prifly/Makefile")
                entry.size = len(makefile)
                archive.addfile(entry, io.BytesIO(makefile))
            request = {"job": "fixture", "name": "fixture", "seconds": 20,
                       "snapshot": {"suite": suite, "sha256": remote.sha256(source)}}
            with patch.object(remote, "install_go", return_value=Path("/unused/go")):
                return remote.execute(request, source, root / "report.json")

    def test_truncated_output_cannot_hide_an_early_failure(self):
        def simulate_go(command, *, stdout, stderr, **kwargs):
            stream = stdout if name == "stdout" else stderr
            stream.write(b"FAIL\n" + b"x" * (192 * 1024) + b"\n")
            stdout.write(b"ok example.org/pkg 0.1s\n")
            return remote.subprocess.CompletedProcess(command, 0)

        for name in ("stdout", "stderr"):
            with self.subTest(stream=name), patch("subprocess.run", side_effect=simulate_go):
                report = self.run_fixture()
                self.assertEqual(remote.report_outcome(report, "fixture", report["snapshot"]), "cloud_failed")
                self.assertEqual(report["error"], "output_truncated")
                self.assertEqual(report["truncated_streams"], [name])
                self.assertEqual(report["process_exit_code"], 0)

    def test_make_runs_unprivileged_with_writable_caches(self):
        report = self.run_fixture()
        self.assertEqual(report["exit_code"], 0, report)
        self.assertGreater(report["test_uid"], 0)
        self.assertEqual(int(report["stdout"]), report["test_uid"])
        if os.geteuid() != 0:
            self.assertEqual(report["test_uid"], os.geteuid())

    def test_root_allows_group_to_open_job_directory_without_write_access(self):
        with tempfile.TemporaryDirectory() as directory, patch("os.geteuid", return_value=0), \
                patch("os.chown") as chown, patch("pwd.getpwnam") as account:
            account.return_value.pw_uid = 123
            account.return_value.pw_gid = 456
            root = Path(directory)
            repo, home = root / "prifly", root / "home"
            repo.mkdir()
            home.mkdir(mode=0o700)
            remote.test_identity(root, repo, home)
            chown.assert_any_call(root, -1, 456)
            self.assertEqual(root.stat().st_mode & 0o777, 0o750)
            self.assertEqual(home.stat().st_mode & 0o777, 0o700)
            self.assertEqual((repo / ".cache").stat().st_mode & 0o777, 0o700)

    def test_cli_permissions_requires_all_twelve_top_level_tests(self):
        names = remote.CLI_PERMISSION_TESTS
        self.assertEqual(len(set(names)), 12)

        def simulate_go(command, *, stdout, **kwargs):
            self.assertEqual(command[-1], "./cmd/prifly")
            pattern = re.compile(command[command.index("-run") + 1])
            self.assertTrue(all(pattern.search(name) for name in names))
            self.assertIsNone(pattern.search(names[0] + "Extra"))
            for name in passed:
                stdout.write(f"--- PASS: {name} (0.01s)\n".encode())
            return remote.subprocess.CompletedProcess(command, 0)

        for passed, outcome in [(names, "tests"), (names[:-1], "execution_failed")]:
            with self.subTest(count=len(passed)), patch("subprocess.run", side_effect=simulate_go):
                report = self.run_fixture("go-cli-permissions")
                self.assertEqual(report["outcome"], outcome, report)

    def test_root_drops_supplementary_groups_and_rejects_partial_results(self):
        with patch("os.geteuid", return_value=0), patch("os.chown"), \
                patch("pwd.getpwnam") as account, \
                patch("subprocess.run") as run:
            account.return_value.pw_uid = 123
            account.return_value.pw_gid = 456
            run.return_value.returncode = 0
            report = self.run_fixture("go-permissions")
        self.assertEqual(report["temporary_directory_mode"], "0750")
        self.assertEqual(run.call_args.kwargs["user"], 123)
        self.assertEqual(run.call_args.kwargs["group"], 456)
        self.assertEqual(run.call_args.kwargs["extra_groups"], [])
        self.assertEqual(report["outcome"], "execution_failed")
        self.assertIsNone(report["exit_code"])

    def test_missing_unprivileged_account_blocks_root_execution(self):
        with patch("os.geteuid", return_value=0), patch("pwd.getpwnam", side_effect=KeyError), \
                patch("subprocess.run") as run:
            report = self.run_fixture()
        self.assertEqual(report["outcome"], "setup_failed")
        run.assert_not_called()


class ManagedWorkerTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.snapshot = Path(temporary.name)
        self.manifest = {"revision": "a"*40, "suite": "go-test", "sha256": "b"*64}
        (self.snapshot / "source.json").write_text(json.dumps(self.manifest))
        self.envelope = {"run_id": "run:test", "stage_activation_id": "activation:test", "attempt_id": "one"}
        self.job = identity("run:test", "activation:test", self.manifest)

    def test_cloud_without_snapshot_never_contacts_provider(self):
        env = {"PRIFLY_TEST_PROVIDER": "fake", "PRIFLY_TEST_PROVIDER_CLI": "/fake",
               "PRIFLY_TEST_PROFILE": "cpu", "PRIFLY_TEST_AUTH_REF": "fake",
               "PRIFLY_TEST_TIMEOUT_SECONDS": "120", "PRIFLY_TEST_BUDGET_MILLIUNITS": "40",
               "PRIFLY_TEST_STATE": str(self.snapshot / "routes"), "PRIFLY_TEST_SNAPSHOT": "null"}
        with patch.dict(os.environ, env, clear=True), patch("prifly_colab_worker.provider_call") as call:
            with self.assertRaisesRegex(ValueError, "unapproved Go snapshot"):
                cloud_result(self.snapshot, self.envelope)
            call.assert_not_called()

    def test_result_port_never_publishes_unverified_success(self):
        envelope = {**self.envelope, "step_instance_id": "step"}
        slot = {"path": str(self.snapshot / "report.json"), "artifact_id": "report", "revision": 1}
        manifest = {**self.manifest, "suite": "go-smoke"}
        job = identity(envelope["run_id"], envelope["stage_activation_id"], manifest)
        report = fixture_report(job, manifest)
        with patch.dict(os.environ, PRIFLY_ENVELOPE_DIGEST="digest", PRIFLY_TEST_SNAPSHOT=json.dumps(manifest)):
            for value in (None, {**report, "stdout": "ok"}, {**report, "exit_code": 1}, report):
                summary = {"site": "cloud", "outcome": "passed", "report": value}
                result = result_for(envelope, summary, slot)
                self.assertEqual(result["verdict"], "pass" if value == report else "needs_revision")
                self.assertEqual(result["summary"], json.loads(Path(slot["path"]).read_text())["outcome"])

    def test_fresh_and_cached_success_require_complete_matching_reports(self):
        provider = {"name": "fake", "timeout_seconds": 120, "budget_milliunits": 40}
        valid = fixture_report(self.job, self.manifest)
        for change in (None, {"exit_code": False}, {"exit_code": 1}, {"job": "other"}, {"snapshot": {}},
                       {"test_uid": 0}, {"test_seconds": -1}, {"stdout": ""}, {"stderr": None},
                       {"stderr": "x" * 196609}):
            with self.subTest(field=next(iter(change or {}), "missing report")):
                path = self.snapshot / "route"
                record = {"job": self.job, "phase": "stopped", "outcome": "passed"}
                if change:
                    record["report"] = {**valid, **change}
                path.unlink(missing_ok=True)
                with patch("prifly_colab_worker.provider_call", return_value=record) as call:
                    for _ in range(2):
                        result = dispatch(path, self.job, [provider], self.snapshot, self.envelope, self.manifest)
                        self.assertEqual(result["outcome"], "cloud_failed")
                        save(path, {"job": self.job, "attempt": "one", "result": record})
                    call.assert_called_once()

    def test_nonfinite_report_is_rejected_in_memory_and_on_disk(self):
        path = self.snapshot / "route"
        report = {**fixture_report(self.job, self.manifest), "test_seconds": float("nan")}
        self.assertIsNone(remote.report_outcome(report, self.job, self.manifest))
        record = {"job": self.job, "phase": "stopped", "outcome": "passed", "report": report}
        route = {"job": self.job, "attempt": "one", "result": record}
        with self.assertRaises(ValueError):
            save(path, route)
        self.assertFalse(path.exists())
        path.write_text(json.dumps(route, allow_nan=True))  # Simulate an older damaged journal.
        with patch("prifly_colab_worker.provider_call") as call, self.assertRaises(ValueError):
            dispatch(path, self.job, [{"name": "fake"}], self.snapshot, self.envelope, self.manifest)
        call.assert_not_called()

    def test_contradictory_decline_never_permits_another_submission(self):
        providers = [{"name": p, "timeout_seconds": 120, "budget_milliunits": 40} for p in ("a", "b")]
        for change in ({"reservation": 99}, {"exec_exit_code": 0}, {"stop_requested": True},
                       {"samples": [IDLE_SAMPLE, ACTIVE_SAMPLE]}, {"samples": [ACTIVE_SAMPLE]},
                       {"samples": [IDLE_SAMPLE, IDLE_SAMPLE]}, {"samples": None}, {"samples": [{}]},
                       {"measured_milliunits": 0}, {"reservation": False}, {"endpoint": "endpoint-1"}):
            with self.subTest(change=change):
                path = self.snapshot / "route"
                path.unlink(missing_ok=True)
                record = {"job": self.job, "phase": "stopped", "outcome": "provider_declined", "reservation": 0, **change}
                self.assertFalse(confirmed_no_dispatch(record, self.job))
                with patch("prifly_colab_worker.provider_call", return_value=record) as call:
                    with self.assertRaises(ValueError):
                        dispatch(path, self.job, providers, self.snapshot, self.envelope, self.manifest)
                    call.assert_called_once()
                    save(path, {"job": self.job, "attempt": "old", "result": record})
                    with self.assertRaises(ValueError):
                        dispatch(path, self.job, providers, self.snapshot, self.envelope, self.manifest)
                    call.assert_called_once()

    def test_shared_reports(self):
        path = Path(__file__).resolve().parents[1] / "test/fixtures/test-offload/reports.json"
        fixtures = strict_json(path.read_bytes())
        self.assertTrue(fixtures["invalid_json"] and fixtures["cases"])
        for raw in fixtures["invalid_json"]:
            with self.subTest(raw=raw), self.assertRaises(ValueError):
                strict_json(raw)
        for case in fixtures["cases"]:
            with self.subTest(name=case["name"]):
                report = {**fixtures["base"], **case["changes"]}
                if suffix := case.get("append"):
                    report[suffix["stream"]] += suffix["text"] * suffix["count"]
                snapshot = dict(report["snapshot"])
                if "suite" in report:
                    snapshot["suite"] = report.pop("suite")
                report["snapshot"] = snapshot
                outcome = remote.report_outcome(report, report["job"], snapshot)
                self.assertEqual(outcome or "invalid", case["expected"])

    def test_existing_empty_journal_is_not_a_fresh_route(self):
        path = self.snapshot / "route"
        for value in (None, {}, [], False, {"job": self.job, "attempt": "old"}):
            with self.subTest(value=value), patch("prifly_colab_worker.provider_call") as call:
                path.write_text(json.dumps(value))
                with self.assertRaisesRegex(ValueError, "invalid dispatch journal"):
                    dispatch(path, self.job, [{"name": "fake"}], self.snapshot, self.envelope, self.manifest)
                call.assert_not_called()

    def test_ambiguous_refusal_never_runs_alternate(self):
        cli = self.snapshot / "fake"
        cli.write_text("""#!/bin/sh
echo "$1" >> "$0.calls"
cat "$0.report"
""")
        cli.chmod(0o700)
        providers = [{"name": name, "cli": str(cli), "profile": "cpu", "auth_ref": "fake",
                      "timeout_seconds": 120, "budget_milliunits": 40} for name in ("first", "second")]
        ambiguous = ('{"job":"' + self.job + '","phase":"stopped","outcome":"provider_declined",'
                     '"reservation":4,"reservation":0,"samples":[{"balance":880,"rate":80,"assignments":1}],"samples":[]}')
        (self.snapshot / "fake.report").write_text(ambiguous)
        path = self.snapshot / "route"
        with self.assertRaisesRegex(ValueError, "invalid settlement JSON"):
            dispatch(path, self.job, providers, self.snapshot, self.envelope, self.manifest)
        self.assertEqual((self.snapshot / "fake.calls").read_text().splitlines(), ["execute", "recover"])
        self.assertNotIn("result", strict_json(path.read_bytes()))
        path.write_text('{"job":"' + self.job + '","attempt":"old","result":' + ambiguous + '}')
        with self.assertRaisesRegex(ValueError, "duplicate"):
            dispatch(path, self.job, providers, self.snapshot, self.envelope, self.manifest)
        self.assertEqual((self.snapshot / "fake.calls").read_text().splitlines(), ["execute", "recover"])

    def test_full_suite_rejects_failure_signals_and_missing_results(self):
        report = fixture_report(self.job, self.manifest)
        self.assertEqual(remote.report_outcome(report, self.job, self.manifest), "passed")
        for change in ({"stdout": "FAIL"}, {"stdout": "go test ./..."}, {"stderr": "make: *** [test] Error 2"},
                       {"stderr": "panic: test timed out after 10m0s"}, {"stderr": "go: errors parsing go.mod:"},
                       {"stdout": report["stdout"] + "\nfatal error: deadlock"},
                       {"error": "TimeoutExpired"}, {"stdout": report["stdout"] + "\nFAIL\tpackage"}):
            with self.subTest(change=change):
                self.assertIsNone(remote.report_outcome({**report, **change}, self.job, self.manifest))

    def test_decline_and_skipped_profiles_survive_selected_provider_success(self):
        providers = [{"name": name, "profile": "cpu", "version": "v1", "timeout_seconds": 120,
                      "budget_milliunits": 40} for name in ("a", "b", "c")]
        providers.insert(1, {"name": "missing", "skip_reason": "cli_unavailable"})
        calls = []

        def call(provider, operation, *_):
            name = provider["name"]
            calls.append((name, operation))
            if operation == "probe":
                return {"version": "v1", "profile": "cpu", "authorized": True, "availability": "ready",
                        "no_paid_overage": name != "b", "balance_milliunits": 1000, "rate_milliunits_per_hour": 80}
            if name == "a":
                return {"job": self.job, "phase": "stopped", "outcome": "provider_declined",
                        "reservation": 0, "execution_error": "cpu unavailable"}
            return {"job": self.job, "phase": "stopped", "outcome": "passed",
                    "report": fixture_report(self.job, self.manifest)}
        with patch("prifly_colab_worker.provider_call", call):
            for _ in range(2):
                result = dispatch(self.snapshot / "route", self.job, providers, self.snapshot, self.envelope, self.manifest)
                self.assertEqual(result["provider_refusals"], [
                    {"provider": "a", "reason": "cpu unavailable"},
                    {"provider": "missing", "reason": "cli_unavailable"},
                    {"provider": "b", "reason": "budget_unavailable"}])
        self.assertEqual(calls, [("a", "execute"), ("b", "probe"), ("c", "probe"), ("c", "execute")])

    def test_lost_alternate_reply_reconciles_only_the_selected_account(self):
        providers = [{"name": key, "cli": "/" + key, "profile": "cpu", "auth_ref": key,
                      "version": "v1", "timeout_seconds": 120, "budget_milliunits": 40}
                     for key in ("second", "third")]
        env = {
            "PRIFLY_TEST_PROVIDER": "first", "PRIFLY_TEST_PROVIDER_CLI": "/first", "PRIFLY_TEST_PROFILE": "cpu",
            "PRIFLY_TEST_AUTH_REF": "test", "PRIFLY_TEST_TIMEOUT_SECONDS": "120",
            "PRIFLY_TEST_BUDGET_MILLIUNITS": "40", "PRIFLY_TEST_ALTERNATES": json.dumps(providers),
            "PRIFLY_TEST_STATE": str(self.snapshot / "routes"), "PRIFLY_TEST_SNAPSHOT": json.dumps(self.manifest),
        }
        calls = []

        def call(provider, operation, *args):
            name = provider["name"]
            calls.append((name, operation))
            if operation == "probe":
                return {"version": "v1", "profile": "cpu", "authorized": True, "no_paid_overage": True,
                        "availability": "ready", "balance_milliunits": 1000, "rate_milliunits_per_hour": 80}
            if name == "first":
                return {"phase": "stopped", "outcome": "provider_declined", "reservation": 0, "job": self.job}
            self.assertEqual(name, "second")
            if operation == "execute":
                raise subprocess.TimeoutExpired("execute", 120)
            self.assertEqual(args, ("--job-id", self.job))
            return {"phase": "stopped", "outcome": "passed", "job": self.job, "report": fixture_report(self.job, self.manifest)}

        with patch.dict(os.environ, env, clear=True), patch("prifly_colab_worker.provider_call", call):
            for _ in range(2):
                self.assertEqual(cloud_result(self.snapshot, self.envelope)["provider"], "second")
        self.assertEqual(calls, [("first", "execute"), ("second", "probe"), ("second", "execute"), ("second", "recover")])

    def test_truncated_reply_reads_back_once_without_resubmission(self):
        cli = self.snapshot / "fake"
        record = {"job": self.job, "phase": "stopped", "outcome": "passed",
                  "report": fixture_report(self.job, self.manifest)}
        (self.snapshot / "fake.report").write_text(json.dumps(record))
        cli.write_text("""#!/bin/sh
echo "$1" >> "$0.calls"
if [ "$1" = recover ]; then cat "$0.report"; else echo "{"; fi
""")
        cli.chmod(0o700)
        provider = {"name": "fake", "profile": "cpu", "cli": str(cli), "auth_ref": "test",
                    "timeout_seconds": 120, "budget_milliunits": 40}
        for _ in range(2):
            result = dispatch(self.snapshot / "route", self.job, [provider], self.snapshot, self.envelope, self.manifest)
            self.assertEqual(result["outcome"], "passed")
        self.assertEqual((self.snapshot / "fake.calls").read_text().splitlines(), ["execute", "recover"])

    def test_fallback_only_follows_a_definitive_decline(self):
        alternative = {"name": "second", "cli": "/second", "profile": "cpu", "auth_ref": "test",
                       "version": "v1", "timeout_seconds": 120, "budget_milliunits": 40}
        env = {
            "PRIFLY_TEST_PROVIDER": "first", "PRIFLY_TEST_PROVIDER_CLI": "/first", "PRIFLY_TEST_PROFILE": "cpu",
            "PRIFLY_TEST_AUTH_REF": "test", "PRIFLY_TEST_TIMEOUT_SECONDS": "120",
            "PRIFLY_TEST_BUDGET_MILLIUNITS": "40", "PRIFLY_TEST_ALTERNATES": json.dumps([alternative]),
        }
        env["PRIFLY_TEST_SNAPSHOT"] = json.dumps(self.manifest)
        for first in ("provider_declined", "cloud_failed", "tests_failed"):
            env["PRIFLY_TEST_STATE"] = str(self.snapshot / first)
            with self.subTest(first=first), patch.dict("os.environ", env, clear=True):
                calls = []
                def call(provider, operation, *_):
                    calls.append((provider["name"], operation))
                    if operation == "probe":
                        return {"version": "v1", "profile": "cpu", "authorized": True, "no_paid_overage": True,
                                "availability": "ready", "balance_milliunits": 1000, "rate_milliunits_per_hour": 80}
                    outcome = first if provider["name"] == "first" else "passed"
                    record = {"job": self.job, "phase": "stopped", "outcome": outcome}
                    if outcome == "provider_declined":
                        record.update(reservation=0, execution_error="busy")
                    if outcome in ("passed", "tests_failed"):
                        record["report"] = fixture_report(self.job, self.manifest, int(outcome == "tests_failed"))
                    return record
                with patch("prifly_colab_worker.provider_call", call):
                    result = cloud_result(self.snapshot, self.envelope)
                    self.assertEqual(result["outcome"], "passed" if first == "provider_declined" else first)
                if first == "provider_declined":
                    self.assertEqual(result["provider_refusals"], [{"provider": "first", "reason": "busy"}])
                    self.assertEqual(result["provider"], "second")
                    self.assertEqual(calls, [("first", "execute"), ("second", "probe"), ("second", "execute")])
                else:
                    self.assertEqual(result["provider"], "first")
                    self.assertEqual(calls, [("first", "execute")])
