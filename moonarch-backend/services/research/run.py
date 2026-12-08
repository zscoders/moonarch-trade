"""Train, replay a frozen run or score recent snapshots on the local CPU."""
import argparse
import hashlib
import json
import os
import subprocess
import time
from pathlib import Path
import psycopg
from psycopg.types.json import Jsonb
from experiment import evaluate
from models import PEER_WINDOW, predictions
from replay import FEATURES, seconds

ROOT = Path(__file__).resolve().parent


def digest(data):
    return hashlib.sha256(data).hexdigest()


def encode(value):
    return json.dumps(value, sort_keys=True, separators=(",",":"), allow_nan=False).encode()


def export(args):
    result = subprocess.run(["research-export",*args], capture_output=True, check=True, timeout=125)
    header,*rows = (json.loads(s) for s in result.stdout.splitlines())
    return header,rows


def code_hash():
    return digest(b"".join((ROOT/name).read_bytes() for name in
                           ("replay.py","models.py","experiment.py","run.py","requirements.txt")))


def train(db, args):
    header,rows = export(["-screens",str(args.screens),"-quotes",str(args.quotes)])
    history = []
    if len(rows) == 4096 and min(r["id"] for r in rows) > 1:
        if args.command == "watch":
            infer(db)
        through = min(r["id"] for r in rows) - 1
        _,history = export(["-screens",str(through),"-quotes",str(header["quoteThrough"])])
    manifest = dict(**header, datasetHash=digest(encode(rows)), codeHash=code_hash(),features=list(FEATURES),
                    policy="AR-S2/micro-candidate-1",embargoSeconds=15,horizonSeconds=180)
    if history:
        manifest["riskHistory"] = dict(first=min(r["id"] for r in history), through=through,
                                       screens=len(history), datasetHash=digest(encode(history)))
    run_id = digest(encode(manifest))
    if args.command != "verify" and db.execute("SELECT 1 FROM research_runs WHERE id=%s",(run_id,)).fetchone():
        print(json.dumps({"runId":run_id,"cached":True}), flush=True)
        return run_id
    report,model = evaluate(rows, history)
    report.update(runId=run_id,manifest=manifest)
    if args.command == "verify":
        stored = db.execute("SELECT report,artifact FROM research_runs WHERE id=%s", (run_id,)).fetchone()
        if not stored or encode(stored[0]) != encode(report) or encode(stored[1]) != encode(model or {}):
            raise ValueError("Frozen replay did not match a stored run with this implementation")
        print(json.dumps({"runId":run_id,"reproduced":True}),flush=True)
        return run_id
    db.execute("""INSERT INTO research_runs(id,screen_through,quote_through,report,artifact)
               VALUES(%s,%s,%s,%s,%s) ON CONFLICT(id) DO NOTHING""",
               (run_id,header["screenThrough"],header["quoteThrough"],Jsonb(report),Jsonb(model or {})))
    print(json.dumps({"runId":run_id,"status":report["status"],"screens":len(rows),"labels":report["labels"],
                      "heads":report["heads"],"holdout":report["metrics"]}),flush=True)
    return run_id


def score_run(db, run_id, artifact, rows, target_ids):
    out = predictions(artifact,rows) if artifact else []
    for i,r in enumerate(rows):
        if r["id"] not in target_ids or seconds(r["at"]) < artifact.get("inferenceFrom", 0):
            continue
        if out:
            prediction = out[i]
        elif r.get("verified", False) and (r["shield"] == "PASS" or r.get("simulationEligible")):
            prediction = {"action": "WAIT", "reason": "NO_FITTED_MODEL"}
        else:
            prediction = {"action": "BLOCK", "reason": "AR_SHIELD_BLOCK"}
        db.execute("""INSERT INTO research_predictions(run_id,screen_id,prediction)
                    VALUES(%s,%s,%s) ON CONFLICT DO NOTHING""",
                   (run_id,r["id"],Jsonb(dict(**prediction,at=r["at"],symbol=r["symbol"],mint=r["mint"]))))


def infer_rows(db, rows):
    targets = [row["id"] for row in rows[-16:]]
    if not targets:
        return
    # Research displays the newest artifact. Paper needs the artifact that was
    # available when each screen was observed, including across a retrain.
    runs = db.execute("""WITH recent AS (SELECT unnest(%s::bigint[]) AS screen_id),
        latest AS (SELECT id FROM research_runs ORDER BY screen_through DESC,quote_through DESC,created_at DESC,id DESC LIMIT 1),
        targets AS (
          SELECT recent.screen_id,latest.id AS run_id FROM recent CROSS JOIN latest
          UNION
          SELECT m.screen_id,m.run_id FROM paper_screen_model m JOIN recent USING(screen_id)
        ), pending AS (
          SELECT run_id,array_agg(screen_id ORDER BY screen_id) AS screens FROM targets t
          WHERE NOT EXISTS (SELECT 1 FROM research_predictions p WHERE p.screen_id=t.screen_id AND p.run_id=t.run_id)
          GROUP BY run_id
        )
        SELECT r.id,r.artifact,p.screens FROM pending p JOIN research_runs r ON r.id=p.run_id""",
        (targets,)).fetchall()
    for run_id, artifact, screens in runs:
        score_run(db, run_id, artifact, rows, set(screens))


def infer(db):
    _, rows = export(["-inference-window", str(16 + PEER_WINDOW)])
    infer_rows(db, rows)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("command",choices=["train","infer","watch","verify"],default="train",nargs="?")
    parser.add_argument("--screens",type=int,default=-1)
    parser.add_argument("--quotes",type=int,default=-1)
    args = parser.parse_args()
    if args.command == "verify" and min(args.screens,args.quotes) < 0:
        parser.error("verify requires both frozen watermarks")
    next_fit = 0
    while True:
        try:
            with psycopg.connect(os.environ["DATABASE_URL"],autocommit=True) as db:
                if args.command!="infer" and time.monotonic()>=next_fit:
                    train(db,args)
                    next_fit = time.monotonic()+900
                if args.command != "verify":
                    infer(db)
        except (psycopg.Error,subprocess.SubprocessError) as error:
            if args.command!="watch":
                raise
            print("Research retry:",type(error).__name__,flush=True)
        if args.command!="watch":
            return
        time.sleep(30)


if __name__=="__main__":
    main()
