import hashlib
import importlib.util
import json
import os
from pathlib import Path
import sqlite3
import unittest
from unittest.mock import patch


source = Path(__file__).resolve().parents[1] / "examples/epic-hosts/codex-app-server.py"
spec = importlib.util.spec_from_file_location("epic_codex_adapter", source)
adapter = importlib.util.module_from_spec(spec)
spec.loader.exec_module(adapter)


class Chat:
    def __init__(self, active):
        self.active = active
        self.items = []
        self.sent = []
        self.lose_reply = False

    def call(self, method, params):
        assert params["threadId"] == "bound-chat"
        if method == "thread/read":
            return {"thread": {"status": {"type": "active" if self.active else "idle"}, "historyMode": "paginated"}}
        if method == "thread/items/list":
            return {"data": [{"item": i} for i in self.items]}
        if method == "thread/turns/list":
            return {"data": [{"id": "active-turn", "status": "inProgress"}]}
        assert method == ("turn/steer" if self.active else "turn/start")
        if self.active:
            assert params["expectedTurnId"] == "active-turn"
        self.sent.append(params)
        self.items.append({"id": "actual-message-id", "type": "userMessage", "content": params["input"]})
        if self.lose_reply:
            raise OSError("response lost after storing the message")
        return {}


class MonitorDeliveryTest(unittest.TestCase):
    def setUp(self):
        self.db = sqlite3.connect(":memory:")
        self.addCleanup(self.db.close)
        self.db.execute("CREATE TABLE operations (id TEXT PRIMARY KEY, chat TEXT)")
        self.view = {"orchestrator_run_id": "epic-1", "host": "codex-app"}
        self.pending = {"run_id": "run-1", "decision_id": "approve", "definition_digest": "definition"}
        self.task = {"definition": {"id": "task-1"}, "run_version": 7,
                     "pending_decision_digest": "request", "pending_decision": self.pending}
        self.delivery = {"chat_id": "bound-chat", "answerers": ["operator"], "decision": {
            **self.pending, "schema_version": "decision-answer/1", "request_digest": "request",
            "expected_run_version": 7, "value": False}}

    def read(self, client):
        with patch.dict(os.environ, {"PRIFLY_EPIC_MONITOR_ANSWER": json.dumps(self.delivery)}):
            return adapter.read_answer(client, self.db, self.view, self.task, "bound-chat", "operator")

    def test_idle_delivery_is_accepted_only_after_readback(self):
        client = Chat(False)
        self.assertEqual(self.read(client)["status"], "waiting")
        result = self.read(client)["answer"]
        self.assertIs(result["decision"]["value"], False)
        self.assertEqual(result["chat_id"], "bound-chat")
        expected = hashlib.sha256(b"/prifly-answer request \x00actual-message-id").hexdigest()
        self.assertEqual(result["message_id"], expected)
        self.assertEqual(len(client.sent), 1)

    def test_active_delivery_reconciles_lost_reply_and_never_reposts(self):
        client = Chat(True)
        client.lose_reply = True
        self.assertEqual(self.read(client)["status"], "waiting")
        recorded = client.items.pop()
        self.assertEqual(self.read(client)["status"], "waiting")
        client.items.append(recorded)
        self.assertEqual(self.read(client)["status"], "answered")
        self.task["run_version"] = 8
        self.assertEqual(self.read(client)["status"], "waiting")
        self.assertEqual(len(client.sent), 1)

    def test_wrong_participant_and_replaced_chat_cannot_publish(self):
        client = Chat(True)
        self.delivery["answerers"] = ["someone-else"]
        self.assertEqual(self.read(client)["status"], "waiting")
        self.delivery.update(answerers=["operator"], chat_id="different-chat")
        self.assertEqual(self.read(client)["status"], "waiting")
        self.assertFalse(client.sent)
