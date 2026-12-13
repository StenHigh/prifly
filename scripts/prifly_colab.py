#!/usr/bin/env python3
"""Operate the opt-in Colab CPU pilot through the official Colab CLI."""

import argparse
from contextlib import contextmanager
from decimal import Decimal
import fcntl
import json
import os
from pathlib import Path
import re
import select
import signal
import subprocess
import tarfile
import tempfile
import time
from time import time as wall_time

from prifly_colab_remote import report_outcome
from prifly_colab_snapshot import SUITES, confirmed_no_dispatch, freeze_archive, identity, save, strict_json

EMPTY_SESSIONS = "[colab] No active sessions found on server."
# The pinned CLI prints its cached upgrade notice to stdout, even for sessions and status.
UPDATE_BANNER = re.compile(
    r"^\[colab\] A new version of Colab CLI is available: \S+ \(current: \S+\)\n"
    r"\[colab\] Run 'colab update' to update\.\n"
    r'\[colab\] To silence this check, set "enable_update_check": false in ~/\.config/colab-cli/settings\.json\n\n'
)
SESSION = re.compile(r"\[([^\]]+)\] ([A-Za-z0-9_.:-]+) \| Hardware: ([^|]+?) \| .*")
USAGE = re.compile(
    r"^Current balance: ([0-9]+\.[0-9]{2}) compute units\n"
    r"Usage rate: ([0-9]+\.[0-9]{2})/hr\nActive assignments: ([0-9]+)$", re.MULTILINE
)
CLI_TIMEOUT = 8
MONITOR_TIMEOUT = 30
RECOVERY_TIMEOUT = 40
CLEANUP_SECONDS = 50
CHUNK_BYTES = 4 * 1024 * 1024


class Refusal(RuntimeError):
    pass


class BeforeDispatch(Refusal):
    """No allocation was attempted. Only a fresh execute may report a decline."""


class AccountBusy(BeforeDispatch):
    pass


class CommandTimeout(Refusal):
    pass


class AllocationDeclined(Refusal):
    pass


def time_left(deadline, command):
    remaining = deadline - time.monotonic()
    if remaining <= 0:
        raise CommandTimeout("Colab command exceeded its deadline: " + command)
    return remaining


def settings(path):
    data = strict_json(path.read_text(encoding="utf-8"))
    required = {"cli", "version", "auth_home", "account_state", "max_rate_milliunits_per_hour", "no_paid_overage", "snapshot"}
    if set(data) != required or data["no_paid_overage"] is not True:
        raise Refusal("Colab requires an approved account with paid overage disabled")
    for key in ("cli", "auth_home", "account_state"):
        if not Path(data[key]).is_absolute():
            raise Refusal("Colab executable, auth home and account state must be absolute paths")
    expected = data["snapshot"]
    if set(expected) != {"revision", "sha256", "suite"}:
        raise Refusal("the machine account must approve one exact snapshot and Go suite")
    cap = data["max_rate_milliunits_per_hour"]
    if type(cap) is not int or not 0 < cap <= 1_000_000_000:
        raise Refusal("Colab account has no approved CPU rate ceiling")
    return data


class Colab:
    def __init__(self, config):
        self.config = config
        self.root = Path(config["account_state"])
        self.root.mkdir(mode=0o700, parents=True, exist_ok=True)
        if self.root.is_symlink() or self.root.stat().st_mode & 0o077:
            raise Refusal("Colab account state must be a private directory")
        self.base = [config["cli"], "--config", str(self.root / "sessions.json")]
        self.env = {"PATH": os.defpath, "HOME": config["auth_home"], "LANG": "C", "NO_COLOR": "1"}
        self._interrupted = False
        self.watch_worker = False

    @property
    def interrupted(self):
        # The worker alone holds the write end. EOF survives even SIGKILL.
        return self._interrupted or (self.watch_worker and bool(select.select([0], [], [], 0)[0]))

    @interrupted.setter
    def interrupted(self, value):
        self._interrupted = value

    def call(self, *args, timeout=CLI_TIMEOUT):
        try:
            result = subprocess.run(
                [*self.base, *args], env=self.env, stdin=subprocess.DEVNULL,
                stdout=subprocess.PIPE, stderr=subprocess.PIPE if args[0] == "new" else subprocess.DEVNULL,
                text=True, timeout=timeout, check=True,
            )
        except subprocess.CalledProcessError as exc:
            if args[0] == "new" and (exc.stderr or "").startswith("[colab] Allocation refused (precondition failed)."):
                raise AllocationDeclined("Colab declined to allocate the CPU profile") from exc
            raise Refusal("Colab command failed: " + args[0]) from exc
        except subprocess.TimeoutExpired as exc:
            raise CommandTimeout("Colab command exceeded its deadline: " + args[0]) from exc
        except OSError as exc:
            raise Refusal("Colab command was unavailable: " + args[0]) from exc
        return UPDATE_BANNER.sub("", result.stdout.strip(), count=1)

    def version(self, timeout=CLI_TIMEOUT):
        if self.call("version", timeout=timeout) != "Version: " + self.config["version"]:
            raise Refusal("Colab CLI version differs from the approved version")

    def _observe(self, command, timeout, deadline):
        # Keep the existing exec and account lock alive. Only retry read-only calls.
        if deadline is None:
            deadline = time.monotonic() + 2 * timeout
        try:
            return self.call(command, timeout=min(timeout, time_left(deadline, command)))
        except CommandTimeout:
            if self.interrupted:
                raise
            return self.call(command, timeout=min(RECOVERY_TIMEOUT, time_left(deadline, command)))

    def usage(self, timeout=CLI_TIMEOUT, *, deadline=None):
        sample = USAGE.search(self._observe("usage", timeout, deadline))
        if sample is None:
            raise Refusal("Colab balance or rate is unknown")
        balance, rate, assignments = sample.groups()
        return {
            "balance": int(Decimal(balance) * 1000),
            "rate": int(Decimal(rate) * 1000),
            "assignments": int(assignments),
        }

    def sessions(self, *, deadline=None):
        lines = self._observe("sessions", CLI_TIMEOUT, deadline).splitlines()
        if lines == [EMPTY_SESSIONS]:
            return []
        matches = [SESSION.fullmatch(line) for line in lines]
        if not matches or any(match is None for match in matches):
            raise Refusal("Colab session inventory is unknown")
        return [match.groups() for match in matches]

    def cpu_status(self, name, deadline):
        timeout = min(CLI_TIMEOUT, time_left(deadline, "status"))
        line = self.call("status", "-s", name, timeout=timeout).partition("\n")[0]
        status = SESSION.fullmatch(line)
        if (status is None or status[1] != name or status[3] != "CPU"
                or " | Shape: Standard | Variant: DEFAULT" not in line):
            raise Refusal("Colab did not allocate the approved CPU profile")
        return status[2], line

    def cpu_endpoint(self, name, deadline):
        return self.cpu_status(name, deadline)[0]

    def check_cost(self, record, deadline):
        if self.interrupted:
            raise Refusal("Colab monitoring was interrupted")
        sample = self.usage(timeout=MONITOR_TIMEOUT, deadline=deadline)
        record["samples"].append(sample)
        cap = min(record["rate_cap"], self.config["max_rate_milliunits_per_hour"])
        if sample["rate"] > cap or sample["balance"] < 10:
            raise Refusal("Colab observed its rate ceiling or balance floor")
        if record["samples"][0]["balance"] - sample["balance"] >= record["reservation"]:
            raise Refusal("Colab reached the reserved job budget")
        # Allow for the time to stop the VM, even after losing the worker.
        remaining = time_left(deadline, "usage") + CLEANUP_SECONDS
        if sample["balance"] - 10 < sample["rate"] * remaining / 3600:
            raise Refusal("Colab balance cannot cover the remaining time")
        if self.interrupted:
            raise Refusal("Colab monitoring was interrupted")

    def unsettled(self):
        for path in self.root.glob("*.job.json"):
            record = strict_json(path.read_text(encoding="utf-8"))
            if record["phase"] != "stopped":
                return True
            if record.get("outcome") in ("provider_declined", "input_rejected") and not confirmed_no_dispatch(
                    record, path.name.removesuffix(".job.json")):
                return True
        return False

    def probe(self, *, deadline=None):
        # Core bounds a standalone probe to 25 seconds.
        if deadline is None:
            deadline = time.monotonic() + 3 * CLI_TIMEOUT
        self.version(timeout=min(CLI_TIMEOUT, time_left(deadline, "version")))
        usage = self.usage(deadline=deadline)
        busy = usage["rate"] or usage["assignments"] or self.sessions(deadline=deadline) or self.unsettled()
        return {
            "version": self.config["version"], "profile": "cpu", "authorized": True,
            "availability": "busy" if busy else "ready",
            # usage reports the account's current rate, usually zero while idle.
            "rate_milliunits_per_hour": self.config["max_rate_milliunits_per_hour"],
            "balance_milliunits": max(0, usage["balance"] - 10),
            "no_paid_overage": True,
        }

    def execute(self, name, program, deadline, record):
        process = subprocess.Popen(
            [*self.base, "exec", "-s", name, "--timeout", "0", "-f", str(program)],
            stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, env=self.env,
        )
        try:
            while not self.interrupted:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    break
                # CLI startup can be slow on a busy host. Keep the cleanup window intact.
                self.check_cost(record, deadline)
                try:
                    return process.wait(timeout=min(5, max(0, deadline - time.monotonic())))
                except subprocess.TimeoutExpired:
                    pass
            raise Refusal("Colab execution was interrupted or exceeded its deadline")
        finally:
            if process.poll() is None:
                process.kill()
                process.wait()

    def observe_execution(self, record, temp, deadline):
        # BUSY is local CLI state. A disconnected exec may leave the kernel running.
        while not self.interrupted:
            if self.cpu_endpoint(record["name"], deadline) != record["endpoint"]:
                raise Refusal("Colab session identity changed during monitoring")
            self.check_cost(record, deadline)
            collect(self, record, temp, deadline, polling=True)
            if record.get("report") is not None:
                return
            time.sleep(min(5, time_left(deadline, "download")))
        raise Refusal("Colab monitoring was interrupted")


def collect(colab, record, temp, deadline, *, polling=False):
    job, snapshot = record["job"], record["snapshot"]
    if report_outcome(record.get("report"), job, snapshot):
        return
    record["report"] = None
    attempts = 1 if polling or colab.interrupted or record.get("execution_error") else 2
    file = temp / "report.json"
    for _ in range(attempts):
        try:
            file.unlink(missing_ok=True)
            colab.call("download", "-s", record["name"], "/" + record["name"] + "-report.json", str(file),
                       timeout=min(CLI_TIMEOUT, time_left(deadline, "download")))
            if file.stat().st_size > 1024 * 1024:
                record["report_error"] = "oversized report"
                return
            report = strict_json(file.read_text(encoding="utf-8"))
            if report_outcome(report, job, snapshot):
                record["report"] = report
                record.pop("report_error", None)
                return
            record["report_error"] = "invalid report"
        except (Refusal, OSError, ValueError) as exc:
            record["report_error"] = str(exc) if isinstance(exc, Refusal) else type(exc).__name__
            if colab.interrupted:
                return


def named_endpoint(sessions, name):
    matches = [remote for local, remote, _ in sessions if local == name]
    return matches[0] if len(matches) == 1 else None


def save_before_stop(path, record):
    # The durable intent still blocks the account. A failed progress write
    # must not prevent stop. The final settlement write remains mandatory.
    try:
        save(path, record)
    except OSError:
        record["journal_error"] = "could not persist cleanup progress"


def settle(colab, path, record, temp, deadline):
    record["phase"] = "stopping"
    save_before_stop(path, record)
    # Reserve the last three calls for stop, confirmation and final accounting.
    download_deadline = deadline - 3 * CLI_TIMEOUT
    name, endpoint = record["name"], record.get("endpoint")
    inventory_deadline = download_deadline - CLI_TIMEOUT
    status_deadline = download_deadline
    now = time.monotonic()
    if deadline <= now:
        # Only essential cleanup may outlive the original deadline.
        if not endpoint or record.get("stop_requested"):
            inventory_deadline = now + CLI_TIMEOUT
        if not endpoint:
            status_deadline = inventory_deadline + CLI_TIMEOUT
        deadline = max(now, inventory_deadline, status_deadline) + 3 * CLI_TIMEOUT
    elif not endpoint:
        inventory_deadline = max(inventory_deadline, min(deadline, now + CLI_TIMEOUT))
    try:
        active = colab.sessions(deadline=inventory_deadline)
    except Refusal:
        active = None
        # A failed inventory must not strand a known endpoint. A name alone
        # cannot authorize stop, even if the account has only one session.
        try:
            observed = colab.cpu_endpoint(name, status_deadline)
        except Refusal:
            if not endpoint:
                raise Refusal("creation outcome is unknown; reconcile the Colab account")
            observed = None
    else:
        observed = named_endpoint(active, name)
    if endpoint is None:
        if not observed:
            raise Refusal("creation outcome is unknown; reconcile the Colab account")
        endpoint = record["endpoint"] = observed
        save_before_stop(path, record)
    if active is None or any(remote == endpoint for _, remote, _ in active):
        try:
            if observed == endpoint and time.monotonic() < download_deadline:
                collect(colab, record, temp, download_deadline)
                save_before_stop(path, record)
        finally:
            # Never issue stop by name. A timed-out stop may have succeeded.
            record["stop_requested"] = True
            save_before_stop(path, record)
            remaining = deadline - time.monotonic()
            stop_timeout = min(RECOVERY_TIMEOUT, remaining - 2 * CLI_TIMEOUT)
            if stop_timeout < CLI_TIMEOUT:
                # If the host stalled, send stop immediately. Confirmation can
                # wait for reconciliation, but never skip stop to save read time.
                stop_timeout = min(CLI_TIMEOUT, max(1, remaining))
            try:
                colab.call("stop", "-s", endpoint, timeout=stop_timeout)
            except Refusal:
                # The endpoint can already be gone after a lost stop response.
                # Only an independent inventory can settle the reservation.
                pass
    remaining = colab.sessions(deadline=deadline - CLI_TIMEOUT)
    if any(remote == endpoint for _, remote, _ in remaining):
        raise Refusal("Colab stop is unconfirmed; the reservation remains")
    record["samples"].append(colab.usage(deadline=deadline))
    balance_before, balance_after = record["samples"][0]["balance"], record["samples"][-1]["balance"]
    record["measured_milliunits"] = balance_before - balance_after if not remaining and balance_before >= balance_after else None
    record["outcome"] = report_outcome(record.get("report"), record["job"], record["snapshot"]) or "cloud_failed"
    record["phase"] = "stopped"
    save(path, record)


def upload(colab, record, archive, directory, deadline):
    name = record["name"]
    names = []
    temporary = directory / "chunk"
    with archive.open("rb") as stream:
        while chunk := stream.read(CHUNK_BYTES):
            if colab.interrupted or time.monotonic() >= deadline:
                raise Refusal("Colab upload was interrupted or exceeded its deadline")
            part = f"{name}-source-{len(names):03d}"
            temporary.write_bytes(chunk)
            colab.call("upload", "-s", name, str(temporary), part, timeout=min(MONITOR_TIMEOUT, time_left(deadline, "upload")))
            colab.check_cost(record, deadline)
            names.append(part)
    return names


@contextmanager
def account_lock(colab):
    fd = os.open(colab.root / "account.lock", os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, "a") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError as exc:
            raise AccountBusy("the account already has an active Colab operation") from exc
        yield


def reconcile(colab, path, job, temp):
    record = strict_json(path.read_text(encoding="utf-8"))
    if record["job"] != job:
        raise Refusal("Colab journal identity differs from the requested job")
    if record["phase"] == "stopped":
        if record.get("outcome") in ("provider_declined", "input_rejected") and not confirmed_no_dispatch(record, job):
            raise Refusal("the journal contradicts the reported refusal; reconcile the account")
        if record.get("outcome") in ("passed", "tests_failed"):
            if report_outcome(record.get("report"), job, record["snapshot"]) != record["outcome"]:
                record.update(outcome="cloud_failed", report_error="invalid report")
        return record
    now = time.monotonic()
    # Neither a restart nor a clock adjustment may grant fresh execution time.
    end = min(record.get("monotonic_end", now), now + record.get("expires_at", 0) - wall_time())
    deadline = end - CLEANUP_SECONDS
    # An unavailable version check cannot cancel cleanup of an existing job.
    # Do not monitor or download through an unverified CLI.
    # Once only the mandatory stop/confirmation/accounting window remains,
    # even a short version probe would take time away from stop.
    optional = end - now - 3 * CLI_TIMEOUT
    if optional > 0:
        try:
            colab.version(timeout=min(CLI_TIMEOUT, optional))
        except Refusal as exc:
            record["execution_error"] = str(exc)
            end = min(end, time.monotonic())
    if (record["phase"] == "executing" and not record.get("execution_error")
            and deadline > now and not colab.interrupted):
        try:
            colab.observe_execution(record, temp, deadline)
        except Refusal as exc:
            record["execution_error"] = str(exc)
    settle(colab, path, record, temp, min(end, time.monotonic() + CLEANUP_SECONDS))
    return record


def recover(colab, job):
    if not re.fullmatch(r"[0-9a-f]{64}", job):
        raise Refusal("Colab recovery requires an exact job identifier")
    with account_lock(colab), tempfile.TemporaryDirectory(dir=colab.root) as working:
        return reconcile(colab, colab.root / (job + ".job.json"), job, Path(working))


def run_job(colab, snapshot, run, activation, seconds, budget, attempt=None, admitted_job=None):
    manifest = strict_json((snapshot / "source.json").read_text(encoding="utf-8"))
    archive = snapshot / "source.tar"
    if manifest["suite"] not in SUITES:
        raise Refusal("unsupported pilot suite")
    if not re.fullmatch(r"[0-9a-f]{40}", manifest["revision"]) or not re.fullmatch(r"[0-9a-f]{64}", manifest["sha256"]):
        raise Refusal("snapshot requires exact commit and SHA-256 identifiers")
    job = identity(run, activation, manifest)
    if attempt and admitted_job is not None and admitted_job != job:
        raise Refusal("the source snapshot differs from the admitted job")
    path = colab.root / (job + ".job.json")
    with account_lock(colab), tempfile.TemporaryDirectory(dir=colab.root) as working:
        temp = Path(working)
        if path.exists():
            previous = reconcile(colab, path, job, temp)
            if not (attempt and previous.get("attempt") != attempt and
                    confirmed_no_dispatch(previous, job)):
                return previous
        if manifest != colab.config["snapshot"]:
            raise BeforeDispatch("the approved account snapshot differs from the admitted job")
        if not CLEANUP_SECONDS < seconds <= 86400 or not 0 < budget <= 1_000_000_000:
            raise BeforeDispatch("Colab requires a positive budget and time for cleanup")
        started = time.monotonic()
        end = started + seconds
        expires = wall_time() + seconds
        deadline = end - CLEANUP_SECONDS
        fixed_archive = temp / "source.tar"
        try:
            freeze_archive(archive, fixed_archive, manifest["sha256"])
        except (OSError, ValueError, KeyError, tarfile.TarError):
            if not attempt:
                raise
            # Invalid input applies to every provider. No allocation was attempted.
            record = {"job": job, "attempt": attempt, "phase": "stopped", "outcome": "input_rejected",
                      "reservation": 0, "execution_error": "source archive verification failed"}
            save(path, record)
            return record
        if colab.unsettled():
            raise BeforeDispatch("this account has an unsettled reservation")
        try:
            probe = colab.probe(deadline=deadline)
        except Refusal as exc:
            raise BeforeDispatch(str(exc)) from exc
        reserve = max(10, (probe["rate_milliunits_per_hour"] * seconds + 3599) // 3600)
        if probe["availability"] != "ready" or reserve > min(probe["balance_milliunits"], budget):
            raise BeforeDispatch("Colab CPU is unavailable or has insufficient budget")
        name = "prifly-" + job[:30]
        try:
            initial = colab.usage(deadline=deadline)
        except Refusal as exc:
            raise BeforeDispatch(str(exc)) from exc
        if initial["rate"] or initial["assignments"] or initial["balance"] - 10 < reserve:
            raise BeforeDispatch("Colab CPU is unavailable or has insufficient budget")
        record = {"job": job, "name": name, "profile": "cpu", "phase": "creating", "reservation": reserve,
                  "snapshot": manifest, "samples": [initial], "report": None, "attempt": attempt,
                  "expires_at": expires, "monotonic_end": end,
                  "rate_cap": colab.config["max_rate_milliunits_per_hour"]}
        save(path, record)
        try:
            remaining = deadline - time.monotonic()
            if colab.interrupted or remaining <= 0:
                record.update(phase="stopped", outcome="provider_declined", reservation=0,
                              execution_error="Colab allocation was interrupted or exceeded its deadline")
                save(path, record)
                return record
            colab.call("new", "-s", name, timeout=min(15, remaining))
            endpoint = named_endpoint(colab.sessions(deadline=deadline), name)
            if endpoint is None:
                raise Refusal("Colab session identification is unknown")
            record["endpoint"] = endpoint
            record["phase"] = "allocated"
            save(path, record)
            if colab.cpu_endpoint(name, deadline) != endpoint:
                raise Refusal("Colab did not allocate the approved CPU profile")
            colab.check_cost(record, deadline)
            chunks = upload(colab, record, fixed_archive, temp, deadline)
            record["phase"] = "executing"
            save(path, record)
            program = temp / "run.py"
            source = Path(__file__).with_name("prifly_colab_remote.py").read_text(encoding="utf-8")
            request = {"job": job, "name": name, "snapshot": manifest, "chunks": chunks, "seconds": max(1, int(deadline - time.monotonic()))}
            program.write_text("REQUEST = " + repr(request) + "\n" + source, encoding="utf-8")
            if colab.interrupted or time.monotonic() >= deadline:
                raise Refusal("Colab execution was interrupted or exceeded its deadline")
            record["exec_exit_code"] = colab.execute(name, program, deadline, record)
            if record["exec_exit_code"] != 0:
                save(path, record)
                colab.observe_execution(record, temp, deadline)
        except AllocationDeclined as exc:
            if all(local_name not in {"?", name} for local_name, _, _ in colab.sessions(deadline=deadline)):
                record.update(phase="stopped", outcome="provider_declined", reservation=0, execution_error=str(exc))
                save(path, record)
        except Refusal as exc:
            record["execution_error"] = str(exc)
            save(path, record)
        finally:
            record["total_seconds"] = round(time.monotonic() - started, 3)
            if record["phase"] != "stopped":
                settle(colab, path, record, temp, min(end, time.monotonic() + CLEANUP_SECONDS))
        record["total_seconds"] = round(time.monotonic() - started, 3)
        save(path, record)
        return record


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("operation", choices=("probe", "execute", "recover"))
    parser.add_argument("--profile", choices=("cpu",), required=True)
    parser.add_argument("--auth-ref", type=Path, required=True)
    parser.add_argument("--snapshot", type=Path)
    parser.add_argument("--job-id")
    parser.add_argument("--run-id")
    parser.add_argument("--activation-id")
    parser.add_argument("--attempt-id")
    parser.add_argument("--timeout-seconds", type=int)
    parser.add_argument("--budget-milliunits", type=int)
    args = parser.parse_args()
    try:
        colab = Colab(settings(args.auth_ref))
        colab.watch_worker = os.environ.get("PRIFLY_WATCH_WORKER") == "1"
        for interrupt in (signal.SIGTERM, signal.SIGINT):
            signal.signal(interrupt, lambda *_: setattr(colab, "interrupted", True))
        if args.operation == "probe":
            result = colab.probe()
        elif args.operation == "recover":
            result = recover(colab, args.job_id or "")
        else:
            if not all((args.snapshot, args.run_id, args.activation_id, args.timeout_seconds, args.budget_milliunits)):
                raise Refusal("Colab execution requires a snapshot, Run and activation IDs, time and budget")
            if args.attempt_id and not re.fullmatch(r"[0-9a-f]{64}", args.job_id or ""):
                raise Refusal("Colab execution requires the admitted job identifier")
            try:
                result = run_job(colab, args.snapshot, args.run_id, args.activation_id,
                                 args.timeout_seconds, args.budget_milliunits, args.attempt_id, args.job_id)
            except BeforeDispatch as exc:
                if not args.attempt_id:
                    raise
                job = args.job_id
                if isinstance(exc, AccountBusy):
                    path = colab.root / (job + ".job.json")
                    if path.exists():
                        prior = strict_json(path.read_bytes())
                        if not confirmed_no_dispatch(prior, job) or prior["outcome"] != "provider_declined":
                            raise
                result = {"job": job, "phase": "stopped", "outcome": "provider_declined",
                          "reservation": 0, "execution_error": str(exc)}
        print(json.dumps(result))
    except (OSError, ValueError, Refusal) as exc:
        parser.exit(1, (str(exc) if isinstance(exc, Refusal) else "Colab pilot configuration or state is unavailable") + "\n")


if __name__ == "__main__":
    main()
