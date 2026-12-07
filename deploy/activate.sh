#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
root=/opt/moonarch
settings=/etc/moonarch/production.env
incoming=${1:?Missing upload directory}
release=${2:?Missing release ID}
actor=${3:?Missing GHCR user}
[[ "$incoming" =~ ^/opt/moonarch/incoming\.[[:alnum:]]+$ && "$release" =~ ^[a-f0-9]{40}-[0-9]+-[0-9]+$ ]]
[[ -r "$settings" ]] || { echo "Missing $settings" >&2; exit 1; }
exec 9>"$root/deploy.lock"
flock -w 120 9
mkdir -p "$root/releases" "$root/backups"
export DOCKER_CONFIG
DOCKER_CONFIG=$(mktemp -d)
trap 'rm -rf -- "$DOCKER_CONFIG"' EXIT
docker login ghcr.io -u "$actor" --password-stdin >/dev/null
target="$root/releases/$release"
mv -T "$incoming" "$target"
previous=$(readlink -f "$root/current" || true)
stack() {
  local directory=$1
  shift
  docker compose -p moonarch-production --env-file "$settings" --env-file "$directory/images.env" -f "$directory/compose.yaml" "$@"
}
healthy() {
  # Initialize the API-owned control volume before the read-only web mount.
  stack "$1" up -d --wait --wait-timeout 180 db api &&
    stack "$1" up -d --wait --wait-timeout 180 &&
    curl -fsS --max-time 10 http://127.0.0.1:8180/readyz >/dev/null &&
    curl -fsS --max-time 10 http://127.0.0.1:3100/api/screener >/dev/null
}
stack "$target" config --quiet
stack "$target" pull
# Start an existing stopped database too. A failed backup aborts before migrations.
stack "$target" up -d --wait --wait-timeout 90 db
backup="$root/backups/$release.dump"
stack "$target" exec -T db pg_dump -U moonarch -d moonarch -Fc > "$backup.partial"
stack "$target" exec -T db pg_restore --list < "$backup.partial" >/dev/null
mv "$backup.partial" "$backup"
if ! healthy "$target"; then
  if [[ -f "$previous/images.env" ]]; then
    echo "Release failed. Reapplying previous images using the existing database." >&2
    healthy "$previous" || { echo "Rollback health check failed. Backup: $backup" >&2; exit 1; }
  else
    stack "$target" stop web research research-observer api
  fi
  exit 1
fi
ln -s "$target" "$root/current.$release"
mv -Tf "$root/current.$release" "$root/current"
echo "Activated $release"
