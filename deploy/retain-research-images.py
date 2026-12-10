"""Retain local research images after a healthy production activation."""

import json
import re
import subprocess
import sys
from pathlib import Path


REPOSITORY = "ghcr.io/zscoders/moonarch-trade-research"
DIGEST = r"sha256:[0-9a-f]{64}"
ROLLBACK_FILE = "rollback-research-image"


def checked_ref(ref):
    if not re.fullmatch(re.escape(REPOSITORY) + "@" + DIGEST, ref):
        raise ValueError("Expected a pinned production RESEARCH_IMAGE")
    return ref


def release_image(release):
    lines = (release / "images.env").read_text().splitlines()
    ref, = [line.split("=", 1)[1] for line in lines if line.startswith("RESEARCH_IMAGE=")]
    return checked_ref(ref)


def rollback_image(previous, active):
    if previous is None:
        return ""
    prior = release_image(previous)
    if prior != active:
        return prior
    # A redeploy of the same digest carries the last distinct rollback forward.
    marker = previous / ROLLBACK_FILE
    if not marker.exists():
        return None  # A release from before retention was installed.
    saved = marker.read_text().strip()
    return checked_ref(saved) if saved else ""


def local_refs(docker):
    rows = docker("image", "ls", "--all", "--digests", "--no-trunc",
                  "--format", "{{json .}}", REPOSITORY)
    refs = {}
    for line in rows.splitlines():
        image = json.loads(line)
        if image["Repository"] != REPOSITORY:
            continue
        if image["Tag"] == "<none>":
            ref = checked_ref(REPOSITORY + "@" + image["Digest"])
        else:
            ref = REPOSITORY + ":" + image["Tag"]
        refs[ref] = image["ID"]
    return refs


def retain(current, previous, container, docker):
    active = release_image(current)
    active_id = docker("image", "inspect", "--format", "{{.Id}}", active).strip()
    running = docker("container", "inspect", "--format", "{{.State.Running}} {{.Image}}", container).strip()
    if running != "true " + active_id:
        raise ValueError("Running research container does not match the activated manifest")

    rollback = rollback_image(previous, active)
    if rollback is None:
        print("Skipping research cleanup until a distinct deployed rollback is known.")
        return
    keep = {active_id}
    if rollback:
        keep.add(docker("image", "inspect", "--format", "{{.Id}}", rollback).strip())
    # Record even an empty history on a fresh installation. Publish it atomically.
    marker = current / ROLLBACK_FILE
    pending = marker.with_suffix(".tmp")
    pending.write_text(rollback + "\n")
    pending.replace(marker)

    containers = docker("container", "ls", "--all", "--quiet").split()
    if containers:
        keep.update(docker("container", "inspect", "--format", "{{.Image}}", *containers).split())

    refs = local_refs(docker)
    for ref, image_id in sorted(refs.items()):
        if image_id in keep:
            continue
        # Removing a tag can also remove its digest alias. Recheck the binding.
        if local_refs(docker).get(ref) == image_id:
            print("Removing old research image reference", ref, flush=True)
            docker("image", "rm", "--no-prune", ref)
    print("Research image active", active, "rollback", rollback or "(first release)")


if __name__ == "__main__":
    target, prior_release, container_id, *cli = sys.argv[1:]

    def run_docker(*args):
        return subprocess.check_output([*cli, *args], text=True)

    retain(Path(target), Path(prior_release) if prior_release else None, container_id, run_docker)
