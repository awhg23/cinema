#!/usr/bin/env bash
# Idempotent installer for the Double Cinema service.
# Usage: sudo deploy/install.sh [path-to-binary] [server-name]
set -euo pipefail

BINARY_SRC="${1:-bin/cinema}"
SERVER_NAME="${2:-cinema.example.com}"
APP_USER="cinema"
APP_HOME="/var/lib/cinema"
CONF_DIR="/etc/cinema"
BIN_DST="/usr/local/bin/cinema"

log() { printf '\033[1m==>\033[0m %s\n' "$*"; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

[ "$(id -u)" -eq 0 ] || die "please run as root (sudo)"
[ -f "$BINARY_SRC" ] || die "binary not found: $BINARY_SRC (run 'make build' first)"
command -v systemctl >/dev/null || die "systemd is required"
command -v nginx >/dev/null || log "warning: nginx not installed yet; installing config anyway"
command -v sqlite3 >/dev/null || log "warning: sqlite3 CLI missing; backups need it (apt install sqlite3)"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

log "creating system user and directories"
if ! id -u "$APP_USER" >/dev/null 2>&1; then
    useradd --system --home "$APP_HOME" --shell /usr/sbin/nologin "$APP_USER"
fi
install -d -o "$APP_USER" -g "$APP_USER" -m 0750 "$APP_HOME"
install -d -m 0750 "$CONF_DIR"
install -d -o root -g root -m 0750 /var/backups/cinema

log "installing binary and backup script"
install -o root -g root -m 0755 "$BINARY_SRC" "$BIN_DST"
install -o root -g root -m 0755 "$SCRIPT_DIR/cinema-backup.sh" /usr/local/bin/cinema-backup

log "installing configuration (existing file is kept)"
if [ ! -f "$CONF_DIR/cinema.env" ]; then
    install -o root -g "$APP_USER" -m 0640 "$SCRIPT_DIR/cinema.env.example" "$CONF_DIR/cinema.env"
    sed -i "s#^CINEMA_BASE_URL=.*#CINEMA_BASE_URL=https://$SERVER_NAME#" "$CONF_DIR/cinema.env"
else
    log "keeping $CONF_DIR/cinema.env"
fi

log "installing systemd units"
install -o root -g root -m 0644 "$SCRIPT_DIR/cinema.service" /etc/systemd/system/cinema.service
install -o root -g root -m 0644 "$SCRIPT_DIR/cinema-backup.service" /etc/systemd/system/cinema-backup.service
install -o root -g root -m 0644 "$SCRIPT_DIR/cinema-backup.timer" /etc/systemd/system/cinema-backup.timer
systemctl daemon-reload

if command -v nginx >/dev/null; then
    log "installing nginx site"
    if [ -f "/etc/nginx/sites-available/cinema" ]; then
        log "keeping existing /etc/nginx/sites-available/cinema"
    else
        install -o root -g root -m 0644 "$SCRIPT_DIR/nginx.conf" /etc/nginx/sites-available/cinema
        sed -i "s/cinema\.example\.com/$SERVER_NAME/g" /etc/nginx/sites-available/cinema
        ln -sfn /etc/nginx/sites-available/cinema /etc/nginx/sites-enabled/cinema
        nginx -t
    fi
fi

log "enabling units"
systemctl enable --now cinema.service
systemctl enable --now cinema-backup.timer

cat <<EOF

Installed.

  1. edit $CONF_DIR/cinema.env (set CINEMA_TMDB_API_KEY, verify paths/base URL)
  2. point DNS / obtain TLS:  certbot --nginx -d $SERVER_NAME
  3. restart after config changes:  systemctl restart cinema
  4. health check:  curl -fsS http://127.0.0.1:8080/healthz
  5. logs:  journalctl -u cinema -f
EOF
