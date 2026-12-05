import contextlib
import io
import json
from pathlib import Path
import sqlite3
import sys
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import Mock, patch

from test_epic_chat_notice import adapter


class EpicCodexReviewerTest(unittest.TestCase):
    def setUp(self):
        self.state = Path(self.enterContext(TemporaryDirectory()))
        self.env = {
            "PRIFLY_EPIC_CODEX_SOCKET": str(self.state / "codex.sock"),
            "PRIFLY_EPIC_CODEX_STATE": str(self.state),
            "PRIFLY_EPIC_CODEX_PARTICIPANT": "operator",
        }
        self.client = Mock(spec=["call"])

    def request(self, action, task="one", chat="", reviewer=None, epic="epic-1",
                authority="authority-1", run_id=None):
        request = {
            "schema_version": "epic-host/1",
            "action": action,
            "task_id": task,
            "epic": {
                "authority_id": authority,
                "orchestrator_run_id": epic,
                "host": "codex-app",
                "tasks": [{
                    "definition": {"id": task, "description": "Prepare a report.", "launches": ["report"]},
                    "state": {"chat": {"id": chat, "operation_id": f"open-{epic}-{task}"}, "run_id": run_id},
                }],
            },
        }
        env = dict(self.env)
        if reviewer is not None:
            env["PRIFLY_EPIC_CODEX_APPROVALS_REVIEWER"] = reviewer
        with (patch.dict(adapter.os.environ, env, clear=True),
              patch.object(sys, "argv", ["codex-app-server.py"]),
              patch.object(sys, "stdin", io.StringIO(json.dumps(request))),
              patch.object(sys, "stdout", io.StringIO()) as output,
              patch.object(adapter, "connect", return_value=contextlib.nullcontext(self.client))):
            adapter.main()
        return json.loads(output.getvalue())

    def thread(self, chat, status="idle", reviewer="auto_review", policy="on-request"):
        return {"thread": {"id": chat, "status": {"type": status}},
                "approvalsReviewer": reviewer, "approvalPolicy": policy}

    def assert_reviewer_requests(self, methods, reviewer):
        for recorded in self.client.call.call_args_list:
            method, params = recorded.args
            if method in methods:
                self.assertEqual(params.get("approvalsReviewer"), reviewer)
                if reviewer is None:
                    self.assertNotIn("approvalsReviewer", params)
                for field in ("approvalPolicy", "sandbox", "sandboxPolicy", "permissions", "runtimeWorkspaceRoots"):
                    self.assertNotIn(field, params)

    def test_two_chats_retain_reviewer_and_bindings_after_restart(self):
        # Start from a journal written by the previous adapter.
        with contextlib.closing(sqlite3.connect(self.state / "adapter.sqlite3")) as db:
            db.execute("CREATE TABLE operations (id TEXT PRIMARY KEY, chat TEXT)")
        self.assertEqual(self.request("hello", reviewer="auto_review")["status"], "ready")
        for task in ("one", "two"):
            chat = f"chat-{task}"
            self.client.call.side_effect = [self.thread(chat), self.thread(chat), {}]
            self.assertEqual(self.request("open-chat", task)["chat_id"], chat)
            self.assertEqual(self.request("wake-chat", task, chat)["status"], "ready")

        for task in ("one", "two"):
            chat = f"chat-{task}"
            self.client.call.side_effect = [self.thread(chat), self.thread(chat, "notLoaded"),
                                            self.thread(chat), {}]
            self.assertEqual(self.request("find-chat", task)["chat_id"], chat)
            self.assertEqual(self.request("wake-chat", task, chat, run_id=f"run-{task}")["status"], "ready")

        methods = [recorded.args[0] for recorded in self.client.call.call_args_list]
        self.assertEqual(methods.count("thread/start"), 2)
        self.assertEqual(methods.count("thread/resume"), 2)
        self.assertEqual(methods.count("turn/start"), 4)
        self.assert_reviewer_requests({"thread/start", "thread/resume", "turn/start"}, "auto_review")

    def test_manual_and_inherited_reviewer_use_separate_epic_choices(self):
        for authority, epic, reviewer in [("first", "epic-1", "user"),
                                           ("second", "epic-1", None),
                                           ("first", "epic-2", None)]:
            with self.subTest(authority=authority, epic=epic):
                self.client.call.reset_mock()
                chat = f"chat-{authority}-{epic}"
                self.client.call.side_effect = [self.thread(chat, reviewer="user"), self.thread(chat), {}]
                scope = {"authority": authority, "epic": epic}
                self.assertEqual(self.request("open-chat", reviewer=reviewer, **scope)["chat_id"], chat)
                self.assertEqual(self.request("wake-chat", chat=chat, **scope)["status"], "ready")
                methods = [recorded.args[0] for recorded in self.client.call.call_args_list]
                self.assertEqual(methods, ["thread/start", "thread/read", "turn/start"])
                self.assert_reviewer_requests({"thread/start", "turn/start"}, reviewer)

    def test_conflicting_explicit_reviewer_refuses_before_codex_request(self):
        self.assertEqual(self.request("hello", reviewer="auto_review")["status"], "ready")
        refused = self.request("hello", reviewer="user")
        self.assertEqual(refused["status"], "unsupported")
        self.assertIn("auto_review", refused["reason"])
        self.assertIn("user", refused["reason"])
        self.client.call.assert_not_called()

    def test_refuses_unapplied_reviewer_and_keeps_chat_for_reconciliation(self):
        self.client.call.side_effect = [self.thread("chat", reviewer="user")]
        refused = self.request("open-chat", reviewer="auto_review")
        self.assertEqual(refused["status"], "unsupported")
        self.assertIn("auto_review", refused["reason"])
        self.assertIn("user", refused["reason"])
        self.assertEqual([rpc.args[0] for rpc in self.client.call.call_args_list], ["thread/start"])

        self.client.call.side_effect = [self.thread("chat")]
        self.assertEqual(self.request("find-chat")["chat_id"], "chat")
        self.client.call.assert_called_with("thread/resume", {
            "threadId": "chat", "excludeTurns": True, "approvalsReviewer": "auto_review",
        })

    def test_refuses_noninteractive_policy_without_changing_it(self):
        self.client.call.side_effect = [self.thread("chat", policy="never")]
        refused = self.request("open-chat", reviewer="auto_review")
        self.assertEqual(refused["status"], "unsupported")
        self.assertIn("never", refused["reason"])
        self.assert_reviewer_requests({"thread/start"}, "auto_review")

    def test_managed_rejection_at_turn_start_is_reported_and_can_retry(self):
        self.client.call.side_effect = [
            self.thread("chat"),
            adapter.CodexRPCError("turn/start", -32600,
                                  "invalid thread settings override: reviewer disallowed by managed policy"),
            self.thread("chat"), {},
        ]
        refused = self.request("wake-chat", chat="chat", reviewer="auto_review")
        self.assertEqual(refused["status"], "unsupported")
        self.assertIn("reviewer disallowed by managed policy", refused["reason"])
        self.assertEqual(self.request("wake-chat", chat="chat")["status"], "ready")
        methods = [rpc.args[0] for rpc in self.client.call.call_args_list]
        self.assertEqual(methods, ["thread/read", "turn/start", "thread/read", "turn/start"])


if __name__ == "__main__":
    unittest.main()
