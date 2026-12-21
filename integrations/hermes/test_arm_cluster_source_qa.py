import unittest
from unittest.mock import Mock
from arm_cluster_source_qa import ACTION, PROJECT, TASK_TYPE, REQUIRED_CHECKS, ApprovalError, make_handler, validate_task

SHA = "a" * 40
TASK = {"task_id":"12345678-1234-4234-8234-123456789abc","project":PROJECT,"task_type":TASK_TYPE,"approval_required":False,"allowed_actions":[ACTION],"prohibited_actions":[]}
GATE = {"task_id":TASK["task_id"],"project":PROJECT,"action":ACTION,"commit":SHA,"issued_at":100,"expires_at":200}


class ContractTests(unittest.TestCase):
    def test_accept_exact_scope(self):
        validate_task(TASK, GATE, SHA, 150)

    def test_wrong_scope_is_denied(self):
        for change in ({"approval_required":True},{"allowed_actions":[]},{"allowed_actions":[ACTION,"shell.raw"]},{"prohibited_actions":["anything"]},{"project":"other"},{"task_type":"shell.raw"},{"task_id":"../invalid"}):
            with self.subTest(change=change), self.assertRaises(ApprovalError):
                validate_task({**TASK, **change}, GATE, SHA, 150)

    def test_wrong_or_expired_gate_is_denied(self):
        for change in ({"commit":"b"*40},{"task_id":"other"},{"expires_at":150},{"expires_at":2000},{"issued_at":151},{"action":"shell.raw"}):
            with self.subTest(change=change), self.assertRaises(ApprovalError):
                validate_task(TASK, {**GATE, **change}, SHA, 150)

    def test_runner_receives_no_task_payload(self):
        runner = Mock(return_value={"status":"PASS","commit":SHA,"checks":{k:"PASS" for k in REQUIRED_CHECKS},"private":"not returned"})
        result, evidence = make_handler(SHA,runner,gate_reader=lambda _:GATE,clock=lambda:150)({**TASK,"objective":"arbitrary untrusted text"})
        runner.assert_called_once_with()
        self.assertNotIn("private",result)
        self.assertEqual(evidence[0]["commit"],SHA)

    def test_no_runner_on_denial(self):
        runner=Mock()
        handler=make_handler(SHA,runner,gate_reader=lambda _:{**GATE,"expires_at":120},clock=lambda:150)
        with self.assertRaises(ApprovalError):
            handler(TASK)
        runner.assert_not_called()

    def test_incomplete_evidence_fails(self):
        runner=Mock(return_value={"status":"PASS","commit":SHA,"checks":{"go_test":"PASS"}})
        with self.assertRaises(RuntimeError):
            make_handler(SHA,runner,gate_reader=lambda _:GATE,clock=lambda:150)(TASK)


if __name__ == "__main__":
    unittest.main()
