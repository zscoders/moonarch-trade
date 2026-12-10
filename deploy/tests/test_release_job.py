import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time
import unittest
from unittest.mock import patch


def module(name, filename):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).resolve().parents[1] / filename)
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


job = module("release_job", "release-job.py")
client = module("await_release", "await-release.py")
RELEASE = "a" * 40 + "-123-1"
UPLOAD = "incoming.ABCDef12"


class JobTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        (self.root / UPLOAD).mkdir()
        self.script = self.root / UPLOAD / "activate.sh"
        self.script.write_text("#!/bin/bash\nexit 7\n")
        self.directory = self.root / "deploy-jobs" / RELEASE

    def prepare(self, script=None):
        if script:
            self.script.write_text(script)
        with patch.object(job.subprocess, "run"), patch.object(job, "unit_state", return_value={"ActiveState": "active"}):
            return job.start(self.root, UPLOAD, RELEASE, "operator", b"private-registry-token")

    def test_lost_acknowledgement_does_not_launch_twice_or_replace_secret(self):
        with patch.object(job.subprocess, "run") as launch, patch.object(job, "unit_state", return_value={"ActiveState": "active"}):
            job.start(self.root, UPLOAD, RELEASE, "operator", b"original-token")
            job.start(self.root, UPLOAD, RELEASE, "operator", b"retry-token")
        self.assertEqual(launch.call_count, 1)
        self.assertEqual((self.directory / "registry-token").read_bytes(), b"original-token")
        self.assertEqual((self.directory / "registry-token").stat().st_mode & 0o777, 0o600)
        self.assertEqual(self.directory.stat().st_mode & 0o777, 0o700)
        self.assertNotIn("original-token", str(launch.call_args))

    def test_success_requires_requested_release_and_zero_exit(self):
        self.prepare(f"#!/bin/bash\ncat >/dev/null\nln -s {RELEASE} current\n")
        self.assertEqual(job.execute(self.root, RELEASE), 0)
        data = job.status(self.root, RELEASE)
        self.assertEqual(data["state"], "succeeded")
        self.assertFalse((self.directory / "registry-token").exists())
        self.assertNotIn("private-registry-token", (self.directory / "activation.log").read_text())

    def test_zero_exit_without_release_selection_is_failure(self):
        self.prepare("#!/bin/bash\ncat >/dev/null\nexit 0\n")
        self.assertEqual(job.execute(self.root, RELEASE), 1)
        self.assertEqual(job.status(self.root, RELEASE)["state"], "failed")

    def test_failure_cannot_be_hidden_by_matching_active_symlink(self):
        self.prepare()
        (self.root / "current").symlink_to(RELEASE)
        self.assertEqual(job.execute(self.root, RELEASE), 1)
        result = job.status(self.root, RELEASE)
        self.assertEqual(result["state"], "failed")
        self.assertFalse((self.directory / "registry-token").exists())
        self.assertEqual(result["exitCode"], 7)

    def test_dead_unit_with_stale_heartbeat_fails(self):
        self.prepare()
        job.save(self.directory / "status.json", dict(release=RELEASE, state="running", startedAt=time.time()-120))
        (self.root / "current").symlink_to(RELEASE)
        with patch.object(job, "unit_state", return_value={"LoadState": "not-found", "ActiveState": "inactive"}):
            result = job.status(self.root, RELEASE)
        self.assertEqual(result["state"], "failed")
        self.assertFalse((self.directory / "registry-token").exists())

    def test_timeout_allows_signal_cleanup_and_never_reports_success(self):
        self.prepare("#!/bin/bash\ncat >/dev/null\ntrap 'echo restored > rollback-marker; exit 0' TERM\nwhile :; do sleep 1; done\n")
        (self.root / "current").symlink_to(RELEASE)
        self.assertEqual(job.execute(self.root, RELEASE, deadline=.2, grace=3), 1)
        self.assertEqual((self.root / "rollback-marker").read_text().strip(), "restored")
        self.assertEqual(job.status(self.root, RELEASE)["state"], "timed_out")

    def test_logs_are_incremental_and_bounded(self):
        self.prepare()
        job.save(self.directory / "status.json", dict(release=RELEASE, state="failed"))
        (self.directory / "activation.log").write_text("x" * 70000)
        first = job.status(self.root, RELEASE)
        second = job.status(self.root, RELEASE, first["offset"])
        self.assertEqual(len(first["log"]), 65536)
        self.assertEqual(first["log"] + second["log"], "x" * 70000)

    def test_launch_timeout_reconciles_without_restarting(self):
        with patch.object(job.subprocess, "run", side_effect=subprocess.TimeoutExpired("systemd-run", 30)) as launch, patch.object(job, "unit_state", return_value={"ActiveState": "active"}):
            self.assertEqual(job.start(self.root, UPLOAD, RELEASE, "operator", b"token")["state"], "starting")
            job.start(self.root, UPLOAD, RELEASE, "operator", b"token")
        self.assertEqual(launch.call_count, 1)

    def test_rejects_path_and_shell_injection(self):
        for args in (("../bad",), (RELEASE, "../bad"), (RELEASE, UPLOAD, "user;cmd")):
            with self.assertRaises(ValueError):
                job.validate(*args)


class ClientTest(unittest.TestCase):
    def result(self, **changes):
        result = dict(release=RELEASE, state="succeeded", activeRelease=RELEASE, offset=0, logBytes=0, log="")
        result.update(changes)
        return result

    def test_lost_start_ack_and_poll_connection_recover_same_identity(self):
        replies = [subprocess.TimeoutExpired("ssh", 60), self.result(state="running"),
                   subprocess.CalledProcessError(255, "ssh"), self.result()]
        with patch.object(client, "remote", side_effect=replies) as remote, patch.object(client.time, "sleep"):
            code = client.wait_for_release(["ssh"], UPLOAD, RELEASE, "operator", b"secret")
        self.assertEqual(code, 0)
        self.assertEqual(remote.call_args_list[0], remote.call_args_list[1])
        self.assertTrue(all(RELEASE in call.args[1] for call in remote.call_args_list))

    def test_failed_job_is_not_success_even_if_current_matches(self):
        with patch.object(client, "remote", return_value=self.result(state="failed", exitCode=7)):
            self.assertEqual(client.wait_for_release(["ssh"], UPLOAD, RELEASE, "operator", b"secret"), 1)

    def test_repeated_network_failure_is_bounded(self):
        replies = [self.result(state="running")] + [subprocess.TimeoutExpired("ssh", 60)] * 6
        with patch.object(client, "remote", side_effect=replies) as remote, patch.object(client.time, "sleep"):
            self.assertEqual(client.wait_for_release(["ssh"], UPLOAD, RELEASE, "operator", b"secret"), 1)
        self.assertEqual(remote.call_count, 7)

    def test_wrong_identity_cannot_confirm_success(self):
        with patch.object(client, "remote", return_value=self.result(release="other")), patch.object(client.time, "sleep"):
            self.assertEqual(client.wait_for_release(["ssh"], UPLOAD, RELEASE, "operator", b"secret"), 1)


if __name__ == "__main__":
    unittest.main()
