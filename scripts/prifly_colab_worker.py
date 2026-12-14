"""Managed Core program for the public Go-test pilot."""

import fcntl
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile

from prifly_colab_remote import execute, report_outcome
from prifly_colab_snapshot import SUITES, confirmed_no_dispatch, freeze_archive, identity, save, strict_json


def approved_snapshot(snapshot):
    manifest = strict_json((snapshot / "source.json").read_text(encoding="utf-8"))
    if manifest != strict_json(os.environ["PRIFLY_TEST_SNAPSHOT"]) or manifest["suite"] not in SUITES:
        raise ValueError("unapproved Go snapshot or suite")
    return manifest


def local_result(snapshot, envelope):
    manifest = approved_snapshot(snapshot)
    with tempfile.TemporaryDirectory() as directory:
        archive = Path(directory) / "source.tar"
        try:
            freeze_archive(snapshot / "source.tar", archive, manifest["sha256"])
        except (OSError, ValueError, KeyError, tarfile.TarError):
            return {"site": "local", "job": envelope["attempt_id"], "phase": "stopped",
                    "outcome": "input_rejected", "reservation": 0,
                    "execution_error": "source archive verification failed"}
        report = execute({"job": envelope["attempt_id"], "name": "local", "snapshot": manifest,
                          "seconds": int(os.environ.get("PILOT_LOCAL_TIMEOUT_SECONDS", "3300"))},
                         source=archive, output=Path(directory) / "report.json")
    outcome = report_outcome(report, envelope["attempt_id"], manifest)
    if outcome not in ("passed", "tests_failed"):
        outcome = "local_failed"
    return {"site": "local", "outcome": outcome, "report": report}


class SettlementUnknown(ValueError):
    """The adapter exited without confirming stop and accounting."""


def provider_call(provider, *args):
    # Only the local adapter receives the reference to this machine's auth.
    command = [provider["cli"], *args, "--profile", provider["profile"], "--auth-ref", provider["auth_ref"]]
    env = {"PATH": os.defpath, "LANG": "C"}
    if args[0] == "probe":
        result = subprocess.run(command, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                check=True, timeout=25)
        return strict_json(result.stdout)

    # Core can kill the worker group before stop is confirmed. The adapter
    # owns cleanup independently and sees EOF when this process disappears.
    env["PRIFLY_WATCH_WORKER"] = "1"
    with tempfile.TemporaryFile() as output:
        process = subprocess.Popen(command, env=env, start_new_session=True, stdin=subprocess.PIPE,
                                   stdout=output, stderr=subprocess.DEVNULL)
        try:
            code = process.wait(timeout=provider["timeout_seconds"] + 8)
        except subprocess.TimeoutExpired:
            process.stdin.close()
            process.wait(timeout=60)
            raise
        finally:
            process.stdin.close()
        if code:
            raise SettlementUnknown("the provider did not confirm settlement")
        output.seek(0)
        try:
            record = strict_json(output.read())
            if not isinstance(record, dict):
                raise ValueError("expected a settlement object")
            return record
        except ValueError as exc:
            raise SettlementUnknown("the provider returned invalid settlement JSON") from exc


def alternate_refusal(provider):
    if "skip_reason" in provider:
        return provider["skip_reason"]
    try:
        probe = provider_call(provider, "probe")
        balance, rate = probe["balance_milliunits"], probe["rate_milliunits_per_hour"]
        if type(balance) is not int or type(rate) is not int or not 0 < rate <= 1_000_000_000:
            return "quota_unknown"
        if probe["profile"] != provider["profile"] or probe["version"] != provider["version"]:
            return "unsupported_profile"
        if probe["authorized"] is not True:
            return "authorization_unavailable"
        if probe["availability"] != "ready":
            return "profile_unavailable"
        reserve = max(10, (rate * provider["timeout_seconds"] + 3599) // 3600)
        if probe["no_paid_overage"] is not True or reserve > min(balance, provider["budget_milliunits"]):
            return "budget_unavailable"
        return None
    except (KeyError, TypeError, OSError, ValueError, subprocess.SubprocessError):
        return "cli_unavailable"


def cloud_result(snapshot, envelope):
    env = os.environ
    first = {
        "name": env["PRIFLY_TEST_PROVIDER"], "cli": env["PRIFLY_TEST_PROVIDER_CLI"],
        "profile": env["PRIFLY_TEST_PROFILE"], "auth_ref": env["PRIFLY_TEST_AUTH_REF"],
        "timeout_seconds": int(env["PRIFLY_TEST_TIMEOUT_SECONDS"]),
        "budget_milliunits": int(env["PRIFLY_TEST_BUDGET_MILLIUNITS"]),
    }
    alternatives = strict_json(env.get("PRIFLY_TEST_ALTERNATES", "[]"))
    root = Path(env["PRIFLY_TEST_STATE"])
    root.mkdir(mode=0o700, exist_ok=True)
    if root.is_symlink() or root.stat().st_mode & 0o077:
        raise ValueError("the dispatch journal must be private")
    run, activation = envelope["run_id"], envelope["stage_activation_id"]
    manifest = approved_snapshot(snapshot)
    job = identity(run, activation, manifest)
    key = hashlib.sha256(json.dumps([run, activation]).encode()).hexdigest()
    path = root / (key + ".json")
    fd = os.open(root / (key + ".lock"), os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, "a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        return dispatch(path, job, [first, *alternatives], snapshot, envelope, manifest)


def checked_settlement(record, job, manifest):
    if record["job"] != job or record["phase"] != "stopped" or record["outcome"] not in {
            "passed", "tests_failed", "cloud_failed", "provider_declined", "input_rejected"}:
        raise ValueError("cloud settlement was unconfirmed")
    if record["outcome"] in ("provider_declined", "input_rejected") and not confirmed_no_dispatch(record, job):
        raise ValueError("the provider did not prove absence of dispatch")
    if record["outcome"] in ("passed", "tests_failed"):
        if report_outcome(record.get("report"), job, manifest) != record["outcome"]:
            return {**record, "outcome": "cloud_failed", "report_error": "invalid report"}
    return record


def dispatch(path, job, providers, snapshot, envelope, manifest):
    # The account lock is per provider. Pin the route across all accounts
    # before any execute. A replay may only reconcile that exact submission.
    attempt = envelope["attempt_id"]
    prior = None
    if path.exists():
        prior = strict_json(path.read_bytes())
        # An existing but empty or incomplete journal is never a fresh route.
        if (not isinstance(prior, dict) or not prior.get("attempt")
                or ("result" in prior) == ("pin" in prior)):
            raise ValueError("invalid dispatch journal")
        if prior.get("job") != job:
            raise ValueError("the admitted snapshot changed during recovery")
    if prior is not None and "result" in prior:
        cached = checked_settlement(prior["result"], job, manifest)
        if cached["outcome"] not in ("provider_declined", "input_rejected") or prior["attempt"] == attempt:
            return cached
        prior = None
    report = None
    refusals = prior.get("provider_refusals", []) if prior else []
    for provider in providers:
        pin = hashlib.sha256(json.dumps(provider, sort_keys=True).encode()).hexdigest()
        if prior:
            if prior["pin"] != pin:
                continue
            record = provider_call(provider, "recover", "--job-id", job)
            prior = None
        else:
            if provider is not providers[0]:
                reason = alternate_refusal(provider)
                if reason:
                    refusals.append({"provider": provider["name"], "reason": reason})
                    continue
            save(path, {"job": job, "pin": pin, "attempt": attempt, "provider_refusals": refusals})
            try:
                record = provider_call(
                    provider, "execute", "--snapshot", str(snapshot),
                    "--run-id", envelope["run_id"], "--activation-id", envelope["stage_activation_id"],
                    "--attempt-id", attempt, "--job-id", job, "--timeout-seconds", str(provider["timeout_seconds"]),
                    "--budget-milliunits", str(provider["budget_milliunits"]),
                )
            except (SettlementUnknown, subprocess.TimeoutExpired):
                # One readback on the pinned account. Never repeat execute.
                record = provider_call(provider, "recover", "--job-id", job)
        record = checked_settlement(record, job, manifest)
        report = {**record, "site": "cloud", "provider": provider["name"]}
        if record["outcome"] != "provider_declined":
            break
        refusals.append({"provider": provider["name"], "reason": record.get("execution_error") or "provider_declined"})
    if report is None:
        raise ValueError("the selected provider is unavailable for recovery")
    if refusals:
        report["provider_refusals"] = refusals
    save(path, {"job": job, "attempt": attempt, "result": report})
    return report


def result_for(envelope, summary, slot):
    # Check the verdict against the admitted identity at the result port too.
    if summary["outcome"] in ("passed", "tests_failed"):
        manifest = strict_json(os.environ["PRIFLY_TEST_SNAPSHOT"])
        local = summary.get("site") == "local"
        job = envelope["attempt_id"] if local else identity(envelope["run_id"], envelope["stage_activation_id"], manifest)
        if report_outcome(summary.get("report"), job, manifest) != summary["outcome"]:
            summary = {**summary, "outcome": "local_failed" if local else "cloud_failed", "report_error": "invalid report"}
    data = json.dumps(summary, ensure_ascii=False, allow_nan=False).encode("utf-8")
    Path(slot["path"]).write_bytes(data)
    verdict = {"passed": "pass", "tests_failed": "fail"}.get(summary["outcome"], "needs_revision")
    return {
        "schema_version": "1",
        "run_id": envelope["run_id"],
        "step_instance_id": envelope["step_instance_id"],
        "attempt_id": envelope["attempt_id"],
        "envelope_digest": os.environ["PRIFLY_ENVELOPE_DIGEST"],
        "verdict": verdict,
        "outputs": {"report": {
            "artifact_id": slot["artifact_id"],
            "revision": slot["revision"],
            "digest": "sha256:" + hashlib.sha256(data).hexdigest(),
        }},
        "summary": summary["outcome"],
        "evidence_refs": [],
        "effect_receipt_refs": [],
    }


def main():
    envelope = strict_json(sys.stdin.buffer.read(), lower_keys=False)
    context = strict_json(Path(os.environ["PRIFLY_CONTEXT_FILE"]).read_bytes(), lower_keys=False)
    snapshot = Path(os.environ["PILOT_SOURCE_SNAPSHOT"])
    site = os.environ["PRIFLY_TEST_SITE"]
    if site == "cloud":
        summary = cloud_result(snapshot, envelope)
    elif site == "local":
        summary = local_result(snapshot, envelope)
    else:
        raise ValueError("test placement must be local or cloud")
    with os.fdopen(3, "w", encoding="utf-8") as result:
        json.dump(result_for(envelope, summary, context["outputs"]["report"]), result)
        result.write("\n")


if __name__ == "__main__":
    try:
        main()
    except (KeyError, OSError, ValueError, subprocess.SubprocessError):
        sys.exit("the test worker did not receive a confirmed report")
