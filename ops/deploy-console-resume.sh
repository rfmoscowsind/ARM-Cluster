#!/usr/bin/env bash
set -Eeuo pipefail
umask 077

# Run inside CT167 as root. This script deploys only the reviewed hub binary
# and static frontend. It does not change the DB, config, agents, STBs or SSH keys.

HOST="madn-arm-manager-lab"
COMMIT="d0e7aaac366b001d13ad97029e9792e23cf0b9fb"
CANDIDATE_BIN="/opt/madn-arm-manager-detach-candidate"
CANDIDATE_WEB="/opt/arm-cluster-proxmox-ui-qa/web/dist"
LIVE_BIN="/usr/local/bin/madn-arm-manager"
LIVE_WEB="/opt/arm-cluster-final/web/dist"
CONFIG="/etc/madn-arm-manager/config.json"
DB="/var/lib/madn-arm-manager/arm.db"
CA="/etc/madn-arm-manager/ca.crt"
ORIGIN="https://192.168.16.176:8443"
ADMIN_PASSWORD_FILE="/root/madn-arm-lab-credentials/admin_password"

OLD_BIN_SHA="a58f5a31c4ee6c613fbb959679223beb5028bb2e407e2c52b3a78996858d1d3d"
OLD_INDEX_SHA="2a418e216e1f047dd817fc373f0e7b45852a7f469ee056a840a19b8b8adc3491"
NEW_BIN_SHA="dde345bba7b1e464f56fcae595e428b516641a3ad7c2a72a1a366244d552ce3f"
NEW_INDEX_SHA="b72f7247950a503ab231f714d9a35631789b73bee667a5bb2bb8890aa9e041d2"
NEW_JS_SHA="b98ab52683f3fc873ce36083793fc6fd16907b2ebd4b78a7eafa38ca743f58ce"
CSS_SHA="9977ec78c907455ac05ad801974e6f5144cf7d87c0f064e39947e2ef3fb0b239"
NEW_JS="index-C7fepxOI.js"
CSS_FILE="index-BU3XBMDl.css"

sha256() { sha256sum "$1" | awk '{print $1}'; }
fetch() { curl --fail --silent --show-error --max-time 8 --cacert "$CA" "$ORIGIN/$1"; }
die() { echo "DEPLOY_ERROR=$1" >&2; exit 1; }

[ "$(id -u)" = "0" ] || die "must run as root"
[ "$(hostname)" = "$HOST" ] || die "wrong target CT"
[ -f "$ADMIN_PASSWORD_FILE" ] || die "root-only admin password file missing"
[ "$(stat -c %a "$ADMIN_PASSWORD_FILE")" = "600" ] || die "admin password file must be mode 0600"
[ "$(sha256 "$CANDIDATE_BIN")" = "$NEW_BIN_SHA" ] || die "candidate binary SHA mismatch"
[ "$(sha256 "$CANDIDATE_WEB/index.html")" = "$NEW_INDEX_SHA" ] || die "candidate index SHA mismatch"
[ "$(sha256 "$CANDIDATE_WEB/assets/$NEW_JS")" = "$NEW_JS_SHA" ] || die "candidate JS SHA mismatch"
[ "$(sha256 "$CANDIDATE_WEB/assets/$CSS_FILE")" = "$CSS_SHA" ] || die "candidate CSS SHA mismatch"
[ "$(sha256 "$LIVE_BIN")" = "$OLD_BIN_SHA" ] || die "live binary baseline changed"
[ "$(sha256 "$LIVE_WEB/index.html")" = "$OLD_INDEX_SHA" ] || die "live frontend baseline changed"
[ "$(sha256 "$LIVE_WEB/assets/$CSS_FILE")" = "$CSS_SHA" ] || die "live CSS baseline changed"
[ "$(python3 -c 'import json; print(json.load(open("/etc/madn-arm-manager/config.json"))["web"])')" = "$LIVE_WEB" ] || die "web root mismatch"

systemctl is-active --quiet madn-arm-manager.service || die "hub inactive"
OLD_PID="$(systemctl show -p MainPID --value madn-arm-manager.service)"
OLD_RESTARTS="$(systemctl show -p NRestarts --value madn-arm-manager.service)"
fetch healthz >/dev/null

BACKUP="$(mktemp -d /root/arm-console-resume-backup-20261221-XXXXXX)"
chmod 0700 "$BACKUP"
cp -a "$LIVE_BIN" "$BACKUP/madn-arm-manager"
cp -a "$CONFIG" "$BACKUP/config.json"
cp -a "$LIVE_WEB" "$BACKUP/dist"
printf '%s\n' "$COMMIT" > "$BACKUP/commit"

CHANGED=0
COMPLETE=0
rollback() {
  rc=$?
  trap - EXIT
  if [ "$CHANGED" = 1 ] && [ "$COMPLETE" != 1 ]; then
    install -o root -g root -m 0755 "$BACKUP/madn-arm-manager" "$LIVE_BIN.rollback"
    mv -f "$LIVE_BIN.rollback" "$LIVE_BIN"
    install -m 0644 "$BACKUP/dist/index.html" "$LIVE_WEB/.index-rollback"
    mv -f "$LIVE_WEB/.index-rollback" "$LIVE_WEB/index.html"
    rm -f "$LIVE_WEB/assets/$NEW_JS"
    systemctl restart madn-arm-manager.service || true
    for i in $(seq 1 30); do fetch healthz >/dev/null 2>&1 && break || sleep 0.5; done
    if fetch healthz >/dev/null 2>&1; then
      echo "ROLLBACK=PASS backup=$BACKUP"
    else
      echo "ROLLBACK=VERIFY_FAILED backup=$BACKUP" >&2
    fi
  fi
  exit "$rc"
}
trap rollback EXIT

CHANGED=1
install -m 0644 "$CANDIDATE_WEB/assets/$NEW_JS" "$LIVE_WEB/assets/$NEW_JS"
install -m 0644 "$CANDIDATE_WEB/index.html" "$LIVE_WEB/.index-console-resume"
mv -f "$LIVE_WEB/.index-console-resume" "$LIVE_WEB/index.html"
install -o root -g root -m 0755 "$CANDIDATE_BIN" "$LIVE_BIN.new"
mv -f "$LIVE_BIN.new" "$LIVE_BIN"

systemctl restart madn-arm-manager.service
systemctl is-active --quiet madn-arm-manager.service || die "hub failed to start"
NEW_PID="$(systemctl show -p MainPID --value madn-arm-manager.service)"
[ "$NEW_PID" -gt 1 ] && [ "$NEW_PID" != "$OLD_PID" ] || die "hub PID did not change"
for i in $(seq 1 30); do fetch healthz >/dev/null 2>&1 && break || sleep 0.5; done
fetch healthz >/dev/null || die "healthz failed after restart"
[ "$(sha256 "$LIVE_BIN")" = "$NEW_BIN_SHA" ] || die "installed binary hash mismatch"
[ "$(fetch "" | sha256sum | awk '{print $1}')" = "$NEW_INDEX_SHA" ] || die "served index hash mismatch"
[ "$(fetch "assets/$NEW_JS" | sha256sum | awk '{print $1}')" = "$NEW_JS_SHA" ] || die "served JS hash mismatch"
[ "$(fetch "assets/$CSS_FILE" | sha256sum | awk '{print $1}')" = "$CSS_SHA" ] || die "served CSS hash mismatch"

python3 - "$CONFIG" "$ADMIN_PASSWORD_FILE" "$ORIGIN" "$CA" <<'PY'
import http.cookiejar, json, ssl, sys, urllib.request
config_path, password_path, origin, ca = sys.argv[1:]
password = open(password_path).read().strip()
ctx = ssl.create_default_context(cafile=ca)
jar = http.cookiejar.CookieJar()
opener = urllib.request.build_opener(urllib.request.HTTPSHandler(context=ctx), urllib.request.HTTPCookieProcessor(jar))
def request(path, body=None):
    headers = {"Origin": origin, "Accept": "application/json"}
    data = None
    if body is not None:
        headers["Content-Type"] = "application/json"
        data = json.dumps(body).encode()
    req = urllib.request.Request(origin + path, data=data, headers=headers)
    return opener.open(req, timeout=10)
login = json.loads(request("/api/v1/login", {"username": "admin", "password": password}).read())
assert login.get("role") == "admin", "admin login failed"
nodes = json.loads(request("/api/v1/nodes").read())
assert len(nodes) == 4, "expected four nodes"
node = next((item for item in nodes if item.get("console")), None)
assert node, "no SSH-enabled node"
created = json.loads(request("/api/v1/nodes/" + node["id"] + "/console", {"password": password}).read())
assert created.get("session_id") and created.get("ticket"), "live SSH PTY was not created"
attached = json.loads(request("/api/v1/console/" + created["session_id"] + "/attach", {}).read())
assert attached.get("ticket"), "reattach ticket was not issued"
ended = json.loads(request("/api/v1/console/" + created["session_id"] + "/end", {}).read())
assert ended.get("ok") is True, "explicit console end failed"
request("/api/v1/logout", {})
print(json.dumps({"admin_login":"PASS","nodes":len(nodes),"live_ssh_session":"PASS","reattach_ticket":"PASS","explicit_end":"PASS","logout":"PASS"}, separators=(",", ":")))

PY

FRESH=0
for i in $(seq 1 45); do
  FRESH=$(sqlite3 -readonly "$DB" 'select count(*) from node_latest where (unixepoch()*1000-at) between 0 and 15000;')
  [ "$FRESH" = "4" ] && break
  sleep 1
done
[ "$FRESH" = "4" ] || die "only $FRESH telemetry nodes are fresh"
NEW_RESTARTS=$(systemctl show -p NRestarts --value madn-arm-manager.service)
printf 'DEPLOY_PASS commit=%s backup=%s old_pid=%s new_pid=%s restarts_before=%s restarts_after=%s fresh_nodes=%s\\n' "$COMMIT" "$BACKUP" "$OLD_PID" "$NEW_PID" "$OLD_RESTARTS" "$NEW_RESTARTS"
printf 'INDEX=%s\\nJS=%s\\nBINARY=%s\\n' "$(fetch \"\" | sha256sum | awk '{print $1}')" "$(fetch \"assets/$NEW_JS\" | sha256sum | awk '{print $1}')" "$(sha256 \"$LIVE_BIN\")"
COMPLETE=1
