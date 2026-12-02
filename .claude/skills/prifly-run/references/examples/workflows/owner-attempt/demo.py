"""Verify three owner-decision paths through separate public CLI processes."""

import argparse
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
from tempfile import TemporaryDirectory


EXAMPLE = Path(__file__).resolve().parent


def revision(name, text):
    return {"revision": name, "text": text}


def canonical_bytes(value):
    # This example uses only ASCII keys and values.
    return json.dumps(value, sort_keys=True, separators=(",", ":")).encode()


class Demo:
    def __init__(self, binary, root):
        self.binary = binary
        self.root = root
        self.repository = root / "project"
        self.authority = root / "authority"
        self.repository.mkdir()
        self.cli("project", "init", "--repository", self.repository, "--state-root", self.authority,
                 "--host", "codex-cli")
        profile = self.repository / ".prifly"
        shutil.copyfile(EXAMPLE / "project.yaml", profile / "project.yaml")
        package = profile / "workflows" / "owner-attempt"
        shutil.copytree(EXAMPLE, package, ignore=shutil.ignore_patterns("project.yaml", "README.md", "demo.py", "run.sh"))
        self.launch = ("--repository", self.repository, "--launch", "owner-attempt", "--host", "codex-cli")

    def cli(self, *args, problem=None):
        response = subprocess.run([self.binary, "--json", *map(str, args)], text=True,
                                  capture_output=True, timeout=60)
        if problem is not None:
            assert response.returncode != 0 and json.loads(response.stderr)["code"] == problem, response
            return None
        if response.returncode != 0:
            raise RuntimeError(f"{args}: {response.stderr}")
        return json.loads(response.stdout)

    def core(self, *args, **kwargs):
        return self.cli("--project", self.authority, *args, **kwargs)

    def start(self):
        review = self.cli("project", "questionnaire", "--prepare", *self.launch)
        return self.cli("project", "start", *self.launch,
                        "--expected-launch-digest", review["review_digest"])["run_id"]

    def delivery(self, run):
        task = self.core("session", "task", "--run", run)
        if task.get("take_command"):
            self.core("session", "take", "--run", run, "--attempt", task["attempt_id"], "--host", "codex-cli")
            task = self.core("session", "task", "--run", run)
        return task

    def submit(self, run, task, verdict, values):
        report = self.core("session", "submit", "--template", "--run", run, "--attempt", task["attempt_id"])
        outputs = {}
        for name, value in values.items():
            slot = task["context"]["outputs"][name]
            data = canonical_bytes(value)
            (Path(task["workspace"]) / slot["path"]).write_bytes(data)
            outputs[name] = {"artifact_id": slot["artifact_id"], "revision": slot["revision"],
                             "digest": "sha256:" + hashlib.sha256(data).hexdigest()}
        report["result"].update(verdict=verdict, summary="Synthetic example result", outputs=outputs)
        if task.get("question_report") == "required":
            # The fixture obtained the handed target without asking the owner a question.
            report["answered_questions"] = []
        submission = self.root / "submission.json"
        submission.write_bytes(canonical_bytes(report))
        self.core("session", "submit", "--file", submission)
        state = self.core("run", "drive", run)["run"]
        assert state["id"] == run, state
        return outputs, state

    def pending(self, run, label, refs):
        ledger = self.core("run", "decisions", run)
        assert self.core("run", "next", run)["action"] == "waiting_decision"
        record = ledger["records"][-1]
        target = record["owner_target"]
        assert record["status"] == "pending" and target["target_label"] == label, record
        assert target["target_ref"] == refs["candidate"] and target["report_ref"] == refs["report"], target
        return ledger

    def answer(self, run, ledger, allow, *, request_digest=None, problem=None):
        self.core("run", "decision", run, "answer", "--decision", "review",
                  "--expected-run-version", ledger["run_version"],
                  "--request-digest", request_digest or ledger["pending_request_digest"],
                  "--value", json.dumps(allow), problem=problem)

    def check(self, scenario):
        run = self.start()
        initial, state = self.submit(run, self.delivery(run), "pass", {
            "candidate": revision("r1", "First candidate"),
            "report": revision("r1", "Ready for review"),
        })
        assert len(state["attempts"]) == 1
        first = self.pending(run, "r1", initial)
        if scenario == "stop-first":
            self.answer(run, first, False)
            expected = initial
            authorized_attempt = None
        else:
            self.answer(run, first, True)
            self.core("run", "drive", run)
            task = self.delivery(run)
            candidate = task["context"]["inputs"]["candidate"]
            assert json.loads((Path(task["workspace"]) / candidate["path"]).read_bytes()) == revision("r1", "First candidate")
            authorized_attempt = task["attempt_id"]
            if scenario == "revise-then-stop":
                expected, state = self.submit(run, task, "needs_revision", {
                    "candidate": revision("r2", "Amended candidate"),
                    "report": revision("r2", "Second candidate needs review"),
                })
                assert len(state["attempts"]) == 2
                second = self.pending(run, "r2", expected)
                previous_digest = first["pending_request_digest"]
                assert second["pending_request_digest"] != previous_digest
                self.answer(run, second, True, request_digest=previous_digest, problem="invalid_usage")
                self.answer(run, self.pending(run, "r2", expected), False)
            else:
                accepted, _ = self.submit(run, task, "pass", {"report": revision("r1", "Review passed")})
                expected = {"candidate": initial["candidate"], "report": accepted["report"]}

        outcome = "succeeded" if scenario == "approve" else "partial"
        state = self.core("run", "drive", run)["run"]
        assert state["id"] == run and state["outcome"] == outcome, state
        assert len(state["attempts"]) == 1 + int(authorized_attempt is not None), state
        assert state["output_artifacts"] == expected, state["output_artifacts"]
        records = self.core("run", "decisions", run)["records"]
        assert [record["value"] for record in records] == {
            "stop-first": [False], "revise-then-stop": [True, False], "approve": [True],
        }[scenario], records
        admitted = [record["authorized_attempt_id"] for record in records if record["value"] is True]
        assert admitted == ([authorized_attempt] if authorized_attempt else []), records
        assert all(attempt in state["attempts"] for attempt in admitted), records
        assert all("authorized_attempt_id" not in record for record in records if record["value"] is False), records
        print(f"{scenario}: outcome={outcome}, attempts={len(state['attempts'])}, Run {run}", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    args = parser.parse_args()
    with TemporaryDirectory(prefix="owner-attempt-", dir=Path.cwd()) as directory:
        demo = Demo(args.binary.resolve(strict=True), Path(directory))
        for name in ("stop-first", "revise-then-stop", "approve"):
            demo.check(name)
