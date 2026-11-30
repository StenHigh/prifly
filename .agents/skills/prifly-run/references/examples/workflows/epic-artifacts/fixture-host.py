#!/usr/bin/env python3
"""A deterministic local adapter for the published epic-host/1 protocol."""

import json
from pathlib import Path
import sys


request = json.load(sys.stdin)
reply = {"schema_version": "epic-host/1", "status": "idle"}
action = request["action"]
if action == "hello":
    reply.update(status="ready", host="codex-cli")
elif action in ("open-chat", "find-chat"):
    task = next(task for task in request["epic"]["tasks"] if task["definition"]["id"] == request["task_id"])
    operation = task["state"]["chat"]["operation_id"].split(":")[-1]
    chat = "fixture:" + operation
    record = Path(".prifly") / ("fixture-chat-" + operation + ".json")
    if action == "open-chat" and not record.exists():
        record.write_text(json.dumps({"id": chat}), encoding="utf-8")
        lost_reply = Path(".prifly/fixture-lose-chat-reply")
        if lost_reply.is_file():
            lost_reply.unlink()
            sys.exit(1)
    if record.exists():
        reply.update(status="found", chat_id=chat)
    else:
        reply.update(status="absent", reason="The fixture's complete local registry has no record for this operation.")
elif action == "read-answer":
    pending = Path(".prifly/fixture-answer.json")
    if pending.is_file():
        answer = json.loads(pending.read_text(encoding="utf-8"))
        if answer["task_id"] == request["task_id"]:
            reply["answer"] = answer
json.dump(reply, sys.stdout)
