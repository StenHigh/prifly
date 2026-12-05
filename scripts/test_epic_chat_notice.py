import contextlib
import importlib.util
from pathlib import Path
from tempfile import TemporaryDirectory
import sqlite3
import unittest
from unittest.mock import Mock, call, patch


source = Path(__file__).resolve().parents[1] / "examples/epic-hosts/codex-app-server.py"
spec = importlib.util.spec_from_file_location("epic_codex_adapter", source)
adapter = importlib.util.module_from_spec(spec)
spec.loader.exec_module(adapter)


class EpicChatNoticeTest(unittest.TestCase):
    def assert_chat_notice(self, run_id, expected_text):
        db = sqlite3.connect(":memory:")
        self.addCleanup(db.close)
        db.execute("CREATE TABLE operations (id TEXT PRIMARY KEY, chat TEXT)")
        client = Mock(spec=["call"])
        client.call.side_effect = [{"thread": {"status": {"type": "idle"}}}, {}]
        request = {
            "schema_version": "epic-host/1",
            "action": "wake-chat",
            "task_id": "task-1",
            "epic": {
                "host": "codex-app",
                "orchestrator_run_id": "epic-1",
                "tasks": [{
                    "definition": {"id": "task-1", "description": "Implement the report.", "launches": ["report"]},
                    "state": {"chat": {"id": "bound-chat"}, "run_id": run_id},
                }],
            },
        }

        result = adapter.handle(client, db, None, "operator", request)

        self.assertEqual(result["status"], "ready")
        self.assertEqual([call.args[0] for call in client.call.call_args_list], ["thread/read", "turn/start"])
        payload = client.call.call_args.args[1]
        self.assertEqual(payload["threadId"], "bound-chat")
        text = payload["input"][0]["text"]
        self.assertIn(expected_text, text)
        self.assertIn("Use Pri-Fly control commands from the host", text)
        self.assertIn("reported workspace_path", text)
        self.assertIn("Use that path as --workspace for worktree-env ensure", text)
        self.assertIn("Run project commands and tests only in that isolated environment", text)
        self.assertIn("If the environment is unavailable, report the reason", text)
        return text

    def test_new_run_notice_requires_isolation(self):
        text = self.assert_chat_notice(None, "approved project launches [report]")
        self.assertIn("Choose worktree mode for tasks that need project commands or tests", text)
        self.assertIn("worktree_naming policy", text)
        self.assertIn("--naming-input NAME=FILE values unchanged to prepare and start", text)

    def test_existing_run_notice_requires_isolation(self):
        self.assert_chat_notice("run-1", "already has Run run-1")


class EpicChatNameTest(unittest.TestCase):
    def setUp(self):
        directory = self.enterContext(TemporaryDirectory())
        self.state = Path(directory)
        self.db = sqlite3.connect(":memory:")
        self.addCleanup(self.db.close)
        adapter.initialize_journal(self.db)
        self.client = Mock(spec=["call"])

    def test_names_new_and_delayed_tasks_before_publishing(self):
        view = {"authority_id": "test-authority"}
        for task_id, chat, name in [
            ("default-805", "first-chat", "Yolo Epic: 688 task: 805"),
            ("frontend-check", "later-chat", "Yolo Epic: 688 task: frontend-check"),
        ]:
            task = {"state": {"chat": {"operation_id": task_id}}}
            self.client.call.reset_mock()
            self.client.call.side_effect = [{"thread": {"id": chat}}, {}]
            with patch.dict(adapter.os.environ, {"PRIFLY_EPIC_CHAT_NAME": name}):
                found = adapter.open_chat(self.client, self.db, self.state, "open-chat", view, task)
            self.assertEqual(found, adapter.chat_reply(chat))
            self.assertEqual([request.args[0] for request in self.client.call.call_args_list],
                             ["thread/start", "thread/name/set"])
            self.client.call.assert_called_with("thread/name/set", {"threadId": chat, "name": name})

    def test_coordinator_replay_keeps_the_original_request_and_name(self):
        args = ["--repository", str(self.state), "--epic-id", "default-688", "--command-id", "request"]
        original = '{"schema_version":"epic-chat-name/1","authority_id":"authority","name":"Yolo Epic: 688"}'
        later = '{"schema_version":"epic-chat-name/1","authority_id":"authority","name":"New Project Epic: 688"}'
        another = ["--repository", str(self.state), "--epic-id", "default-689", "--command-id", "request"]
        self.client.call.side_effect = [
            {"thread": {"id": "coordinator"}}, OSError("lost response"),
            {"thread": {"id": "coordinator"}}, {},
        ]
        with (patch.object(adapter, "connect", side_effect=lambda _: contextlib.nullcontext(self.client)),
              patch.object(adapter.subprocess, "run", side_effect=[Mock(stdout=original), Mock(stdout=later), Mock(stdout=later)])):
            with self.assertRaises(OSError):
                adapter.open_coordinator("test-socket", self.state, args)
            self.assertEqual(adapter.open_coordinator("test-socket", self.state, args), adapter.chat_reply("coordinator"))
            self.client.call.assert_called_with("thread/name/set", {"threadId": "coordinator", "name": "Yolo Epic: 688"})
            with self.assertRaisesRegex(ValueError, "different request"):
                adapter.open_coordinator("test-socket", self.state, another)
        self.assertEqual([request.args[0] for request in self.client.call.call_args_list],
                         ["thread/start", "thread/name/set", "thread/read", "thread/name/set"])

    def test_reconciles_lost_name_response_without_renaming_a_chat_twice(self):
        name = "Yolo Epic: 688 task: 805"
        self.client.call.side_effect = [{"thread": {"id": "same-chat"}}, OSError("lost response")]
        with self.assertRaises(OSError):
            adapter.open_named_chat(self.client, self.db, self.state, "operation", "open-chat", name)

        self.client.call.reset_mock()
        self.client.call.side_effect = [{"thread": {"id": "same-chat", "name": name}},
                                        {"thread": {"id": "same-chat", "name": "My chat name"}}]
        for _ in range(2):
            found = adapter.open_named_chat(self.client, self.db, self.state, "operation", "find-chat", name)
            self.assertEqual(found, adapter.chat_reply("same-chat"))
        self.assertEqual(self.client.call.call_args_list, [call("thread/read", {"threadId": "same-chat"})] * 2)

    def test_recovers_created_chat_when_the_start_reply_was_lost(self):
        name = "Yolo Epic: 688"
        self.client.call.side_effect = OSError("lost response")
        with self.assertRaises(OSError):
            adapter.open_named_chat(self.client, self.db, self.state, "operation", "open-chat", name)

        self.client.call.reset_mock()
        self.client.call.side_effect = [
            {"data": [{"id": "recovered", "cwd": str(self.state / "operation")}]},
            {"data": []},
            {"thread": {"id": "recovered", "name": None}},
            {},
        ]
        found = adapter.open_named_chat(self.client, self.db, self.state, "operation", "find-chat", name)
        self.assertEqual(found, adapter.chat_reply("recovered"))
        self.assertEqual([request.args[0] for request in self.client.call.call_args_list],
                         ["thread/list", "thread/list", "thread/read", "thread/name/set"])


if __name__ == "__main__":
    unittest.main()
