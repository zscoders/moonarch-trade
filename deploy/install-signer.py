#!/usr/bin/env python3
"""Run interactively on the VPS. Secret input is read from the terminal only."""
import fcntl
import getpass
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

ALPHABET = '123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz'

def decode(text):
    number = 0
    for char in text:
        number = number * 58 + ALPHABET.index(char)
    raw = number.to_bytes((number.bit_length() + 7) // 8, 'big')
    return b'\0' * (len(text) - len(text.lstrip('1'))) + raw

def encode(raw):
    number = int.from_bytes(raw, 'big')
    text = ''
    while number:
        number, digit = divmod(number, 58)
        text = ALPHABET[digit] + text
    return '1' * (len(raw) - len(raw.lstrip(b'\0'))) + text

def main():
    multi = sys.argv[1:] == ['--multi-wallet']
    if sys.argv[1:] and not multi:
        raise RuntimeError('Usage: install-signer.py [--multi-wallet]')
    if os.geteuid() != 0 or (not multi and not sys.stdin.isatty()):
        raise RuntimeError('Run with sudo; single-wallet key entry requires your own interactive SSH terminal.')
    release = Path(__file__).resolve().parent
    root = release.parent.parent
    deployment_lock = open(root / 'deploy.lock', 'a')
    fcntl.flock(deployment_lock.fileno(), fcntl.LOCK_EX)
    if (root / 'current').resolve() != release:
        raise RuntimeError('Run the helper from the current release.')
    settings = root / '.env'
    if not multi and re.search(r'^MOONARCH_SIGNER_MULTI=true$', settings.read_text(), re.MULTILINE):
        raise RuntimeError('Multi-wallet mode is already enabled. Register accounts on the Wallet page.')
    directory = root / 'swap-signer'
    if (directory / 'wallet.json').exists():
        raise RuntimeError('A signer key already exists. Existing key was preserved.')
    if multi:
        expected = ''
        directory.mkdir(mode=0o700, exist_ok=True)
        os.chmod(directory, 0o700)
        os.chown(directory, 65532, 65532)
    else:
        expected = input('Existing Phantom public address: ').strip()
        if len(decode(expected)) != 32:
            raise RuntimeError('Invalid public address.')
        secret = getpass.getpass('Paste the private key for this Phantom account (hidden): ').strip()
        raw = decode(secret)
        if len(raw) != 64:
            raise RuntimeError('Expected the exported 64-byte account private key in base58.')
        result = subprocess.run(['openssl', 'pkey', '-inform', 'DER', '-pubout', '-outform', 'DER'],
            input=bytes.fromhex('302e020100300506032b657004220420') + raw[:32],
            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=True)
        public = result.stdout[-32:]
        if public != raw[32:] or encode(public) != expected:
            raise RuntimeError('The private key does not match the specified Phantom address.')
        directory.mkdir(mode=0o700, exist_ok=True)
        os.chmod(directory, 0o700)
        policy = dict(wallet=expected, maxBuyUsdcAtoms=1000000, dailyBuyUsdcAtoms=20000000,
                      slippageBps=50, maxTransactions24h=100)
        for name, data in [('wallet.json', secret + '\n'), ('policy.json', json.dumps(policy) + '\n')]:
            fd = os.open(directory / name, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
            with os.fdopen(fd, 'w') as stream:
                stream.write(data)
                stream.flush()
                os.fsync(stream.fileno())
            os.chown(directory / name, 65532, 65532)
        os.chown(directory, 65532, 65532)
        del secret, raw
    settings = root / '.env'
    previous = settings.read_bytes()
    stat = settings.stat()
    updates = {
        'COMPOSE_PROFILES': 'autonomous',
        'MOONARCH_SWAP_SIGNER_SOCKET': '/run/moonarch-signer/signer.sock',
        'MOONARCH_SWAP_WALLET': expected,
        'MOONARCH_SIGNER_MULTI': 'true' if multi else 'false',
        'MOONARCH_SIGNER_DIRECTORY': str(directory),
        'MOONARCH_VAULT_ENABLED': 'false',
    }
    retained = []
    for line in previous.decode().splitlines():
        match = re.match(r'\s*(?:export\s+)?([A-Z_]+)\s*=', line)
        if not match or match[1] not in updates:
            retained.append(line)
    updated = ('\n'.join(retained) + '\n' + '\n'.join(k + '=' + v for k, v in updates.items()) + '\n').encode()
    def save(data):
        fd, path = tempfile.mkstemp(dir=root, prefix='.signer-settings-')
        with os.fdopen(fd, 'wb') as stream:
            stream.write(data)
            stream.flush()
            os.fsync(stream.fileno())
        os.chown(path, stat.st_uid, stat.st_gid)
        os.chmod(path, 0o600)
        os.replace(path, settings)
    compose = ['docker', 'compose', '-p', 'moonarch-production', '--env-file', str(settings),
               '--env-file', str(release / 'images.env'), '-f', str(release / 'compose.yaml')]
    save(updated)
    try:
        subprocess.run(compose + ['--profile', 'autonomous', 'up', '-d', '--no-deps', '--wait', '--wait-timeout', '120', 'swap-signer'], check=True)
        subprocess.run(compose + ['up', '-d', '--no-deps', '--wait', '--wait-timeout', '120', 'api'], check=True)
        subprocess.run(compose + ['exec', '-T', 'api', '/usr/local/bin/swap-signer', 'check'], check=True)
    except subprocess.CalledProcessError:
        save(previous)
        subprocess.run(compose + ['--profile', 'autonomous', 'stop', 'swap-signer'], check=False)
        subprocess.run(compose + ['up', '-d', '--no-deps', '--wait', 'api'], check=False)
        raise RuntimeError('Activation failed. Previous API settings restored. Key stays on the signer host for diagnosis.')
    if multi:
        print('Multi-wallet signer ready. Users can register their own wallets and limits on the Wallet page.')
    else:
        print('Signer ready for ' + expected)
        print('Open Wallet, verify the same Phantom address, then choose Start autonomous trading.')

if __name__ == '__main__':
    try:
        main()
    except (ValueError, RuntimeError, OSError, subprocess.CalledProcessError) as error:
        print('Setup stopped. ' + str(error), file=sys.stderr)
        sys.exit(1)
