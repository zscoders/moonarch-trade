#!/usr/bin/env python3
"""Start once and observe a durable VPS release over bounded SSH requests."""
import argparse
import json
import os
import re
import shlex
import subprocess
import sys
import time


def remote(ssh, command, token=None):
    response = subprocess.run(ssh + [command], input=token, capture_output=True,
                              timeout=60, check=True)
    return json.loads(response.stdout)


def wait_for_release(ssh, upload, release, actor, token, deadline=2400, interval=10):
    job = f"moonarch-foundation/deploy-jobs/{release}/job.py"
    source = f"moonarch-foundation/{upload}/release-job.py"
    arguments = " ".join(shlex.quote(x) for x in ("start", upload, release, actor))
    launch = (f"if test -f {shlex.quote(job)}; then python3 {shlex.quote(job)} {arguments}; "
              f"else python3 {shlex.quote(source)} {arguments}; fi")
    until = time.monotonic() + deadline
    started = False
    for attempt in range(3):
        try:
            remote(ssh, launch, token)
            started = True
            break
        except (subprocess.SubprocessError, ValueError):
            print(f"Launch acknowledgement unavailable (attempt {attempt + 1}/3); checking the same release ID.", flush=True)
            time.sleep(interval)
    # Even after all launch acknowledgements fail, the service might be running.
    # Poll that identity; never create a second release to recover connectivity.
    if not started:
        print("Checking durable status after uncertain launch.", flush=True)
    offset, failures, previous = 0, 0, None
    while time.monotonic() < until:
        try:
            result = remote(ssh, f"python3 {shlex.quote(job)} status {shlex.quote(release)} {offset}")
            if result["release"] != release:
                raise ValueError("Unexpected release identity")
            state = result["state"]
            offset = result["offset"]
            failures = 0
        except (subprocess.SubprocessError, ValueError, KeyError):
            failures += 1
            print(f"SSH status unavailable ({failures}/6); activation may still be running on the VPS.", flush=True)
            if failures >= 6:
                break
            time.sleep(interval)
            continue
        for line in result.get("log", "").splitlines():
            print("remote | " + line, flush=True)
        if state != previous:
            print(f"Release {release}: {state}", flush=True)
            previous = state
        if state in {"succeeded", "failed", "timed_out"}:
            if offset < result["logBytes"]:
                continue
            if state == "succeeded" and result["activeRelease"] == release:
                return 0
            print("Release failed: " + result.get("reason", f"exit code {result.get('exitCode')}"), flush=True)
            return 1
        time.sleep(interval)
    print(f"Could not confirm completion. Inspect ~/{job} status {release} and its activation.log; do not launch a duplicate deployment.", flush=True)
    return 1


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("upload", "release", "actor", "server", "port", "hosts"):
        parser.add_argument("--" + name, required=True)
    args = parser.parse_args()
    if not re.fullmatch(r"[a-f0-9]{40}-[0-9]+-[0-9]+", args.release):
        parser.error("Invalid release ID")
    ssh = ["ssh", "-T", "-o", "BatchMode=no", "-o", "PreferredAuthentications=password",
           "-o", "PubkeyAuthentication=no", "-o", "NumberOfPasswordPrompts=1",
           "-o", "StrictHostKeyChecking=yes", "-o", "HostKeyAlgorithms=ssh-ed25519",
           "-o", "UserKnownHostsFile=" + args.hosts, "-o", "GlobalKnownHostsFile=/dev/null",
           "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15",
           "-o", "ServerAliveCountMax=3", "-p", args.port, args.server]
    return wait_for_release(ssh, args.upload, args.release, args.actor, os.environ.pop("GH_TOKEN").encode())


if __name__ == "__main__":
    sys.exit(main())
