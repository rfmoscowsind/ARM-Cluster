#!/usr/bin/env python3
"""Local, explicitly authorized ARM64 enrollment. Never run on an existing agent."""
import argparse
import hashlib
import json
import os
import pathlib
import platform
import pwd
import grp
import re
import shutil
import ssl
import subprocess
import sys
import urllib.request

ID = re.compile(r"^[a-zA-Z0-9_-]{1,64}$")
HEX = re.compile(r"^[a-f0-9]{64}$")
CONFIG = pathlib.Path("/etc/madn-arm-agent")
AGENT = pathlib.Path("/usr/local/bin/madn-arm-agent")
UNIT = pathlib.Path("/etc/systemd/system/madn-arm-agent.service")


def run(*args):
    subprocess.run(args, check=True, timeout=60, stdin=subprocess.DEVNULL)


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


def write_new(path, data, mode, gid=0):
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, mode)
    with os.fdopen(fd, "wb") as f:
        os.fchown(f.fileno(), 0, gid)
        os.fchmod(f.fileno(), mode)
        f.write(data)
        f.flush()
        os.fsync(f.fileno())


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--bundle", required=True, type=pathlib.Path)
    p.add_argument("--enrollment", required=True, type=pathlib.Path)
    p.add_argument("--release-key-sha256", required=True)
    p.add_argument("--ca-sha256", required=True)
    args = p.parse_args()
    if os.geteuid() != 0 or platform.machine() != "aarch64":
        raise ValueError("run as authorized local root on ARM64")
    if any(x.exists() or x.is_symlink() for x in (CONFIG, AGENT, UNIT)):
        raise ValueError("existing agent found; use agent management instead")
    b = args.bundle
    if not HEX.fullmatch(args.release_key_sha256) or not HEX.fullmatch(args.ca_sha256):
        raise ValueError("verified fingerprints required")
    if hashlib.sha256((b / "release.pub").read_bytes()).hexdigest() != args.release_key_sha256:
        raise ValueError("release key fingerprint mismatch")
    if hashlib.sha256((b / "ca.crt").read_bytes()).hexdigest() != args.ca_sha256:
        raise ValueError("CA fingerprint mismatch")
    binary = (b / "agent").read_bytes()
    digest = (b / "sha256").read_text().strip()
    if not HEX.fullmatch(digest) or len(binary) > 16 * 1024 * 1024 or hashlib.sha256(binary).hexdigest() != digest or binary[:6] != b"\x7fELF\x02\x01" or binary[18:20] != b"\xb7\x00":
        raise ValueError("artifact digest or architecture mismatch")
    run("/usr/bin/openssl", "dgst", "-sha256", "-verify", str(b / "release.pub"), "-signature", str(b / "signature"), str(b / "sha256"))
    if args.enrollment.stat().st_mode & 0o077:
        raise ValueError("enrollment file must be private (0600)")
    enroll = json.loads(args.enrollment.read_text())
    if not ID.fullmatch(enroll["id"]) or not HEX.fullmatch(enroll["code"]):
        raise ValueError("invalid enrollment data")
    origin = enroll["origin"]
    from urllib.parse import urlsplit
    u = urlsplit(origin)
    if u.scheme != "https" or not u.hostname or u.path or u.query or u.fragment or u.username or u.password:
        raise ValueError("invalid hub origin")
    if shutil.disk_usage("/usr/local/bin").free < len(binary) * 2 + 16 * 1024 * 1024:
        raise ValueError("insufficient disk space")
    # Token is claimed only after local preflight. No proxies or redirects.
    ctx = ssl.create_default_context(cafile=str(b / "ca.crt"))
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect(), urllib.request.HTTPSHandler(context=ctx))
    req = urllib.request.Request(origin + "/api/v1/enroll", data=json.dumps({"id": enroll["id"], "code": enroll["code"]}).encode(), headers={"Content-Type": "application/json"}, method="POST")
    with opener.open(req, timeout=10) as response:
        result = json.loads(response.read(4096))
    if result["node"] != enroll["id"] or result["origin"] != origin or not HEX.fullmatch(result["token"]):
        raise ValueError("invalid enrollment response")
    try:
        pwd.getpwnam("madn-agent")
    except KeyError:
        run("/usr/sbin/useradd", "--system", "--user-group", "--no-create-home", "--shell", "/usr/sbin/nologin", "madn-agent")
    gid = grp.getgrnam("madn-agent").gr_gid
    CONFIG.mkdir(mode=0o750)
    os.chown(CONFIG, 0, gid)
    write_new(CONFIG / "token", (result["token"] + "\n").encode(), 0o640, gid)
    write_new(CONFIG / "ca.crt", (b / "ca.crt").read_bytes(), 0o644)
    conf = {"node": enroll["id"], "url": origin, "token_file": str(CONFIG / "token"), "ca_file": str(CONFIG / "ca.crt")}
    write_new(CONFIG / "config.json", json.dumps(conf).encode(), 0o640, gid)
    write_new(AGENT, binary, 0o755)
    write_new(UNIT, (b / "madn-arm-agent.service").read_bytes(), 0o644)
    run("/usr/bin/systemctl", "daemon-reload")
    run("/usr/bin/systemctl", "enable", "--now", "madn-arm-agent.service")
    run("/usr/bin/systemctl", "is-active", "madn-arm-agent.service")
    print("Agent active. Confirm first telemetry in ARM Manager. Remove the consumed enrollment file securely.")


if __name__ == "__main__":
    try:
        main()
    except Exception:
        print("Enrollment or installation failed. Inspect local state; do not retry a consumed code.", file=sys.stderr)
        sys.exit(1)
