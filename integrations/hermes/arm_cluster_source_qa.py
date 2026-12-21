"""Candidate source-only QA contract. Not installed into a live worker."""
from __future__ import annotations
import json
import os
import re
import stat
import time
import uuid

TASK_TYPE = "engineering.arm_cluster.source_qa"
ACTION = "arm_cluster.source_qa.run"
PROJECT = "arm-cluster"
GATE_DIR = "/run/hermes-arm-cluster-gate"
MAX_TTL = 900
REQUIRED_CHECKS = {"go_test", "go_vet", "arm64_build", "vue_build", "contract_test"}


class ApprovalError(RuntimeError):
    pass


def canonical_id(value):
    try:
        return isinstance(value, str) and str(uuid.UUID(value)) == value
    except (ValueError, TypeError, AttributeError):
        return False


def read_gate(task_id):
    """Read only a reviewed, independently issued, root-owned per-task gate."""
    if not canonical_id(task_id):
        raise ApprovalError("invalid task id")
    dfd = os.open(GATE_DIR, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        ds = os.fstat(dfd)
        if ds.st_uid != 0 or stat.S_IMODE(ds.st_mode) != 0o700:
            raise ApprovalError("invalid gate directory ownership or mode")
        fd = os.open(task_id + ".json", os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=dfd)
        try:
            fs = os.fstat(fd)
            if not stat.S_ISREG(fs.st_mode) or fs.st_uid != 0 or fs.st_nlink != 1 or stat.S_IMODE(fs.st_mode) != 0o600 or not 0 < fs.st_size <= 4096:
                raise ApprovalError("invalid gate file")
            data = os.read(fd, 4097)
            if len(data) > 4096:
                raise ApprovalError("oversized gate")
            return json.loads(data)
        finally:
            os.close(fd)
    finally:
        os.close(dfd)


def validate_task(task, gate, reviewed_sha, now):
    if not isinstance(reviewed_sha, str) or not re.fullmatch(r"[0-9a-f]{40}", reviewed_sha):
        raise ApprovalError("invalid reviewed source pin")
    if task.get("project") != PROJECT or task.get("task_type") != TASK_TYPE or not canonical_id(task.get("task_id")):
        raise ApprovalError("task identity mismatch")
    if task.get("approval_required") is not False or task.get("prohibited_actions") or task.get("allowed_actions") != [ACTION]:
        raise ApprovalError("task scope has not been approved")
    if not isinstance(gate, dict) or set(gate) != {"task_id", "project", "action", "commit", "issued_at", "expires_at"}:
        raise ApprovalError("invalid gate schema")
    for key, expected in (("task_id", task["task_id"]), ("project", PROJECT), ("action", ACTION), ("commit", reviewed_sha)):
        if gate[key] != expected:
            raise ApprovalError("gate binding mismatch")
    issued, expires = gate["issued_at"], gate["expires_at"]
    if type(issued) is not int or type(expires) is not int or not issued <= now < expires or not 0 < expires-issued <= MAX_TTL:
        raise ApprovalError("invalid approval time window")


def make_handler(reviewed_sha, approved_runner, *, gate_reader=read_gate, clock=time.time):
    """Bind an independently reviewed, fixed isolated QA adapter.

    The adapter receives no task data, commands, hosts, paths, or credentials.
    The adapter must itself pin source, run non-root without production access,
    enforce timeout and return a structured result. This module does not grant
    permissions or register itself with the worker.
    """
    def handle(task):
        if not canonical_id(task.get("task_id")):
            raise ApprovalError("invalid task id")
        validate_task(task, gate_reader(task["task_id"]), reviewed_sha, clock())
        result = approved_runner()
        if not isinstance(result, dict) or result.get("commit") != reviewed_sha or result.get("status") != "PASS":
            raise RuntimeError("reviewed source QA did not pass")
        checks = result.get("checks")
        if not isinstance(checks, dict) or set(checks) != REQUIRED_CHECKS or any(v != "PASS" for v in checks.values()):
            raise RuntimeError("incomplete QA evidence")
        # Only these reviewed fields can reach the task log.
        return {"status": "PASS", "commit": reviewed_sha, "checks": checks}, [
            {"action": ACTION, "commit": reviewed_sha, "scope": "isolated source QA"}
        ]
    return handle
