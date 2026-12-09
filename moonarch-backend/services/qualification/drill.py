"""Exercise a temporary, private Docker project. Never attaches to the trading database."""
import concurrent.futures
import hashlib
import json
import os
from pathlib import Path
import secrets
import subprocess
import time
from uuid import uuid4


def main():
    project = "moonarch-drill-" + uuid4().hex[:12]
    env = {**os.environ, "DRILL_CONTROL": secrets.token_hex(32), "DRILL_SESSION": secrets.token_urlsafe(32)}
    def compose(*args):
        return subprocess.check_output(
            ["docker", "compose", "-p", project, "-f", str(Path(__file__).with_name("drill.yaml")), *args],
            env=env, text=True).strip()

    try:
        compose("up", "-d", "--wait", "--wait-timeout", "60")
        # Authenticate the isolated fixture without contacting an external identity provider.
        digest = hashlib.sha256(env["DRILL_SESSION"].encode()).hexdigest()
        compose("exec", "-T", "db", "psql", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-c",
                "INSERT INTO google_accounts (google_subject,email) VALUES ('fixture','fixture@gmail.com');"
                "INSERT INTO local_google_operator (google_subject) VALUES ('fixture');"
                "INSERT INTO operator_sessions VALUES (decode('" + digest + "','hex'),"
                "'fixture','fixture@gmail.com',now()+interval '1 hour')")
        # The client shares only the private fixture network. No host port or public egress.
        probe = """import json, os, sys, time, urllib.request, urllib.error
start = time.monotonic()
req = urllib.request.Request("http://api:8180" + sys.argv[1],
    data=sys.argv[2].encode() if sys.argv[2] else None,
    headers={"content-type":"application/json","X-Moonarch-Control":os.environ["DRILL_CONTROL"],
             "Cookie":"moonarch_operator="+os.environ["DRILL_SESSION"]})
try:
    r = urllib.request.urlopen(req, timeout=6)
except urllib.error.HTTPError as e:
    r = e
with r:
    print(json.dumps([r.status, json.load(r), round((time.monotonic()-start)*1000,2)]))
"""
        def request(path, body=None):
            return json.loads(compose("exec", "-T", "client", "python", "-c", probe, path,
                                      json.dumps(body) if body else ""))
        def read(path):
            status, data, _ = request(path)
            if status != 200:
                raise RuntimeError(f"{path} returned {status}")
            return data

        def ids():
            return [read("/v1/auto-trade/session?mode="+mode)["sessionId"] for mode in ("PAPER","SHADOW")]
        original = ids()
        portfolio = "/v1/portfolio/summary?sessionId=" + original[0]
        before = read(portfolio)
        control = dict(sessionId=original[0], version=before["version"], action="resume", requestId=str(uuid4()))
        compose("pause", "db")
        try:
            with concurrent.futures.ThreadPoolExecutor(max_workers=2) as pool:
                ready = pool.submit(request, "/readyz")
                write = pool.submit(request, "/v1/auto-trade/command", control)
                ready_status, _, ready_ms = ready.result()
                write_status, _, write_ms = write.result()
        finally:
            compose("unpause", "db")
        if (ready_status,write_status) != (503,503):
            raise RuntimeError(f"database fault not visible: {ready_status}/{write_status}")

        old_boot = read("/v1/engine/health")["startedAt"]
        start = time.monotonic()
        compose("kill", "-s", "SIGKILL", "api")
        compose("up", "-d", "--no-deps", "--wait", "--wait-timeout", "60", "api")
        restart_ms = round((time.monotonic()-start)*1000, 2)
        after = read(portfolio)
        counts = compose("exec", "-T", "db", "psql", "-XAt", "-U", "postgres", "-c",
                         "select (select count(*) from paper_commands),(select count(*) from paper_ledger),"
                         "(select count(*) from local_execution),(select count(*) from local_execution_receipts)")
        if (original != ids() or old_boot == read("/v1/engine/health")["startedAt"] or counts != "0|0|0|0"
                or before["state"] != after["state"] or before["cash"] != after["cash"] or after["fault"]):
            raise RuntimeError("recovery invariant failed")
        print(json.dumps(dict(dbReadinessHTTP=ready_status,commandHTTP=write_status,
                              readinessMs=ready_ms,commandMs=write_ms,restartToReadyMs=restart_ms,
                              persistedSessions=len(original),unexpectedCommands=0,ledgerRows=0,localIntents=0,
                              localReceipts=0,paperState=after["state"])))
    finally:
        # This invocation created the randomly named project and its private volume.
        compose("down", "--volumes", "--timeout", "3")


if __name__ == "__main__":
    main()
