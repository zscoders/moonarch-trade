#!/usr/bin/env bash
# Run from the VPS release. This prepares local keys and reports public addresses.
set -euo pipefail
umask 077
release=$(cd -P -- "$(dirname -- "$0")" && pwd)
root=$(cd -- "$release/../.." && pwd)
[[ -f "$root/.env" ]] || { echo "Run the copy in ~/moonarch-foundation/current." >&2; exit 1; }
(cd -- "$release" && sha256sum --check moonarch_vault.sha256)

mkdir -p "$root/solana" "$root/keeper" "$root/tools"
exec 9>"$root/solana/setup.lock"
flock 9
export PATH="$root/tools/agave-2.3.13:$PATH"
if ! command -v solana >/dev/null || ! command -v solana-keygen >/dev/null; then
  [[ "$(uname -sm)" == "Linux x86_64" ]] || { echo "Install the Solana CLI for this VPS architecture and retry." >&2; exit 1; }
  tmp=$(mktemp -d "$root/tools/.agave.XXXXXXXX")
  trap 'rm -rf -- "$tmp"' EXIT
  curl -fsSL --retry 3 -o "$tmp/agave.tar.bz2" https://github.com/anza-xyz/agave/releases/download/v2.3.13/solana-release-x86_64-unknown-linux-gnu.tar.bz2
  (cd -- "$tmp" && printf '%s  agave.tar.bz2\n' c43539ebdf6942472e8b87635d6ea55f428a51e3d0219f7b6f720fc6b19fade0 | sha256sum --check)
  tar -xjf "$tmp/agave.tar.bz2" -C "$tmp" solana-release/bin/solana solana-release/bin/solana-keygen
  mkdir -p "$root/tools/agave-2.3.13"
  install -m 700 "$tmp/solana-release/bin/"{solana,solana-keygen} "$root/tools/agave-2.3.13/"
fi

for path in "$root/solana/deployer.json" "$root/solana/program-id.json" "$root/solana/buffer.json" "$root/keeper/keeper.json"; do
  if [[ ! -e "$path" ]]; then
    solana-keygen new --silent --no-bip39-passphrase --outfile "$path"
  fi
done
sudo chgrp 65532 "$root/keeper" "$root/keeper/keeper.json"
chmod 710 "$root/keeper"
chmod 640 "$root/keeper/keeper.json"
deployer=$(solana-keygen pubkey "$root/solana/deployer.json")
program=$(solana-keygen pubkey "$root/solana/program-id.json")
keeper=$(solana-keygen pubkey "$root/keeper/keeper.json")
printf 'Deployment fee payer (SOL)  %s\n' "$deployer"
printf 'MOONARCH_VAULT_PROGRAM=%s\n' "$program"
printf 'MOONARCH_VAULT_KEEPER=%s\n' "$keeper"
