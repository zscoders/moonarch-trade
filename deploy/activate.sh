#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
root="$HOME/moonarch-foundation"
settings="$root/.env"
upload=${1:?Missing upload directory}
release=${2:?Missing release ID}
actor=${3:?Missing GHCR user}
[[ "$upload" =~ ^incoming\.[[:alnum:]]{8}$ && "$release" =~ ^[a-f0-9]{40}-[0-9]+-[0-9]+$ ]]
incoming="$root/$upload"
[[ -r "$settings" ]] || { echo "Missing $settings" >&2; exit 1; }
exec 9>"$root/deploy.lock"
flock -w 120 9
mkdir -p "$root/releases" "$root/backups" "$root/keeper"
export DOCKER_CONFIG
DOCKER_CONFIG=$(mktemp -d)
runtime_changed=0
activated=0
rollback_started=0
phase() { printf '[%s] %s\n' "$(date -u +%FT%TZ)" "$1"; }
finish() {
  local code=$?
  trap - EXIT TERM INT
  if (( code != 0 && runtime_changed && ! activated && ! rollback_started )); then
    phase "Activation interrupted; restoring previous images"
    rollback || echo 'Rollback failed; inspect the durable activation log.' >&2
  fi
  rm -rf -- "$DOCKER_CONFIG"
  exit "$code"
}
trap finish EXIT
trap 'exit 143' TERM
trap 'exit 130' INT
# SSH sessions can omit the directory containing a system-wide or Snap CLI.
export PATH="$PATH:/usr/local/bin:/usr/bin:/snap/bin"
prepare_docker() {
  local packages=()
  if ! command -v docker >/dev/null; then
    packages+=(docker.io)
  fi
  if ! docker compose version >/dev/null 2>&1; then
    if [[ $(dpkg-query -W -f='${Status}' docker-ce-cli 2>/dev/null) == 'install ok installed' ]]; then
      packages+=(docker-compose-plugin)
    else
      packages+=(docker-compose-v2)
    fi
  fi
  if (( ${#packages[@]} )); then
    (
      . /etc/os-release
      [[ "$ID" == ubuntu ]] || { echo 'Install Docker Engine and the Compose plugin on the VPS.' >&2; exit 1; }
      umask 022
      echo "Installing missing Docker packages: ${packages[*]}"
      sudo -n apt-get -o DPkg::Lock::Timeout=120 update
      sudo -n env DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=120 --no-remove -y install "${packages[@]}"
    )
  fi
  local binary
  binary=$(command -v docker)
  docker_cli=("$binary" --config "$DOCKER_CONFIG")
  if ! "${docker_cli[@]}" info >/dev/null 2>&1; then
    docker_cli=(sudo -n "$binary" --config "$DOCKER_CONFIG")
    if ! "${docker_cli[@]}" info >/dev/null 2>&1; then
      sudo -n systemctl start docker
      "${docker_cli[@]}" info >/dev/null
    fi
  fi
  "${docker_cli[@]}" compose version
}
# Preserve the registry token on stdin until Docker consumes it.
phase "Preparing Docker and registry authentication"
prepare_docker </dev/null
"${docker_cli[@]}" login ghcr.io -u "$actor" --password-stdin >/dev/null
target="$root/releases/$release"
mv -T "$incoming" "$target"
previous=$(readlink -e "$root/current" || true)
stack() {
  local directory=$1
  shift
  "${docker_cli[@]}" compose -p moonarch-production --env-file "$settings" --env-file "$directory/images.env" -f "$directory/compose.yaml" "$@"
}
public_session() {
  local origin
  origin=$(sed -n 's/^PUBLIC_URL=//p' "$1/images.env")
  # Allow time for Caddy to obtain the first certificate and verify the Cloudflare route.
  curl -fsS --retry 18 --retry-all-errors --retry-delay 5 --retry-max-time 120 \
    --connect-timeout 5 --max-time 10 "$origin/api/auth/session" -o "$DOCKER_CONFIG/session.json" &&
    python3 - "$origin" "$DOCKER_CONFIG/session.json" <<'PY'
import json
import sys

with open(sys.argv[2]) as stream:
    session = json.load(stream)
configured = session.get("configured")
if session.get("authenticated") is not False or not isinstance(configured, bool):
    sys.exit("Expected an anonymous Moonarch session")
if configured and session.get("loginURL") != sys.argv[1] + "/api/auth/google":
    sys.exit("Unexpected Google login origin")
PY
}
healthy() {
  # Initialize the API-owned control volume before the read-only web mount.
  if ! stack "$1" up -d --wait --wait-timeout 180 db api; then
    stack "$1" logs --no-color --tail=40 api | grep -F 'API stopped' >&2 || true
    return 1
  fi
  stack "$1" up -d --wait --wait-timeout 180 &&
    curl -fsS --max-time 10 http://127.0.0.1:8180/readyz >/dev/null &&
    curl -fsS --max-time 10 http://127.0.0.1:3100/api/auth/session >/dev/null || return 1
  # A rollback can select a release that predates public ingress.
  if grep -q '^PUBLIC_URL=' "$1/images.env"; then
    public_session "$1"
  fi
}
stack "$target" config --quiet
previous_operator=''
if [[ -f "$previous/images.env" ]]; then
  # Read only the operator identity from the old release's configuration.
  previous_operator=$(stack "$previous" config --format json | python3 -c \
    'import json,sys; print(json.load(sys.stdin)["services"]["api"]["environment"].get("MOONARCH_GOOGLE_OPERATOR_EMAIL", "").strip().lower())')
fi
preserve_operator() {
  [[ -n "$previous_operator" ]] || return 0
  stack "$target" exec -T db psql -X -v ON_ERROR_STOP=1 -v owner="$previous_operator" -U moonarch -d moonarch <<'SQL'
INSERT INTO local_google_operator (pending_email) VALUES (:'owner') ON CONFLICT (singleton) DO NOTHING;
SQL
}
phase "Pulling verified release images"
stack "$target" pull
# Use the target image's startup validator before recreating a running API.
stack "$target" run --rm --no-deps -T api check-google-config
# Start an existing stopped database too. A failed backup aborts before migrations.
stack "$target" up -d --wait --wait-timeout 90 db
backup="$root/backups/$release.dump"
phase "Backing up the existing database"
stack "$target" exec -T db pg_dump -U moonarch -d moonarch -Fc > "$backup.partial"
stack "$target" exec -T db pg_restore --list < "$backup.partial" >/dev/null
mv "$backup.partial" "$backup"
# A research export holds a snapshot read lock for its entire transaction.
# Check the target's embedded migrations before replacing any running service.
phase "Checking database migration state"
schema=$(stack "$target" run --rm --no-deps -T api schema-status)
case "$schema" in
  current|pending) ;;
  *) echo "Unexpected API schema status" >&2; exit 1 ;;
esac
apply_pending_migrations() {
  [[ "$schema" == pending ]] || return 0
  local research_ids research_ips=''
  local -a readers
  research_ids=$(stack "$target" ps --status running -q research) || return 1
  if [[ -n "$research_ids" ]]; then
    mapfile -t readers <<< "$research_ids"
    research_ips=$("${docker_cli[@]}" inspect --format '{{range .NetworkSettings.Networks}}{{println .IPAddress}}{{end}}' "${readers[@]}") || return 1
  fi
  echo "Draining database readers and applying pending migrations before starting the API"
  stack "$target" stop research research-observer api || return 1
  if [[ -n "$research_ips" ]]; then
    # PostgreSQL can stay in ClientWrite after its Docker peer is gone.
    # Only close snapshot exports from the research containers just stopped.
    stack "$target" exec -T db psql -X -v ON_ERROR_STOP=1 -v research_ips="$research_ips" -U moonarch -d moonarch <<'SQL' || return 1
SELECT pg_terminate_backend(a.pid, 5000) AS closed_disconnected_export
FROM pg_stat_activity a
WHERE a.datname=current_database() AND a.usename=current_user AND a.backend_type='client backend'
  AND host(a.client_addr)=ANY(string_to_array(:'research_ips', E'\n'))
  AND a.state='active' AND a.backend_xid IS NULL
  AND ltrim(a.query) LIKE 'SELECT p.id,p.discovery,m.observed_at,m.payload,p.report,p.evidence - %'
  AND EXISTS (SELECT 1 FROM pg_locks l WHERE l.pid=a.pid AND l.granted AND l.mode='AccessShareLock'
              AND l.relation=to_regclass('token_security_snapshots'));
SQL
  fi
  stack "$target" run --rm --no-deps -T api migrate
}
rollback() {
  rollback_started=1
  # A pre-domain release has no ingress service to replace the failed one.
  if [[ ! -f "$previous/images.env" ]] || ! stack "$previous" config --services | grep -Fx ingress >/dev/null; then
    stack "$target" rm --stop --force ingress
  fi
  if [[ -f "$previous/images.env" ]]; then
    echo "Release failed. Reapplying previous images using the existing database." >&2
    healthy "$previous" || { echo "Rollback health check failed. Backup: $backup" >&2; return 1; }
  else
    stack "$target" stop web research research-observer api
  fi
}
phase "Applying migrations and verifying the target services"
runtime_changed=1
if ! apply_pending_migrations || ! healthy "$target" || ! preserve_operator; then
  rollback
  exit 1
fi
ln -s "$target" "$root/current.$release"
mv -Tf "$root/current.$release" "$root/current"
activated=1
echo "Activated $release"
phase "Installing trade diagnostics and retaining rollback images"
bash "$target/trade-log.sh" --install
# The deploy lock still covers the active container, release history and cleanup.
research_container=$(stack "$target" ps -q research)
python3 "$target/retain-research-images.py" "$target" "$previous" "$research_container" "${docker_cli[@]}"
df -hP "$root"
phase "Release activation completed"
