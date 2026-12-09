#!/usr/bin/env bash
set -euo pipefail
umask 077
root="$HOME/moonarch-foundation"
legacy=/opt/moonarch
legacy_env=/etc/moonarch/production.env
if (( $# > 0 )) && [[ $# != 1 || $1 != --setup ]]; then
  echo 'Usage: prepare-upload.sh [--setup]' >&2
  exit 1
fi
mkdir -p -m 0700 -- "$root"
exec 9>"$root/deploy.lock"
flock -w 120 9
staging=$(mktemp -d "$root/.setup.XXXXXXXX")
trap 'rm -rf -- "$staging"' EXIT

# Import settings only on first setup. Once a release is active here, a
# missing .env must be restored explicitly, never replaced by stale settings.
if [[ ! -e "$root/.env" && ! -L "$root/.env" && ! -e "$root/current" && ! -L "$root/current" ]]; then
  if [[ -r "$legacy_env" ]]; then
    install -m 0600 "$legacy_env" "$staging/settings"
  elif sudo -n test -s "$legacy_env" 2>/dev/null; then
    sudo -n cat "$legacy_env" > "$staging/settings"
  fi
  if [[ -s "$staging/settings" ]]; then
    ln -T "$staging/settings" "$root/.env" || [[ -f "$root/.env" ]]
  fi
fi
if [[ ! -f "$root/.env" || ! -r "$root/.env" || ! -s "$root/.env" ]]; then
  printf 'Configure %s with the production database password and provider settings.\n' "$root/.env" >&2
  exit 1
fi
chmod 0600 "$root/.env"

if [[ ! -e "$root/current" && ! -L "$root/current" && -L "$legacy/current" ]]; then
  exec 8>"$legacy/deploy.lock"
  flock -w 120 8
  previous=$(readlink -e "$legacy/current")
  release=${previous##*/}
  [[ "$previous" == "$legacy/releases/$release" && "$release" =~ ^[[:xdigit:]]{40}-[0-9]+-[0-9]+$ ]] || {
    echo 'Unrecognized legacy release path.' >&2; exit 1;
  }
  for name in releases backups; do
    if [[ -d "$legacy/$name" && ! -e "$root/$name" ]]; then
      # Published releases and dumps are immutable. Same-device hard links
      # avoid a second full set of dumps. Stage a copy on other filesystems.
      if [[ $(stat -c %d "$root") == "$(stat -c %d "$legacy/$name")" ]] &&
        cp -al "$legacy/$name" "$staging/$name.linked" 2>/dev/null; then
        mv -T "$staging/$name.linked" "$root/$name"
      else
        cp -a --reflink=auto "$legacy/$name" "$staging/$name"
        mv -T "$staging/$name" "$root/$name"
      fi
    fi
  done
  [[ -r "$root/releases/$release/compose.yaml" && -r "$root/releases/$release/images.env" ]] || {
    echo 'Current release could not be imported into the home directory.' >&2; exit 1;
  }
  ln -s "releases/$release" "$root/current"
fi
if [[ -L "$root/current" && ! -d "$root/current" ]]; then
  printf 'Broken active release link: %s/current\n' "$root" >&2
  exit 1
fi

# The operator runs plain docker compose from the root. The project name
# preserves the existing pgdata and control volumes across the path change.
cat > "$staging/compose.yaml" <<'YAML'
name: moonarch-production
include:
  - path: ./current/compose.yaml
    project_directory: .
    env_file: ./current/images.env
YAML
if [[ ! -e "$root/compose.yaml" ]]; then
  mv -T "$staging/compose.yaml" "$root/compose.yaml"
elif ! cmp -s "$staging/compose.yaml" "$root/compose.yaml"; then
  printf 'Existing %s differs from the release entry point.\n' "$root/compose.yaml" >&2
  exit 1
fi

if (( $# == 1 )); then
  printf 'Production configuration is ready in %s\n' "$root"
else
  incoming=$(mktemp -d "$root/incoming.XXXXXXXX")
  basename "$incoming"
fi
