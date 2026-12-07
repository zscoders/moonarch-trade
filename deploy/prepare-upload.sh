#!/usr/bin/env bash
set -euo pipefail
umask 077

root=/opt/moonarch
settings=/etc/moonarch/production.env
if [[ ! -e "$root" ]]; then
  if [[ -w /opt ]]; then
    mkdir -m 0700 "$root"
  elif ! sudo -n install -d -m 0700 -o "$(id -un)" -g "$(id -gn)" "$root"; then
    printf 'On the VPS, run: sudo install -d -m 0700 -o %s -g %s %s\n' "$(id -un)" "$(id -gn)" "$root" >&2
    exit 1
  fi
fi
if [[ ! -d "$root" || ! -w "$root" || ! -x "$root" ]]; then
  printf 'The deploy user %s needs write and search access to %s\n' "$(id -un)" "$root" >&2
  exit 1
fi
if [[ ! -f "$settings" || ! -s "$settings" || ! -r "$settings" ]]; then
  printf 'Provision %s with POSTGRES_PASSWORD, readable by %s. See moonarch-docs/docs/10-deployment.md.\n' "$settings" "$(id -un)" >&2
  exit 1
fi
mktemp -d "$root/incoming.XXXXXXXX"
