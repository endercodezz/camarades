"""CI only. Exercise a logical restore without touching the source volumes."""
import base64
import hashlib
import hmac
import http.server
import json
import os
from pathlib import Path
import secrets
import ssl
import subprocess
import threading
import time
import urllib.request

if os.environ.get("GITHUB_ACTIONS") != "true" or os.environ.get("COMPOSE_PROJECT_NAME") != "camarades-ci":
    raise SystemExit("requires an isolated CI runner")

work = Path(".tmp/restore")
work.mkdir(parents=True, exist_ok=False)
source = ["docker", "compose"]
target = source + ["-p", "restore-" + secrets.token_hex(8), "-f", "compose.yaml",
                   "-f", str(work / "override.yaml")]


def run(*args, data=None):
    return subprocess.check_output(args, input=data, timeout=160)


def post(port, path, body, token=""):
    req = urllib.request.Request(f"http://127.0.0.1:{port}/{path}",
                                 json.dumps(body).encode(), {"Content-Type": "application/json"})
    if token:
        req.add_header("Authorization", "Bearer " + token)
    with urllib.request.urlopen(req, timeout=10) as response:
        return json.load(response)


class Provider(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        if (self.path != "/v1/responses" or self.headers.get("Authorization") != "Bearer fixture"
                or json.loads(self.rfile.read(int(self.headers["Content-Length"]))).get("store") is not False):
            self.send_error(400)
            return
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'{"ok": true}')


def code(step):
    digest = hmac.new(base64.b32decode(secret), step.to_bytes(8, "big"), hashlib.sha1).digest()
    pos = digest[-1] & 15
    return f"{(int.from_bytes(digest[pos:pos+4], 'big') & 0x7fffffff) % 1000000:06d}"


password = run(*source, "exec", "-T", "gateway", "camarades", "init-admin", "operator").decode().strip()
login = dict(name="operator", password=password)
token = post(8080, "auth/login", login)["token"]
provider = post(8080, "admin/providers", dict(name="fixture", protocol="openai",
                base="https://fixture.local:9443/v1", secret="fixture"), token)
post(8080, "admin/models", dict(name="check", provider=provider["id"]), token)
key = post(8080, "admin/keys", dict(name="member", account=1, daily=10), token)["key"]
secret = post(8080, "auth/totp/setup", {}, token)["secret"]
post(8080, "auth/totp/enable", dict(password=password, code=code(int(time.time()/30)-1)), token)
run("sh", "ops/backup.sh", str(work))
archive = run(*source, "run", "--rm", "-T", "--no-deps", "init", "tar", "-C", "/appkeys", "-cf", "-", ".")

cert, private = work / "cert.pem", work / "key.pem"
run("openssl", "req", "-x509", "-nodes", "-newkey", "rsa:2048", "-days", "1",
    "-subj", "/CN=fixture.local", "-addext", "subjectAltName=DNS:fixture.local",
    "-keyout", private, "-out", cert)
server = http.server.HTTPServer(("", 9443), Provider)
tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
tls.load_cert_chain(cert, private)
server.socket = tls.wrap_socket(server.socket, server_side=True)
threading.Thread(target=server.serve_forever, daemon=True).start()
(work / "override.yaml").write_text("""
services:
  gateway:
    pull_policy: never
    extra_hosts: ["fixture.local:host-gateway"]
    environment:
      SSL_CERT_FILE: /fixture.pem
      ADMIN_TOKEN_ENABLED: "false"
    volumes:
      - ./.tmp/restore/cert.pem:/fixture.pem:ro
""")
os.environ["PORT"] = "18080"
try:
    run(*target, "run", "--rm", "-T", "--no-deps", "init", "tar", "-C", "/appkeys", "-xf", "-", data=archive)
    run(*target, "up", "-d", "--wait", "db")
    run(*target, "exec", "-T", "db", "pg_restore", "-U", "postgres", "-d", "camarades",
        "--exit-on-error", "--no-owner", "--role=camarades", data=next(work.glob("*.dump")).read_bytes())
    run(*target, "up", "-d", "--no-build", "--wait", "gateway")
    run(*target, "exec", "-T", "gateway", "camarades", "doctor")
    result = post(18080, "auth/login", dict(login, code=code(int(time.time()/30))))
    if not result["twoFactor"] or not result["token"]:
        raise RuntimeError("2FA restore failed")
    if not post(18080, "v1/responses", dict(model="check", input="test", store=True), key)["ok"]:
        raise RuntimeError("provider restore failed")
finally:
    run(*target, "down", "--volumes")
    server.shutdown()
