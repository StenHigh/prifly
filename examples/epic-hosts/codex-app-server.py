#!/usr/bin/env python3
"""Reference epic-host/1 adapter for one trusted local Codex account."""

import base64
import contextlib
import hashlib
import json
import os
from pathlib import Path
import re
import socket
import sqlite3
import struct
import sys
import time


def reply(status, **fields):
    return {"schema_version": "epic-host/1", "status": status, **fields}


class CodexRPCError(RuntimeError):
    def __init__(self, method, code):
        super().__init__(f"Codex rejected {method} ({code})")
        self.code = code


class Codex:
    def __init__(self, connection, source):
        self.connection = connection
        self.source = source
        self.seq = 0

    def frame(self, opcode, data):
        size = len(data)
        header = bytes([0x80 | opcode])
        if size < 126:
            header += bytes([0x80 | size])
        elif size < 1 << 16:
            header += b"\xfe" + struct.pack("!H", size)
        else:
            header += b"\xff" + struct.pack("!Q", size)
        mask = os.urandom(4)
        self.connection.sendall(header + mask + bytes(value ^ mask[i % 4] for i, value in enumerate(data)))

    def send(self, message):
        self.frame(1, json.dumps(message).encode())

    def read(self, size):
        data = self.source.read(size)
        if len(data) != size:
            raise RuntimeError("Codex disconnected")
        return data

    def receive(self):
        contents = bytearray()
        while True:
            flags, size = self.read(2)
            opcode = flags & 0x0f
            if flags & 0x70 or size & 0x80:
                raise RuntimeError("Codex sent an unsupported WebSocket frame")
            if size == 126:
                size = int.from_bytes(self.read(2), "big")
            elif size == 127:
                size = int.from_bytes(self.read(8), "big")
            if size + len(contents) > 16 << 20:
                raise RuntimeError("Codex message exceeds 16 MiB")
            part = self.read(size)
            if opcode == 9:
                self.frame(10, part)
                continue
            if opcode == 10:
                continue
            if opcode not in (0, 1):
                raise RuntimeError("Codex closed the connection or sent an unsupported message")
            contents.extend(part)
            if flags & 0x80:
                return json.loads(contents)

    def call(self, method, params):
        self.seq += 1
        self.send({"id": self.seq, "method": method, "params": params})
        deadline = time.monotonic() + 8
        while time.monotonic() < deadline:
            message = self.receive()
            if "method" not in message and message.get("id") == self.seq:
                if "error" in message:
                    raise CodexRPCError(method, message["error"]["code"])
                return message["result"]
        raise RuntimeError(f"Codex did not finish {method}")


@contextlib.contextmanager
def connect(socket_path):
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as connection:
        connection.settimeout(8)
        connection.connect(socket_path)
        key = base64.b64encode(os.urandom(16))
        expected = base64.b64encode(hashlib.sha1(key + b"258EAFA5-E914-47DA-95CA-C5AB0DC85B11").digest())
        connection.sendall(b"GET / HTTP/1.1\r\nHost: localhost\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n"
                           b"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + key + b"\r\n\r\n")
        with connection.makefile("rb") as source:
            status = source.readline(4096).split()
            if len(status) < 2 or status[1] != b"101":
                raise RuntimeError("Codex refused the WebSocket upgrade")
            upgraded = False
            for _ in range(32):
                line = source.readline(4096)
                if line == b"\r\n":
                    break
                name, _, value = line.partition(b":")
                if name.lower() == b"sec-websocket-accept" and value.strip() == expected:
                    upgraded = True
            else:
                raise RuntimeError("Codex sent incomplete WebSocket headers")
            if not upgraded:
                raise RuntimeError("Codex did not prove the WebSocket upgrade")
            client = Codex(connection, source)
            client.call("initialize", {"clientInfo": {"name": "prifly-epic-host", "version": "1.0.0"}})
            client.send({"method": "initialized"})
            yield client


def reserve(db, key):
    cursor = db.execute("INSERT OR IGNORE INTO operations (id, chat) VALUES (?, NULL)", (key,))
    db.commit()
    return cursor.rowcount == 1


def save_chat(db, operation, chat):
    db.execute("UPDATE operations SET chat=? WHERE id=? AND (chat IS NULL OR chat=?)", (chat, operation, chat))
    db.commit()


def chat_reply(chat):
    return reply("found", chat_id=chat, chat_url=f"codex://threads/{chat}")


def find_chat(client, location):
    chats = []
    for archived in (False, True):
        found = client.call("thread/list", {"cwd": str(location), "archived": archived,
                                            "limit": 2, "useStateDbOnly": True})
        chats.extend(item["id"] for item in found["data"] if item["cwd"] == str(location))
        if found.get("nextCursor"):
            return None
    return chats[0] if len(chats) == 1 else None


def open_chat(client, db, state, action, view, task):
    operation = task["state"]["chat"]["operation_id"]
    key = hashlib.sha256(f"{view['authority_id']}\0{operation}".encode()).hexdigest()
    stored = db.execute("SELECT chat FROM operations WHERE id=?", (key,)).fetchone()
    if stored and stored[0]:
        client.call("thread/read", {"threadId": stored[0]})
        return chat_reply(stored[0])
    location = state / key
    if stored:
        recovered = find_chat(client, location)
        if recovered:
            save_chat(db, key, recovered)
            return chat_reply(recovered)
        return reply("unknown")
    if action == "find-chat":
        return reply("unknown")
    location.mkdir(mode=0o700, exist_ok=True)
    if not reserve(db, key):
        return reply("unknown")
    created = client.call("thread/start", {"cwd": str(location), "ephemeral": False})
    chat = created["thread"]["id"]
    save_chat(db, key, chat)
    return chat_reply(chat)


def send_notice(client, db, chat, key, text):
    key = hashlib.sha256(f"{chat}\0{key}".encode()).hexdigest()
    thread = client.call("thread/read", {"threadId": chat})["thread"]
    status = thread["status"]["type"]
    if status == "active":
        return
    if status == "notLoaded":
        client.call("thread/resume", {"threadId": chat, "excludeTurns": True})
    if not reserve(db, key):
        return
    client.call("turn/start", {"threadId": chat, "cwd": str(Path.cwd()), "clientUserMessageId": key,
                               "input": [{"type": "text", "text": text, "text_elements": []}]})


def items_in_chat(client, chat):
    thread = client.call("thread/read", {"threadId": chat})["thread"]
    if thread.get("historyMode") == "paginated":
        try:
            page = client.call("thread/items/list", {"threadId": chat, "limit": 100, "sortDirection": "desc"})
        except CodexRPCError as error:
            # App Server 0.167.1 has no item history to page before the first turn.
            if error.code == -32601 and thread.get("preview") == "" and thread["status"]["type"] == "idle":
                return
            raise
        while True:
            for entry in page["data"]:
                yield entry["item"]
            cursor = page.get("nextCursor")
            if not cursor:
                break
            page = client.call("thread/items/list", {"threadId": chat, "limit": 100,
                               "sortDirection": "desc", "cursor": cursor})
        return
    thread = client.call("thread/read", {"threadId": chat, "includeTurns": True})["thread"]
    for turn in reversed(thread["turns"]):
        yield from reversed(turn["items"])


def monitor_delivery(task, chat, participant):
    raw = os.environ.get("PRIFLY_EPIC_MONITOR_ANSWER")
    if not raw:
        return None
    delivery = json.loads(raw)
    answer = delivery["decision"]
    pending = task["pending_decision"]
    if (delivery["chat_id"] != chat or participant not in delivery["answerers"]
            or answer["schema_version"] != "decision-answer/1"
            or answer["request_digest"] != task["pending_decision_digest"]
            or answer["expected_run_version"] != task["run_version"]
            or any(answer[k] != pending[k] for k in ("run_id", "decision_id", "definition_digest"))):
        return None
    return answer


def deliver_monitor_answer(client, db, chat, answer):
    digest, version = answer["request_digest"], answer["expected_run_version"]
    key = hashlib.sha256(f"monitor-answer\0{chat}\0{digest}\0{version}".encode()).hexdigest()
    if db.execute("SELECT 1 FROM operations WHERE id=?", (key,)).fetchone():
        return
    text = f"/prifly-answer {digest} @{version} " + json.dumps(answer["value"], ensure_ascii=False)
    params = {"threadId": chat, "clientUserMessageId": key,
              "input": [{"type": "text", "text": text, "text_elements": []}]}
    thread = client.call("thread/read", {"threadId": chat})["thread"]
    if thread["status"]["type"] == "notLoaded":
        thread = client.call("thread/resume", {"threadId": chat, "excludeTurns": True})["thread"]
    status = thread["status"]["type"]
    method = "turn/start"
    if status == "active":
        if thread.get("historyMode") == "paginated":
            turns = client.call("thread/turns/list", {"threadId": chat, "limit": 1, "sortDirection": "desc"})["data"]
        else:
            turns = client.call("thread/read", {"threadId": chat, "includeTurns": True})["thread"]["turns"][-1:]
        if not turns or turns[0]["status"] != "inProgress":
            return
        method = "turn/steer"
        params["expectedTurnId"] = turns[0]["id"]
    elif status != "idle":
        return
    # After an ambiguous transport failure, wait for the actual message.
    # A second host tick must never publish another copy.
    if reserve(db, key):
        try:
            client.call(method, params)
        except CodexRPCError as error:
            # Invalid parameters or an unknown method never started a turn.
            # An idle tick can use turn/start after an active turn finishes.
            if error.code in (-32601, -32602):
                db.execute("DELETE FROM operations WHERE id=?", (key,))
                db.commit()
        except (OSError, RuntimeError):
            # The server may have stored the message before disconnecting.
            # Keep the reservation and reconcile from history on the next tick.
            return


def read_answer(client, db, view, task, chat, participant):
    decision = task["pending_decision"]
    digest = task["pending_decision_digest"]
    prefix = f"/prifly-answer {digest} "
    delivery = monitor_delivery(task, chat, participant)
    for item in items_in_chat(client, chat):
        if item["type"] != "userMessage" or len(item["content"]) != 1:
            continue
        content = item["content"][0]
        if content["type"] != "text" or not content["text"].startswith(prefix):
            continue
        payload = content["text"][len(prefix):]
        stamped = payload.startswith("@")
        if stamped:
            mark, _, payload = payload.partition(" ")
            if delivery is None or mark != f"@{task['run_version']}":
                continue
        try:
            value = json.loads(payload)
        except ValueError:
            continue
        if stamped and json.dumps(value, sort_keys=True) != json.dumps(delivery["value"], sort_keys=True):
            continue
        message_id = hashlib.sha256(f"{prefix}\0{item['id']}".encode()).hexdigest()
        return reply("answered", answer={
            "schema_version": "epic-answer/1", "orchestrator_run_id": view["orchestrator_run_id"],
            "task_id": task["definition"]["id"], "host": view["host"], "chat_id": chat,
            "participant": participant, "message_id": message_id,
            "decision": {"schema_version": "decision-answer/1", "run_id": decision["run_id"],
                         "decision_id": decision["decision_id"], "definition_digest": decision["definition_digest"],
                         "request_digest": digest, "expected_run_version": task["run_version"], "value": value},
        })
    if delivery is not None:
        deliver_monitor_answer(client, db, chat, delivery)
        return reply("waiting")
    text = (f"Pri-Fly: Run {decision['run_id']} awaits the decision {decision['decision_id']}. "
            f"Ask the project operator to send a message in this chat with the text `{prefix}<JSON value>`. "
            "Keep the current Run ID. Do not answer the decision yourself.")
    send_notice(client, db, chat, digest, text)
    return reply("waiting")


def handle(client, db, state, participant, request):
    action, view = request["action"], request["epic"]
    if request["schema_version"] != "epic-host/1" or view["host"] != "codex-app":
        return reply("unsupported")
    if action == "hello":
        return reply("ready", host="codex-app")
    task = next(task for task in view["tasks"] if task["definition"]["id"] == request["task_id"])
    if action in {"open-chat", "find-chat"}:
        return open_chat(client, db, state, action, view, task)
    chat = task["state"]["chat"]["id"]
    if action == "read-answer":
        return read_answer(client, db, view, task, chat, participant)
    if action != "wake-chat":
        return reply("unsupported")
    run_id = task["state"].get("run_id")
    binding = (f"epic Run {view['orchestrator_run_id']}, task {task['definition']['id']}, "
               f"host {view['host']}, chat {chat}")
    if run_id:
        text = f"Pri-Fly task {binding} already has Run {run_id}. Continue hosting this Run at its current boundary."
    else:
        launches = ", ".join(task["definition"]["launches"])
        text = (f"Pri-Fly task {binding}. {task['definition']['description']} "
                f"Review and choose from the approved project launches [{launches}]. "
                "Use the Pri-Fly project epic operator guide to prepare a launch for this chat.")
    send_notice(client, db, chat, run_id or f"launch:{len(task['state'].get('run_history', []))}", text)
    return reply("ready")


def main():
    socket_path = os.environ["PRIFLY_EPIC_CODEX_SOCKET"]
    state = Path(os.environ["PRIFLY_EPIC_CODEX_STATE"]).resolve(strict=True)
    participant = os.environ["PRIFLY_EPIC_CODEX_PARTICIPANT"]
    if not Path(socket_path).is_absolute() or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}", participant):
        raise ValueError("Configure an absolute Codex socket path and one local participant")
    if state.stat().st_uid != os.getuid() or state.stat().st_mode & 0o077:
        raise ValueError("The adapter state directory must be private to the local operator")
    with contextlib.closing(sqlite3.connect(state / "adapter.sqlite3")) as db, connect(socket_path) as client:
        db.execute("CREATE TABLE IF NOT EXISTS operations (id TEXT PRIMARY KEY, chat TEXT)")
        print(json.dumps(handle(client, db, state, participant, json.load(sys.stdin))))


if __name__ == "__main__":
    try:
        main()
    except (KeyError, OSError, ValueError, RuntimeError, sqlite3.Error) as error:
        sys.exit(f"Codex epic adapter: {error}")
