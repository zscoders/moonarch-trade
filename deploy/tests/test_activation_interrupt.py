"""Exercise the real Bash rollback trap with disposable Docker/curl stand-ins."""
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import tempfile
import time
import unittest


@unittest.skipUnless(shutil.which("flock") and os.uname().sysname == "Linux", "Linux deployment integration")
class ActivationInterruptTest(unittest.TestCase):
    def test_disconnect_signal_restores_previous_services_under_deploy_lock(self):
        for schema in ("current", "pending"):
            with self.subTest(schema=schema):
                self.check_interrupted_activation(schema)

    def check_interrupted_activation(self, schema):
        with tempfile.TemporaryDirectory() as tmp:
            home = Path(tmp)
            root = home / "moonarch-foundation"
            root.mkdir()
            (root / ".env").touch()
            release = "a" * 40 + "-123-1"
            previous = root / "releases" / ("b" * 40 + "-122-1")
            previous.mkdir(parents=True)
            (previous / "images.env").touch()
            (root / "current").symlink_to(previous)
            upload = root / "incoming.ABCDef12"
            upload.mkdir()
            (upload / "images.env").touch()
            script = Path(__file__).resolve().parents[1] / "activate.sh"
            binaries = home / "bin"
            binaries.mkdir()
            docker = binaries / "docker"
            docker.write_text("""#!/usr/bin/env python3
import sys,os,json,time
from pathlib import Path
root=Path(os.environ['HOME'])/'moonarch-foundation'
a=sys.argv[1:]
with (root/'calls').open('a') as f:f.write(json.dumps(a)+'\\n')
if 'login' in a:sys.stdin.read()
if 'schema-status' in a:print(os.environ['TEST_SCHEMA_STATUS'])
if '--format' in a and 'json' in a:print('{"services":{"api":{"environment":{}}}}')
if 'up' in a and a[-2:]==['db','api']:
 if any('/releases/'+ 'a'*40 in x for x in a):
  (root/'target-started').touch()
  time.sleep(60)
 else:
  (root/'rollback-started').touch()
""")
            docker.chmod(0o700)
            curl = binaries / "curl"
            curl.write_text("#!/bin/sh\nexit 0\n")
            curl.chmod(0o700)
            with (home / "log").open("wb") as log:
                process = subprocess.Popen(["bash", str(script), upload.name, release, "operator"],
                    env=dict(os.environ, HOME=str(home), PATH=str(binaries)+":"+os.environ['PATH'],
                             TEST_SCHEMA_STATUS=schema),
                    stdin=subprocess.PIPE, stdout=log, stderr=log, start_new_session=True)
                try:
                    process.stdin.write(b"dummy-token")
                    process.stdin.close()
                    deadline = time.monotonic()+10
                    while not (root / "target-started").exists() and process.poll() is None and time.monotonic()<deadline:
                        time.sleep(.05)
                    self.assertTrue((root / "target-started").exists(), (home / "log").read_text())
                    os.killpg(process.pid, signal.SIGTERM)
                    self.assertEqual(process.wait(timeout=10), 143)
                finally:
                    if process.poll() is None:
                        os.killpg(process.pid, signal.SIGKILL)
                        process.wait()
            self.assertTrue((root / "rollback-started").exists(), (home / "log").read_text())
            self.assertEqual((root / "current").resolve(), previous)
            self.assertFalse((root / "backups").exists())
            self.assertNotIn("dummy-token", (home / "log").read_text())
            calls=[json.loads(line) for line in (root / "calls").read_text().splitlines()]
            commands = [args[-1] for args in calls]
            self.assertIn("schema-status", commands)
            self.assertEqual(commands.count("migrate"), int(schema == "pending"))
            self.assertFalse(any("pg_dump" in args or "pg_restore" in args for args in calls))
            rollback=[a for a in calls if 'up' in a and a[-2:]==['db','api'] and str(previous / 'images.env') in a]
            self.assertEqual(len(rollback), 1)


if __name__ == "__main__":
    unittest.main()
