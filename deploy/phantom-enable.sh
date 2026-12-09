#!/usr/bin/env bash
# Enable the VPS keeper for an already published, immutable release.
set -euo pipefail
umask 077
release=$(cd -P -- "$(dirname -- "$0")" && pwd)
root=$(cd -- "$release/../.." && pwd)
cd "$root"
exec 9>deploy.lock
flock 9
[[ "$(readlink -f current)" == "$release" ]] || { echo "Run the script from the current release." >&2; exit 1; }
(cd "$release" && sha256sum --check moonarch_vault.sha256)
export PATH="$root/tools/agave-2.3.13:$PATH"
program=$(solana-keygen pubkey solana/program-id.json)
keeper=$(solana-keygen pubkey keeper/keeper.json)
work=$(mktemp -d "$root/.phantom-enable.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
# Preserve unrelated settings and replace only the three public keeper options.
sed -E '/^[[:space:]]*(export[[:space:]]+)?MOONARCH_VAULT_(PROGRAM|KEEPER|ENABLED)[[:space:]]*=/d' .env > "$work/settings"
printf '\nMOONARCH_VAULT_PROGRAM=%s\nMOONARCH_VAULT_KEEPER=%s\nMOONARCH_VAULT_ENABLED=true\n' "$program" "$keeper" >> "$work/settings"
stack() {
  local settings=$1
  shift
  sudo docker compose -p moonarch-production --env-file "$settings" --env-file "$release/images.env" -f "$release/compose.yaml" "$@"
}
stack "$work/settings" run --rm --no-deps -T api check-phantom-keeper "$program" "$keeper"
cp -p .env "$work/previous"
mv "$work/settings" .env
if ! stack .env up -d --no-deps --wait --wait-timeout 120 api; then
  mv "$work/previous" .env
  echo "Activation failed. Reapplying previous API settings." >&2
  stack .env up -d --no-deps --wait --wait-timeout 120 api
  exit 1
fi
echo "Keeper enabled. Open Wallet > 24/7 Phantom trading and approve the spending limit in Phantom."
