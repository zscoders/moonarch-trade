"""Train, replay a frozen run or score recent snapshots on the local CPU."""
import argparse
import hashlib
import json
import os
import subprocess
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
import psycopg
from psycopg.types.json import Jsonb
from experiment import evaluate
from models import PEER_WINDOW, predictions
from replay import FEATURES, MOMENTUM_CONTEXT, seconds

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
        through = min(r["id"] for r in rows) - 1
        _,history = export(["-screens",str(through),"-quotes",str(header["quoteThrough"])])
    manifest = dict(**header, datasetHash=digest(encode(rows)), codeHash=code_hash(),features=list(FEATURES),
                    trialMomentumContext=list(MOMENTUM_CONTEXT),
                    policy="AR-S2/micro-candidate-1",embargoSeconds=15,horizonSeconds=180)
    if args.entry_reference_trial:
        manifest["entryReferenceTrial"] = True
    if history:
        manifest["riskHistory"] = dict(first=min(r["id"] for r in history), through=through,
                                       screens=len(history), datasetHash=digest(encode(history)))
    run_id = digest(encode(manifest))
    if args.command != "verify" and db.execute("SELECT 1 FROM research_runs WHERE id=%s",(run_id,)).fetchone():
        print(json.dumps({"runId":run_id,"cached":True}), flush=True)
        return run_id
    report,model = evaluate(rows, history, entry_reference_trial=args.entry_reference_trial)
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


def score_run(db, run_id, artifact, rows, target_ids, *, checkpoint=False):
    table = "paper_checkpoint_predictions" if checkpoint else "research_predictions"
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
        db.execute(f"""INSERT INTO {table}(run_id,screen_id,prediction)
                    VALUES(%s,%s,%s || jsonb_build_object('recordedAt',clock_timestamp())) ON CONFLICT DO NOTHING""",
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

    pinned = db.execute("""SELECT c.run_id,c.artifact,p.screens FROM paper_model_checkpoints c
        JOIN (SELECT m.run_id,array_agg(m.screen_id) AS screens FROM paper_screen_checkpoint m
              WHERE m.screen_id=ANY(%s) AND NOT EXISTS (
                  SELECT 1 FROM paper_checkpoint_predictions done
                  WHERE done.run_id=m.run_id AND done.screen_id=m.screen_id)
              GROUP BY m.run_id) p USING(run_id)""", (targets,)).fetchall()
    for run_id, artifact, screens in pinned:
        score_run(db, run_id, artifact, rows, set(screens), checkpoint=True)


def infer(db):
    _, rows = export(["-inference-window", str(16 + PEER_WINDOW)])
    infer_rows(db, rows)


def train_once(args):
    with psycopg.connect(os.environ["DATABASE_URL"], autocommit=True) as db:
        return train(db, args)


def watch(args):
    # A fit exports thousands of screens. Keep inference on a separate
    # connection so a fresh entry never has to wait for that export or fit.
    next_fit = 0
    fitting = None
    last_scored = None
    with ThreadPoolExecutor(max_workers=1) as trainer:
        while True:
            try:
                with psycopg.connect(os.environ["DATABASE_URL"], autocommit=True) as db:
                    while True:
                        if fitting is not None and fitting.done():
                            try:
                                fitting.result()
                            except (psycopg.Error, subprocess.SubprocessError) as error:
                                print("Training retry:", type(error).__name__, flush=True)
                                next_fit = time.monotonic() + 30
                            else:
                                next_fit = time.monotonic() + 900
                            fitting = None
                        if fitting is None and time.monotonic() >= next_fit:
                            fitting = trainer.submit(train_once, args)
                        watermark = db.execute("""SELECT (SELECT max(id) FROM token_security_snapshots),
                            (SELECT id FROM research_runs ORDER BY screen_through DESC,quote_through DESC,
                             created_at DESC,id DESC LIMIT 1)""").fetchone()
                        if watermark != last_scored:
                            infer(db)
                            last_scored = watermark
                        time.sleep(2)
            except (psycopg.Error, subprocess.SubprocessError) as error:
                print("Research retry:", type(error).__name__, flush=True)
                time.sleep(2)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("command",choices=["train","infer","watch","verify"],default="train",nargs="?")
    parser.add_argument("--screens",type=int,default=-1)
    parser.add_argument("--quotes",type=int,default=-1)
    parser.add_argument("--entry-reference-trial", action="store_true",
                        help="fit the optional paper momentum trial against previously eligible mints")
    args = parser.parse_args()
    if args.command == "infer" and args.entry_reference_trial:
        parser.error("inference uses the trial setting stored in each fitted artifact")
    if args.command == "verify" and min(args.screens,args.quotes) < 0:
        parser.error("verify requires both frozen watermarks")
    if args.command == "watch":
        return watch(args)
    with psycopg.connect(os.environ["DATABASE_URL"], autocommit=True) as db:
        if args.command != "infer":
            train(db, args)
        if args.command != "verify":
            infer(db)


if __name__=="__main__":
    main()
