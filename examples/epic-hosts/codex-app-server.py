#!/usr/bin/env python3
"""Reference epic-host/1 adapter for one trusted local Codex account."""

import argparse
import base64
import contextlib
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import socket
import sqlite3
import struct
import subprocess
import sys
import time


REVIEWER_ENV = "PRIFLY_EPIC_CODEX_APPROVALS_REVIEWER"


def reply(status, **fields):
    return {"schema_version": "epic-host/1", "status": status, **fields}


class CodexNotSent(OSError):
    """The peer cannot have received a complete WebSocket request."""


class CodexRPCError(RuntimeError):
    def __init__(self, method, code, message=""):
        super().__init__(f"Codex rejected {method} ({code})")
        self.code = code
        self.message = message


class ApprovalReviewerError(RuntimeError):
    def __init__(self, message, before_dispatch=False):
        super().__init__(message)
        self.before_dispatch = before_dispatch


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
        frame = memoryview(header + mask + bytes(value ^ mask[i % 4] for i, value in enumerate(data)))
        while frame:
            try:
                sent = self.connection.send(frame)
            except OSError as error:
                raise CodexNotSent(str(error)) from error
            if not sent:
                raise CodexNotSent("Codex disconnected while writing a request")
            frame = frame[sent:]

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
                try:
                    self.frame(10, part)
                except CodexNotSent as error:
                    raise OSError(str(error)) from error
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
                    error = message["error"]
                    raise CodexRPCError(method, error["code"], error.get("message", ""))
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


def call_with_reviewer(client, method, params, reviewer):
    if not reviewer:
        return client.call(method, params)
    try:
        return client.call(method, {**params, "approvalsReviewer": reviewer})
    except CodexRPCError as error:
        # Codex validates thread settings before applying any turn input.
        before_dispatch = error.code in (-32601, -32602) or (
            method == "turn/start" and error.code == -32600
            and error.message.startswith("invalid thread settings override:"))
        detail = f": {error.message[:1024]}" if error.message else ""
        raise ApprovalReviewerError(
            f"Could not apply Codex approvalsReviewer {reviewer!r}: {error}{detail}", before_dispatch) from error


def verify_thread_reviewer(result, reviewer):
    if not reviewer:
        return
    effective = result.get("approvalsReviewer")
    if effective != reviewer:
        raise ApprovalReviewerError(
            f"Codex applied approvalsReviewer {effective!r} instead of {reviewer!r}. "
            "Check the Codex version and managed approval settings.")
    if reviewer == "auto_review" and result.get("approvalPolicy") == "never":
        raise ApprovalReviewerError("Codex approvalPolicy 'never' cannot route requests to 'auto_review'. "
                                    "Configure an interactive approval policy in Codex.")


def resume_chat(client, chat, reviewer):
    result = call_with_reviewer(client, "thread/resume", {"threadId": chat, "excludeTurns": True}, reviewer)
    verify_thread_reviewer(result, reviewer)
    return result["thread"]


def release_operation(db, key):
    db.execute("DELETE FROM operations WHERE id=?", (key,))
    db.commit()


def reserve(db, key):
    cursor = db.execute("INSERT OR IGNORE INTO operations (id, chat) VALUES (?, NULL)", (key,))
    db.commit()
    return cursor.rowcount == 1


def save_chat(db, operation, chat, reviewer=None):
    with db:
        updated = db.execute("UPDATE operations SET chat=? WHERE id=? AND (chat IS NULL OR chat=?)",
                             (chat, operation, chat))
        if updated.rowcount and reviewer:
            db.execute("INSERT OR IGNORE INTO chat_reviewers VALUES (?, ?)", (operation, reviewer))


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


def confirm_chat_name(client, db, key, thread, name):
    chat = thread["id"]
    if name and not db.execute("SELECT 1 FROM named_chats WHERE operation = ?", (key,)).fetchone():
        if thread.get("name") != name:
            client.call("thread/name/set", {"threadId": chat, "name": name})
        db.execute("INSERT OR IGNORE INTO named_chats VALUES (?)", (key,))
        db.commit()
    return chat_reply(chat)


def open_named_chat(client, db, state, key, action, name, reviewer=None):
    stored = db.execute("SELECT chat FROM operations WHERE id = ?", (key,)).fetchone()
    location = state / key
    if stored:
        chat = stored[0] or find_chat(client, location)
        if not chat:
            return reply("unknown")
        if not stored[0]:
            save_chat(db, key, chat)
        verified = reviewer and db.execute(
            "SELECT 1 FROM chat_reviewers WHERE operation = ? AND reviewer = ?", (key, reviewer)).fetchone()
        if reviewer and not verified:
            thread = resume_chat(client, chat, reviewer)
            save_chat(db, key, chat, reviewer)
        else:
            thread = client.call("thread/read", {"threadId": chat})["thread"]
        return confirm_chat_name(client, db, key, thread, name)
    if action == "find-chat":
        return reply("unknown")
    location.mkdir(mode=0o700, exist_ok=True)
    if not reserve(db, key):
        return reply("unknown")
    result = call_with_reviewer(client, "thread/start", {"cwd": str(location), "ephemeral": False}, reviewer)
    thread = result["thread"]
    try:
        verify_thread_reviewer(result, reviewer)
    except ApprovalReviewerError:
        save_chat(db, key, thread["id"])
        raise
    save_chat(db, key, thread["id"], reviewer)
    return confirm_chat_name(client, db, key, thread, name)


def open_chat(client, db, state, action, view, task, reviewer=None):
    operation = task["state"]["chat"]["operation_id"]
    key = hashlib.sha256(f"{view['authority_id']}\0{operation}".encode()).hexdigest()
    name = os.environ.get("PRIFLY_EPIC_CHAT_NAME", "")
    return open_named_chat(client, db, state, key, action, name, reviewer)


def initialize_journal(db):
    db.execute("CREATE TABLE IF NOT EXISTS operations (id TEXT PRIMARY KEY, chat TEXT)")
    db.execute("CREATE TABLE IF NOT EXISTS named_chats (operation TEXT PRIMARY KEY)")
    db.execute("CREATE TABLE IF NOT EXISTS coordinator_requests "
               "(operation TEXT PRIMARY KEY, arguments TEXT NOT NULL, name TEXT NOT NULL)")
    db.execute("CREATE TABLE IF NOT EXISTS epic_reviewers "
               "(authority TEXT NOT NULL, run TEXT NOT NULL, reviewer TEXT NOT NULL, PRIMARY KEY (authority, run))")
    db.execute("CREATE TABLE IF NOT EXISTS chat_reviewers (operation TEXT PRIMARY KEY, reviewer TEXT NOT NULL)")


def epic_reviewer(db, view):
    configured = os.environ.get(REVIEWER_ENV)
    if configured not in (None, "auto_review", "user"):
        raise ApprovalReviewerError(f"Set {REVIEWER_ENV} to 'auto_review' or 'user', or leave it unset.")
    scope = (view["authority_id"], view["orchestrator_run_id"])
    query = "SELECT reviewer FROM epic_reviewers WHERE authority = ? AND run = ?"
    stored = db.execute(query, scope).fetchone()
    if stored is None:
        with db:
            db.execute("INSERT OR IGNORE INTO epic_reviewers VALUES (?, ?, ?)", (*scope, configured or ""))
            stored = db.execute(query, scope).fetchone()
    reviewer = stored[0]
    if configured is not None and configured != reviewer:
        raise ApprovalReviewerError(f"{REVIEWER_ENV} selects {configured!r}. "
                                    f"This epic already uses {reviewer or 'Codex defaults'!r}.")
    return reviewer or None


def pin_coordinator_name(db, key, arguments, name):
    with db:
        db.execute("INSERT OR IGNORE INTO coordinator_requests VALUES (?, ?, ?)", (key, arguments, name))
        stored_arguments, stored_name = db.execute(
            "SELECT arguments, name FROM coordinator_requests WHERE operation = ?", (key,)).fetchone()
        if stored_arguments != arguments:
            raise ValueError("This coordinator command ID belongs to a different request")
    return stored_name


def open_coordinator(socket_path, state, args):
    parser = argparse.ArgumentParser(description="Open a named Codex chat before launching the coordinator Run.")
    parser.add_argument("--repository", required=True)
    parser.add_argument("--epic-id", required=True)
    parser.add_argument("--epic-number")
    parser.add_argument("--run-name")
    parser.add_argument("--command-id", required=True, help="stable identity for this chat operation")
    options = parser.parse_args(args)
    if not options.command_id.strip():
        parser.error("--command-id must be nonempty")
    command = ["prifly", "project", "epic", "chat-name", "--json",
               f"--repository={options.repository}", f"--epic-id={options.epic_id}"]
    if options.epic_number is not None:
        command.append(f"--epic-number={options.epic_number}")
    if options.run_name is not None:
        command.append(f"--run-name={options.run_name}")
    named = json.loads(subprocess.run(command, check=True, stdout=subprocess.PIPE, text=True).stdout)
    if named.get("schema_version") != "epic-chat-name/1":
        raise ValueError("Unsupported coordinator chat name response")
    key = hashlib.sha256(f"coordinator\0{named['authority_id']}\0{options.command_id}".encode()).hexdigest()
    arguments = json.dumps([options.epic_id, options.epic_number, options.run_name])
    with (state / f"{key}.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        with contextlib.closing(sqlite3.connect(state / "adapter.sqlite3")) as db:
            initialize_journal(db)
            name = pin_coordinator_name(db, key, arguments, named["name"])
            with connect(socket_path) as client:
                return open_named_chat(client, db, state, key, "open-chat", name)



def send_notice(client, db, chat, key, text, reviewer=None):
    key = hashlib.sha256(f"{chat}\0{key}".encode()).hexdigest()
    thread = client.call("thread/read", {"threadId": chat})["thread"]
    status = thread["status"]["type"]
    if status == "active":
        return
    if status == "notLoaded":
        resume_chat(client, chat, reviewer)
    if not reserve(db, key):
        return
    params = {"threadId": chat, "cwd": str(Path.cwd()), "clientUserMessageId": key,
              "input": [{"type": "text", "text": text, "text_elements": []}]}
    try:
        call_with_reviewer(client, "turn/start", params, reviewer)
    except ApprovalReviewerError as error:
        if error.before_dispatch:
            release_operation(db, key)
        raise


def answer_history_page(client, chat, thread, cursor=None):
    if thread.get("historyMode") == "paginated":
        params = {"threadId": chat, "limit": 100, "sortDirection": "desc"}
        if cursor:
            params["cursor"] = cursor
        try:
            page = client.call("thread/items/list", params)
        except CodexRPCError as error:
            if error.code == -32601 and not cursor and thread.get("preview") == "" and thread["status"]["type"] == "idle":
                return (), None
            raise
        return (entry["item"] for entry in page["data"]), page.get("nextCursor")
    full = client.call("thread/read", {"threadId": chat, "includeTurns": True})["thread"]
    return (item for turn in reversed(full["turns"]) for item in reversed(turn["items"])), None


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


def monitor_message_key(chat, answer):
    digest, version = answer["request_digest"], answer["expected_run_version"]
    return hashlib.sha256(f"monitor-answer\0{chat}\0{digest}\0{version}".encode()).hexdigest()


def authorize_monitor_send():
    descriptor = os.environ.get("PRIFLY_EPIC_MONITOR_CHECK_FD")
    if descriptor is None:
        return False
    with socket.socket(fileno=int(descriptor)) as check:
        check.sendall(b"\x01")
        return check.recv(1) == b"\x01"


def deliver_monitor_answer(client, db, chat, thread, key, answer, reviewer=None):
    digest, version = answer["request_digest"], answer["expected_run_version"]
    text = f"/prifly-answer {digest} @{version} " + json.dumps(answer["value"], ensure_ascii=False)
    params = {"threadId": chat, "clientUserMessageId": key,
              "input": [{"type": "text", "text": text, "text_elements": []}]}
    if thread["status"]["type"] == "notLoaded":
        thread = resume_chat(client, chat, reviewer)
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
    if not reserve(db, key):
        return
    try:
        current = authorize_monitor_send()
    except OSError:
        release_operation(db, key)
        raise
    if not current:
        release_operation(db, key)
        return
    try:
        call_with_reviewer(client, method, params, reviewer if method == "turn/start" else None)
    except CodexNotSent:
        release_operation(db, key)
    except ApprovalReviewerError as error:
        if error.before_dispatch:
            release_operation(db, key)
        raise
    except CodexRPCError as error:
        # Rejection before turn handling is safe to retry. Other errors may
        # have happened after applying the request.
        if error.code in (-32601, -32602):
            release_operation(db, key)
        else:
            print(f"Codex epic answer: waiting to verify delivery ({error})", file=sys.stderr)
    except (OSError, RuntimeError) as error:
        print(f"Codex epic answer: waiting to verify delivery ({error})", file=sys.stderr)


def answer_from_items(items, prefix, delivery, key):
    for item in items:
        if item["type"] != "userMessage" or len(item["content"]) != 1:
            continue
        content = item["content"][0]
        if content["type"] != "text" or not content["text"].startswith(prefix):
            continue
        payload = content["text"][len(prefix):]
        stamped = payload.startswith("@")
        if stamped:
            mark, _, payload = payload.partition(" ")
            if delivery is None or item.get("clientId") != key or mark != f"@{delivery['expected_run_version']}":
                continue
        try:
            value = json.loads(payload)
        except ValueError:
            continue
        if stamped and json.dumps(value, sort_keys=True) != json.dumps(delivery["value"], sort_keys=True):
            continue
        return item["id"], value
    return None


def read_answer(client, db, view, task, chat, participant, reviewer=None):
    decision = task["pending_decision"]
    digest = task["pending_decision_digest"]
    prefix = f"/prifly-answer {digest} "
    delivery = monitor_delivery(task, chat, participant)
    key = monitor_message_key(chat, delivery) if delivery else None
    operation = db.execute("SELECT chat FROM operations WHERE id=?", (key,)).fetchone() if key else None
    thread = client.call("thread/read", {"threadId": chat})["thread"]
    items, next_cursor = answer_history_page(client, chat, thread)
    found = answer_from_items(items, prefix, delivery if operation else None, key)
    # Reconcile sent messages in older history without delaying the first
    # delivery or scanning the whole chat again at every poll.
    if not found and operation and next_cursor:
        if operation[0]:
            try:
                older, next_cursor = answer_history_page(client, chat, thread, operation[0])
                found = answer_from_items(older, prefix, delivery, key)
            except CodexRPCError as error:
                if error.code != -32602:
                    raise
                next_cursor = None
        db.execute("UPDATE operations SET chat=? WHERE id=?", (next_cursor, key))
        db.commit()
    if found:
        item_id, value = found
        message_id = hashlib.sha256(f"{prefix}\0{item_id}".encode()).hexdigest()
        return reply("answered", answer={
            "schema_version": "epic-answer/1", "orchestrator_run_id": view["orchestrator_run_id"],
            "task_id": task["definition"]["id"], "host": view["host"], "chat_id": chat,
            "participant": participant, "message_id": message_id,
            "decision": {"schema_version": "decision-answer/1", "run_id": decision["run_id"],
                         "decision_id": decision["decision_id"], "definition_digest": decision["definition_digest"],
                         "request_digest": digest, "expected_run_version": task["run_version"], "value": value},
        })
    if delivery is not None:
        if not operation:
            deliver_monitor_answer(client, db, chat, thread, key, delivery, reviewer)
        return reply("waiting")
    text = (f"Pri-Fly: Run {decision['run_id']} awaits the decision {decision['decision_id']}. "
            f"Ask the project operator to send a message in this chat with the text `{prefix}<JSON value>`. "
            "Keep the current Run ID. Do not answer the decision yourself.")
    send_notice(client, db, chat, digest, text, reviewer)
    return reply("waiting")


def handle(client, db, state, participant, request, reviewer=None):
    action, view = request["action"], request["epic"]
    task = next(task for task in view["tasks"] if task["definition"]["id"] == request["task_id"])
    if action in {"open-chat", "find-chat"}:
        return open_chat(client, db, state, action, view, task, reviewer)
    chat = task["state"]["chat"]["id"]
    if action == "read-answer":
        return read_answer(client, db, view, task, chat, participant, reviewer)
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
                "Use the Pri-Fly project epic operator guide to prepare a launch for this chat. "
                "Choose worktree mode for tasks that need project commands or tests. "
                "For a new Git worktree, follow the project profile's worktree_naming policy. "
                "Pass any required --naming-input NAME=FILE values unchanged to prepare and start.")
    text += (
        "\n\nUse Pri-Fly control commands from the host. "
        "For project commands and tests, use the Git worktree assigned to this Run. "
        "Get its exact path from the Run's reported workspace_path or the Attempt's repository_workspace. "
        "Use that path as --workspace for worktree-env ensure. "
        "Use the project's declared --config and --profile. "
        "Run project commands and tests only in that isolated environment. "
        "If the environment is unavailable, report the reason and pause those commands and tests."
    )
    send_notice(client, db, chat, run_id or f"launch:{len(task['state'].get('run_history', []))}", text, reviewer)
    return reply("ready")


def main():
    socket_path = os.environ["PRIFLY_EPIC_CODEX_SOCKET"]
    state = Path(os.environ["PRIFLY_EPIC_CODEX_STATE"]).resolve(strict=True)
    participant = os.environ["PRIFLY_EPIC_CODEX_PARTICIPANT"]
    if not Path(socket_path).is_absolute() or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}", participant):
        raise ValueError("Configure an absolute Codex socket path and one local participant")
    if state.stat().st_uid != os.getuid() or state.stat().st_mode & 0o077:
        raise ValueError("The adapter state directory must be private to the local operator")
    if sys.argv[1:2] == ["open-coordinator"]:
        print(json.dumps(open_coordinator(socket_path, state, sys.argv[2:])))
        return
    if len(sys.argv) > 1:
        raise ValueError("Expected open-coordinator or an epic-host request on stdin")
    request = json.load(sys.stdin)
    if request["schema_version"] != "epic-host/1" or request["epic"]["host"] != "codex-app":
        print(json.dumps(reply("unsupported")))
        return
    try:
        with contextlib.closing(sqlite3.connect(state / "adapter.sqlite3")) as db:
            initialize_journal(db)
            reviewer = epic_reviewer(db, request["epic"])
            if request["action"] == "hello":
                result = reply("ready", host="codex-app")
            else:
                with connect(socket_path) as client:
                    result = handle(client, db, state, participant, request, reviewer)
    except ApprovalReviewerError as error:
        result = reply("unsupported", reason=str(error))
    except (OSError, RuntimeError) as error:
        if request.get("action") != "read-answer":
            raise
        print(f"Codex epic answer: will check again ({error})", file=sys.stderr)
        result = reply("waiting")
    print(json.dumps(result))


if __name__ == "__main__":
    try:
        main()
    except (KeyError, OSError, ValueError, RuntimeError, sqlite3.Error, subprocess.CalledProcessError) as error:
        sys.exit(f"Codex epic adapter: {error}")
