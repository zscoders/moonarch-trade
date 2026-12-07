"""Run the local settlement drill with an ephemeral OpenBao Transit key."""
import argparse
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import time
import urllib.request


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("bao", "validator", "router-program", "swap-program"):
        parser.add_argument("--" + name, type=Path, required=True)
    args = parser.parse_args()
    if not os.environ.get("MOONARCH_TEST_DATABASE_URL"):
        parser.error("MOONARCH_TEST_DATABASE_URL must point to a disposable test database")
    root = secrets.token_hex(32)
    with tempfile.TemporaryDirectory(prefix="moonarch-transit-") as work:
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            address = "127.0.0.1:" + str(sock.getsockname()[1])
        endpoint = "http://" + address
        client = urllib.request.build_opener(urllib.request.ProxyHandler({}))

        def api(path, data=None, method=None):
            body = None if data is None else json.dumps(data).encode()
            req = urllib.request.Request(endpoint + "/v1/" + path, data=body, method=method,
                                         headers={"X-Vault-Token": root, "Content-Type": "application/json"})
            with client.open(req, timeout=3) as response:
                raw = response.read()
                return json.loads(raw) if raw else {}

        with subprocess.Popen([str(args.bao.resolve()), "server", "-dev", "-dev-no-store-token",
                               "-dev-listen-address=" + address], cwd=work,
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                              env={"PATH": os.environ["PATH"], "HOME": work, "BAO_DEV_ROOT_TOKEN_ID": root}) as server:
            try:
                for _ in range(75):
                    if server.poll() is not None:
                        raise RuntimeError("OpenBao exited during startup")
                    try:
                        if api("sys/health")["initialized"]:
                            break
                    except OSError:
                        time.sleep(0.2)
                else:
                    raise RuntimeError("OpenBao did not become ready")
                api("sys/mounts/transit", {"type": "transit"})
                api("transit/keys/moonarch", {"type": "ed25519", "exportable": False, "allow_plaintext_backup": False})
                key = api("transit/keys/moonarch")["data"]
                if key["exportable"] or key["allow_plaintext_backup"] or key["latest_version"] != 1:
                    raise RuntimeError("unexpected Transit key policy")
                api("sys/policies/acl/moonarch-sign",
                    {"policy": 'path "transit/sign/moonarch" { capabilities = ["update"] }'}, "PUT")
                token = api("auth/token/create", {"policies": ["moonarch-sign"], "no_default_policy": True,
                                                  "ttl": "5m"})["auth"]["client_token"]
                token_path = Path(work, "sign.token")
                with os.fdopen(os.open(token_path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "w") as out:
                    out.write(token)
                env = {**os.environ, "MOONARCH_TEST_VALIDATOR": str(args.validator.resolve()),
                       "MOONARCH_TEST_ROUTER_SO": str(args.router_program.resolve()),
                       "MOONARCH_TEST_SWAP_SO": str(args.swap_program.resolve()),
                       "MOONARCH_TEST_TRANSIT_URL": endpoint, "MOONARCH_TEST_TRANSIT_TOKEN_FILE": str(token_path),
                       "MOONARCH_TEST_TRANSIT_PUBLIC": key["keys"]["1"]["public_key"]}
                subprocess.run(["go", "test", "-v", "-count=1", "-timeout", "4m", "./internal/workspace",
                                "-run", "^TestAgaveFullExit$"], cwd=Path(__file__).resolve().parents[2], env=env, check=True)
            finally:
                server.terminate()


if __name__ == "__main__":
    main()
