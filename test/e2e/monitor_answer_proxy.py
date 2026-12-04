"""Verify the documented Nginx routes against an isolated Full over HTTPS."""
import json
import re
import socket
import ssl
import subprocess
import time
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode, urlsplit
from urllib.request import Request, urlopen


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def proxy_origin():
    return f"https://127.0.0.1:{free_port()}"


def verify_proxy(root, target, local, public):
    nginx = "nginx"
    work = target / "proxy"
    work.mkdir()
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                    "-subj", "/CN=127.0.0.1", "-addext", "subjectAltName=IP:127.0.0.1",
                    "-keyout", "test.key", "-out", "test.cert"],
                   cwd=work, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True)
    handbook = (root / "examples/operations/observability.md").read_text()
    routes = re.search(r"```nginx\n(.*?)```", handbook, re.S)[1]
    loopback = urlsplit(local).netloc
    routes = routes.replace("127.0.0.1:7777", loopback)
    auth = free_port()
    config = work / "nginx.conf"
    config.write_text(f"""
pid {work}/nginx.pid;
error_log {work}/error.log;
events {{}}
http {{
    access_log off;
    client_body_temp_path {work}/body;
    proxy_temp_path {work}/proxy;
    fastcgi_temp_path {work}/fastcgi;
    uwsgi_temp_path {work}/uwsgi;
    scgi_temp_path {work}/scgi;
    server {{
        listen 127.0.0.1:{auth};
        location / {{
            if ($http_cookie = "fixture_owner=yes") {{ return 204; }}
            return 403;
        }}
    }}
    server {{
        listen {urlsplit(public).netloc} ssl;
        ssl_certificate {work}/test.cert;
        ssl_certificate_key {work}/test.key;
        {routes}
        location = /_owner_auth {{
            internal;
            proxy_pass_request_body off;
            proxy_set_header Content-Length "";
            proxy_pass http://127.0.0.1:{auth};
        }}
        location / {{
            auth_request /_owner_auth;
            proxy_set_header Host {loopback};
            proxy_pass {local};
        }}
    }}
}}
""")
    command = [nginx, "-p", str(work), "-c", str(config), "-g", "daemon off;"]
    subprocess.run([*command, "-t"], check=True, timeout=10)
    process = subprocess.Popen(command, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        return check_routes(target, process, local, public, work / "test.cert")
    finally:
        process.terminate()
        try:
            process.wait(timeout=10)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()


def check_routes(target, process, local, public, certificate):
    tls = ssl.create_default_context(cafile=certificate)

    def request(base, path, data=None, *, owner=True, headers=None, expect=200):
        supplied = {"Cookie": "fixture_owner=yes"} if owner else {}
        if data is not None:
            supplied.update({"Origin": base, "Content-Type": "application/json"})
            data = json.dumps(data).encode()
        supplied.update(headers or {})
        try:
            with urlopen(Request(base + path, data=data, headers=supplied), context=tls, timeout=5) as response:
                status, body = response.status, response.read()
        except HTTPError as refused:
            status, body = refused.code, refused.read()
        assert status == expect, (path, status, expect)
        return json.loads(body) if expect in (200, 202) else body

    deadline = time.monotonic() + 10
    while True:
        try:
            assert request(public, "/api/health")["version"] == request(local, "/api/health")["version"]
            break
        except (URLError, OSError):
            if process.poll() is not None or time.monotonic() >= deadline:
                raise
            time.sleep(0.1)

    fixture = json.loads((target / "authorities/answer-fixtures.json").read_text())
    run = fixture["continuation"]
    rows = request(public, "/api/runs?" + urlencode({"q": run}))["runs"]
    source = next(row["source"] for row in rows if row["run_id"] == run)
    read_path = "/api/run?" + urlencode({"source": source, "id": run})
    token_path, post_path = "/api/decision-answer-token", "/api/decision-answer"
    before = request(public, read_path)
    token = request(public, token_path)["token"]
    question = before["run"]["pending_decision"]
    answer = {
        "schema_version": "decision-answer/1", "run_id": run, "decision_id": question["decision_id"],
        "definition_digest": question["definition_digest"], "request_digest": before["pending_request_digest"],
        "expected_run_version": before["run_version"], "value": True,
    }
    body = {"source": source, "authority": before["run"]["authority_id"], "answer": answer}
    valid = {"X-PriFly-Answer": token}

    def unchanged():
        current = request(public, read_path)
        assert current["run"]["decision_ledger"] == before["run"]["decision_ledger"]
        assert current.get("answer_queued") == before.get("answer_queued")

    assert token.encode() not in request(public, token_path, owner=False, expect=403)
    request(public, post_path, {}, headers=valid, expect=400)
    request(public, post_path, {}, headers=valid, owner=False, expect=403)
    request(public, post_path, body, headers=valid, owner=False, expect=403)
    unchanged()
    request(public, token_path, headers={"Origin": "https://wrong.example"}, expect=403)
    request(public, token_path, {}, expect=405)
    request(public, post_path, expect=405)
    for headers in ({}, {"X-PriFly-Answer": "another-token"}, {**valid, "Origin": "https://wrong.example"}):
        request(public, post_path, body, headers=headers, expect=403)
        unchanged()
    for override in ({"source": "unknown"}, {"authority": "authority:wrong"},
                     {"answer": {**answer, "request_digest": "sha256:" + "0" * 64}},
                     {"answer": {**answer, "expected_run_version": before["run_version"] - 1}}):
        request(public, post_path, {**body, **override}, headers=valid, expect=409)
        unchanged()
    request(public, "/api/maintenance-token", expect=403)
    maintenance = request(local, "/api/maintenance-token")["token"]
    preview = {"source": source, "run": "", "action": "preview", "digest": ""}
    maintenance_headers = {"X-PriFly-Maintenance": maintenance, "Origin": local}
    request(local, "/api/maintenance", preview, headers=maintenance_headers)
    request(public, "/api/maintenance", preview, headers=maintenance_headers, expect=403)
    unchanged()
    assert request(public, post_path, body, headers=valid) == {"queued": False}
    after = request(public, read_path)
    assert after["run"]["decision_ledger"][:-1] == before["run"]["decision_ledger"][:-1]
    assert after["run"]["decision_ledger"][-1]["status"] == "answered"
    assert after["run"]["decision_ledger"][-1]["value"] is True
    return "Local HTTPS with the documented Nginx routes and a fixture owner check passed."
