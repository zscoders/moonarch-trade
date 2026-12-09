"""Export a native AR-S2 model or activate a checksummed release for PAPER."""
import argparse
import json
import os
import subprocess
import sys

import psycopg
from psycopg.types.json import Jsonb

from run import ROOT, digest, encode


def inference_version():
    return {
        "shield": subprocess.check_output(["research-export", "-rule-version"], text=True).strip(),
        "scorer": digest(b"".join((ROOT / name).read_bytes()
                                  for name in ("models.py", "replay.py", "requirements.txt"))),
    }


def export_checkpoint(db, run_id):
    row = db.execute("SELECT report->'manifest',artifact FROM research_runs WHERE id=%s", (run_id,)).fetchone()
    if not row:
        raise ValueError("Unknown training run")
    manifest, artifact = row
    return dict(runId=run_id, manifest=manifest, artifact=artifact, inference=inference_version())


def activate(db, bundle, expected_digest):
    if digest(encode(bundle)) != expected_digest:
        raise ValueError("Checkpoint transfer checksum mismatch")
    run_id, manifest, artifact = bundle["runId"], bundle["manifest"], bundle["artifact"]
    if (manifest.get("policy") != "AR-S2/micro-candidate-1" or digest(encode(manifest)) != run_id
            or not artifact or artifact.get("features") != manifest["features"]):
        raise ValueError("Invalid AR-S2 checkpoint")
    if bundle["inference"] != inference_version():
        raise ValueError("Checkpoint requires matching AR-Shield and inference code")
    artifact_sha = digest(encode(artifact))
    # Serialize promotions. Retrying the active release preserves its original boundary.
    db.execute("LOCK TABLE paper_model_activations IN EXCLUSIVE MODE")
    db.execute("""INSERT INTO paper_model_checkpoints(run_id,artifact_sha256,manifest,artifact)
                  VALUES (%s,%s,%s,%s) ON CONFLICT DO NOTHING""",
               (run_id, artifact_sha, Jsonb(manifest), Jsonb(artifact)))
    stored, = db.execute("SELECT artifact_sha256 FROM paper_model_checkpoints WHERE run_id=%s",
                         (run_id,)).fetchone()
    if stored != artifact_sha:
        raise ValueError("Different model weights already registered for this run")
    latest = db.execute("""SELECT run_id,activated_at FROM paper_model_activations
                           ORDER BY activated_at DESC LIMIT 1""").fetchone()
    if latest and latest[0] == run_id:
        return latest[1]
    activated_at, = db.execute("""INSERT INTO paper_model_activations(run_id) VALUES (%s)
                                  RETURNING activated_at""", (run_id,)).fetchone()
    return activated_at


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("export").add_argument("run_id")
    commands.add_parser("activate").add_argument("sha256", help="SHA-256 of the canonical export on stdin")
    args = parser.parse_args()
    with psycopg.connect(os.environ["DATABASE_URL"]) as db:
        if args.command == "export":
            sys.stdout.buffer.write(encode(export_checkpoint(db, args.run_id)))
        else:
            bundle = json.load(sys.stdin)
            at = activate(db, bundle, args.sha256)
    if args.command == "activate":
        print(json.dumps({"paperRun": bundle["runId"], "activatedAt": at.isoformat()}))


if __name__ == "__main__":
    main()
