#!/usr/bin/env python3
"""Durable, idempotent release activation, independent of the SSH connection."""
import argparse
import fcntl
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import sys
import time

TERMINAL = {"succeeded", "failed", "timed_out"}


def validate(release, upload=None, actor=None):
    if not re.fullmatch(r"[a-f0-9]{40}-[0-9]+-[0-9]+", release):
        raise ValueError("Invalid release ID")
    if upload is not None and not re.fullmatch(r"incoming\.[A-Za-z0-9]{8}", upload):
        raise ValueError("Invalid upload directory")
    if actor is not None and not re.fullmatch(r"[a-zA-Z0-9-]+(?:\[bot\])?", actor):
        raise ValueError("Invalid registry actor")


def save(path, value):
    staging = path.with_suffix(".tmp")
    staging.write_text(json.dumps(value) + "\n")
    os.replace(staging, path)


def unit_name(release):
    return "moonarch-deploy-" + release + ".service"


def unit_state(release):
    result = subprocess.run(
        ["sudo", "-n", "systemctl", "show", unit_name(release),
         "--property=LoadState,ActiveState,SubState,Result", "--no-pager"],
        capture_output=True, text=True, timeout=15)
    state = dict(line.split("=", 1) for line in result.stdout.splitlines() if "=" in line)
    if result.returncode and state.get("LoadState") != "not-found":
        raise RuntimeError("Unable to inspect activation service")
    return state


def status(root, release, offset=0):
    validate(release)
    job = root / "deploy-jobs" / release
    data = json.loads((job / "status.json").read_text())
    if data["state"] not in TERMINAL:
        unit = unit_state(release)
        data["unit"] = unit
        # A startup request can be observed before systemd-run finishes.
        starting = data["state"] == "starting" and time.time() - data["startedAt"] < 60
        if unit.get("ActiveState") not in {"active", "activating", "deactivating"} and not starting:
            # Never infer success from the current symlink: post-activation
            # checks/cleanup may still have failed, or this may be an old run.
            data.update(state="failed", reason="Activation service exited without a final result")
            (job / "registry-token").unlink(missing_ok=True)
    data["activeRelease"] = (root / "current").resolve().name
    log = job / "activation.log"
    data.update(log="", offset=offset, logBytes=0)
    if log.exists():
        with log.open("rb") as stream:
            data["logBytes"] = os.fstat(stream.fileno()).st_size
            stream.seek(min(max(0, offset), data["logBytes"]))
            data["log"] = stream.read(65536).decode("utf-8", errors="replace")
            data["offset"] = stream.tell()
    return data


def start(root, upload, release, actor, token):
    validate(release, upload, actor)
    if not token or len(token) > 16384:
        raise ValueError("Missing or oversized registry credential")
    jobs = root / "deploy-jobs"
    jobs.mkdir(mode=0o700, exist_ok=True)
    with (jobs / ".start.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        job = jobs / release
        if job.exists():
            # Retry after a lost SSH acknowledgement observes the original job.
            # It must never recreate the API, overwrite status or make a backup.
            return status(root, release)
        if not (root / upload / "activate.sh").is_file():
            raise ValueError("Uploaded activation script is missing")
        job.mkdir(mode=0o700)
        shutil.copyfile(__file__, job / "job.py")
        save(job / "request.json", dict(upload=upload, release=release, actor=actor))
        with (job / "registry-token").open("xb") as stream:
            os.chmod(stream.name, 0o600)
            stream.write(token)
        data = dict(release=release, state="starting", startedAt=time.time())
        save(job / "status.json", data)
        command = [
            "sudo", "-n", "systemd-run", "--quiet", "--collect",
            "--unit=" + unit_name(release), "--uid=" + str(os.getuid()),
            "--gid=" + str(os.getgid()), "--property=Type=exec",
            "--property=WorkingDirectory=" + str(root),
            "--property=RuntimeMaxSec=38min", "--property=TimeoutStopSec=60s",
            "--property=KillMode=control-group", "--setenv=HOME=" + str(Path.home()),
            "/usr/bin/python3", str(job / "job.py"), "run", release]
        try:
            subprocess.run(command, check=True, capture_output=True, timeout=30)
        except subprocess.TimeoutExpired:
            # Launch may have succeeded. Leave its durable identity in place;
            # the next status request reconciles with systemd without relaunch.
            pass
        except subprocess.CalledProcessError:
            (job / "registry-token").unlink(missing_ok=True)
            data.update(state="failed", reason="Unable to start activation service")
            save(job / "status.json", data)
        return status(root, release)


def execute(root, release, deadline=1800, grace=360):
    validate(release)
    job = root / "deploy-jobs" / release
    request = json.loads((job / "request.json").read_text())
    validate(release, request["upload"], request["actor"])
    data = json.loads((job / "status.json").read_text())
    stop = []
    old_handlers = {sig: signal.signal(sig, lambda number, frame: stop.append(number))
                    for sig in (signal.SIGTERM, signal.SIGINT)}
    child = None
    secret = job / "registry-token"
    try:
        with secret.open("rb") as credential, (job / "activation.log").open("ab", buffering=0) as log:
            secret.unlink()  # Only the open stdin FD survives; never argv/env/logs.
            child = subprocess.Popen(
                ["bash", str(root / request["upload"] / "activate.sh"),
                 request["upload"], release, request["actor"]],
                cwd=root, stdin=credential, stdout=log, stderr=subprocess.STDOUT,
                start_new_session=True, close_fds=True)
        data.update(state="running", pid=child.pid)
        until = time.monotonic() + deadline
        while child.poll() is None and not stop and time.monotonic() < until:
            data["heartbeatAt"] = time.time()
            save(job / "status.json", data)
            try:
                child.wait(timeout=min(10, max(.01, until - time.monotonic())))
            except subprocess.TimeoutExpired:
                pass
        expired = child.poll() is None
        if expired:
            data.update(state="stopping", reason="Activation interrupted" if stop else "Activation exceeded 30 minutes")
            save(job / "status.json", data)
            os.killpg(child.pid, signal.SIGTERM)
            try:
                child.wait(timeout=grace)  # Allow activate.sh to restore previous images.
            except subprocess.TimeoutExpired:
                os.killpg(child.pid, signal.SIGKILL)
                child.wait()
        code = child.returncode
        active = (root / "current").resolve().name
        state = "timed_out" if expired and not stop else "failed"
        if not expired and code == 0 and active == release:
            state = "succeeded"
        data.update(state=state, exitCode=code, activeRelease=active, finishedAt=time.time())
        if code == 0 and active != release:
            data["reason"] = "Activation exited without selecting the requested release"
    except Exception as error:
        if child is not None and child.poll() is None:
            os.killpg(child.pid, signal.SIGTERM)
            try:
                child.wait(timeout=grace)
            except subprocess.TimeoutExpired:
                os.killpg(child.pid, signal.SIGKILL)
                child.wait()
        data.update(state="failed", reason=type(error).__name__, finishedAt=time.time())
    finally:
        secret.unlink(missing_ok=True)
        save(job / "status.json", data)
        for sig, handler in old_handlers.items():
            signal.signal(sig, handler)
    return 0 if data["state"] == "succeeded" else 1


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    launch = commands.add_parser("start")
    launch.add_argument("upload")
    launch.add_argument("release")
    launch.add_argument("actor")
    observe = commands.add_parser("status")
    observe.add_argument("release")
    observe.add_argument("offset", type=int, nargs="?", default=0)
    run = commands.add_parser("run")
    run.add_argument("release")
    args = parser.parse_args()
    root = Path.home() / "moonarch-foundation"
    if args.command == "run":
        return execute(root, args.release)
    if args.command == "start":
        result = start(root, args.upload, args.release, args.actor, sys.stdin.buffer.read(16385))
    else:
        result = status(root, args.release, args.offset)
    print(json.dumps(result))
    return 0


if __name__ == "__main__":
    sys.exit(main())
