import importlib.util
from pathlib import Path
import sqlite3
import unittest
from unittest.mock import Mock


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


if __name__ == "__main__":
    unittest.main()
