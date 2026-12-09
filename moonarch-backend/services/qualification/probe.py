"""Read-only Paper/Shadow qualification probe. All timestamps are UTC epoch seconds."""
import argparse
import concurrent.futures
import http.client
import json
import math
import os
import sqlite3
import time
from datetime import datetime
from urllib.parse import urlsplit
from pathlib import Path
from uuid import UUID


def require(condition, message):
    if not condition:
        raise ValueError(message)


class API:
    def __init__(self, base):
        url = urlsplit(base)
        require(url.scheme in ("http", "https") and url.hostname and not url.username
                and not url.password and url.path in ("", "/"), "invalid API origin")
        self.host = url.hostname
        self.port = url.port
        self.connect = http.client.HTTPSConnection if url.scheme == "https" else http.client.HTTPConnection

    def read(self, path):
        conn = self.connect(self.host, self.port, timeout=3)
        try:
            conn.request("GET", path, headers={"X-Moonarch-Probe": os.getenv("MOONARCH_PROBE_TOKEN", "")})
            response = conn.getresponse()
            require(response.status == 200, f"{path.split('?')[0]} HTTP {response.status}")
            body = response.read(1024 * 1024)
            require(len(body) < 1024 * 1024, "response exceeds limit")
            return json.loads(body)
        finally:
            conn.close()

    def session(self, mode):
        value = self.read("/v1/auto-trade/session?mode=" + mode)
        require(value["mode"] == mode and value["signingAllowed"] is False, mode + " mode boundary")
        return str(UUID(value["sessionId"]))

    def desk(self, mode, sid):
        desk = self.read("/v1/portfolio/summary?sessionId=" + sid)
        require(desk["sessionId"] == sid and desk["mode"] == mode, mode + " portfolio identity")
        return desk


def sample(api):
    row = {}
    try:
        require(api.read("/readyz")["status"] == "ready", "unready")
        health = api.read("/v1/engine/health")
        row.update({k: health[k] for k in ("startedAt", "heapBytes", "goroutines", "dbWaitCount",
                                           "marketWorker", "feedStatus")})
        paper, shadow = (api.session(mode) for mode in ("PAPER", "SHADOW"))
        require(paper != shadow and health["signingAllowed"] is False, "session boundary")
        p = api.desk("PAPER", paper)
        s = api.desk("SHADOW", shadow)
        row.update(paper=paper, shadow=shadow, paperState=p["state"], paperSequence=p["sequence"],
                   equity=p["equity"], active=p["Active"], closed=p["Closed"], fault=p["fault"],
                   shadowState=s["state"], heartbeat=p["heartbeat"], auditAt=p["auditAt"])
        for name in ("heartbeat", "auditAt"):
            stamp = datetime.fromisoformat(p[name].replace("Z", "+00:00")).timestamp()
            require(-2 <= time.time() - stamp <= 12, "stale " + name)
        require(s["cash"] is not None and s["sessionId"] == shadow and not s["fault"], "Shadow simulation unavailable")
        require(p["state"] == "RUNNING" and not p["fault"], "Paper paused or faulted")
        require(health["marketWorker"] == "POLLING" and health["feedStatus"] == "CURRENT", "market feed degraded")
        row["ok"] = True
    except (OSError, http.client.HTTPException, ValueError, KeyError, TypeError, AttributeError) as error:
        row.update(ok=False, error=str(error)[:180])
    return row


def soak(api, path, target):
    # One bounded window per volume. Restarts resume it and preserve failed samples.
    db = sqlite3.connect(path)
    with db:
        db.execute("CREATE TABLE IF NOT EXISTS run (id INTEGER PRIMARY KEY CHECK(id=1), start REAL, target TEXT)")
        db.execute("CREATE TABLE IF NOT EXISTS samples (at REAL PRIMARY KEY, body TEXT)")
        db.execute("INSERT OR IGNORE INTO run VALUES (1, ?, ?)", (time.time(), target))
    start, original = db.execute("SELECT start,target FROM run").fetchone()
    require(original == target, "target changed; use a fresh volume")
    end = start + 168 * 3600
    last = db.execute("SELECT at,body FROM samples ORDER BY at DESC LIMIT 1").fetchone()
    if last and last[0] >= end:
        return
    while True:
        if last:
            time.sleep(max(0, min(last[0] + 60, end) - time.time()))
        at = time.time()
        row = sample(api)
        previous = json.loads(last[1]) if last else {}
        row["gapSeconds"] = round(at - (last[0] if last else start), 3)
        row["identityChanged"] = any(previous.get(k) and row.get(k) and previous[k] != row[k]
                                     for k in ("startedAt", "paper", "shadow"))
        payload = json.dumps(row)
        with db:
            db.execute("INSERT INTO samples VALUES (?, ?)", (at, payload))
        print(json.dumps({"at": at, **row}), flush=True)
        if at >= end:
            break
        last = at, payload


def report(path):
    with sqlite3.connect(Path(path).resolve().as_uri() + "?mode=ro", uri=True) as db:
        start, target = db.execute("SELECT start,target FROM run").fetchone()
        rows = db.execute("SELECT at,body FROM samples ORDER BY at")
        samples = failures = gaps = changes = 0
        last = start
        max_gap = 0
        for last, body in rows:
            row = json.loads(body)
            samples += 1
            failures += not row["ok"]
            gaps += row["gapSeconds"] > 90 or row["gapSeconds"] < 0
            changes += bool(row["identityChanged"])
            max_gap = max(max_gap, row["gapSeconds"])
    complete = samples > 0 and last - start >= 168 * 3600
    print(json.dumps(dict(target=target, start=start, lastSample=last if samples else None,
                          sampledHours=round((last-start)/3600, 4), samples=samples,
                          failedSamples=failures, gaps=gaps, largestGapSeconds=max_gap,
                          identityChanges=changes, windowComplete=complete,
                          continuousHealthyWindow=complete and not (failures or gaps or changes))))



def load(api, seconds):
    modes = ("PAPER", "SHADOW")
    ids = {mode: api.session(mode) for mode in modes}
    require(len(set(ids.values())) == 2, "shared session")
    for rate in (20, 60):
        rows = {mode: [] for mode in modes}
        start = time.monotonic()
        def request(mode, due):
            t = time.monotonic()
            try:
                api.desk(mode, ids[mode])
                ok = True
            except (OSError, ValueError, KeyError, http.client.HTTPException):
                ok = False
            end = time.monotonic()
            return mode, ok, (end - t) * 1000, (end - due) * 1000
        pending = set()
        dropped = 0
        with concurrent.futures.ThreadPoolExecutor(max_workers=8) as pool:
            for i in range(seconds * rate):
                due = start + i / rate
                time.sleep(max(0, due - time.monotonic()))
                for job in [j for j in pending if j.done()]:
                    mode, *value = job.result()
                    rows[mode].append(value)
                    pending.remove(job)
                if len(pending) < 8:
                    pending.add(pool.submit(request, modes[i % 2], due))
                else:
                    dropped += 1
            for job in pending:
                mode, *value = job.result()
                rows[mode].append(value)
        elapsed = time.monotonic() - start
        report = {}
        for mode, values in rows.items():
            def percentiles(index):
                v = sorted(row[index] for row in values)
                return [round(v[math.ceil(p * len(v)) - 1], 2) for p in (.5, .95, .99)] if v else []
            report[mode] = dict(requests=len(values), errors=sum(not v[0] for v in values),
                                serviceMs=percentiles(1), scheduledMs=percentiles(2))
        print(json.dumps(dict(offeredPerSec=rate, durationSeconds=round(elapsed, 3),
                              dropped=dropped, modes=report)), flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("action", choices=("soak", "load", "report"))
    parser.add_argument("--api", default="http://api:8180")
    parser.add_argument("--db", default="/evidence/phase6.sqlite3")
    parser.add_argument("--seconds", type=int, choices=range(1, 121), default=30, metavar="1..120")
    opts = parser.parse_args()
    api = API(opts.api)
    if opts.action == "load":
        load(api, opts.seconds)
    elif opts.action == "report":
        report(opts.db)
    else:
        soak(api, opts.db, opts.api)
