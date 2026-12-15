#!/usr/bin/env bash
# Nightly backup of the SQLite database and the poster directory.
# Installed as /usr/local/bin/cinema-backup and triggered by
# cinema-backup.timer. Uses sqlite3's online backup API, which is safe to run
# while the service is live (WAL mode).
set -euo pipefail

DATA_DIR="${DATA_DIR:-/var/lib/cinema}"
BACKUP_DIR="${BACKUP_DIR:-/var/backups/cinema}"
RETENTION_DAYS="${RETENTION_DAYS:-14}"
DB_PATH="${DB_PATH:-$DATA_DIR/cinema.db}"
MEDIA_DIR="${MEDIA_DIR:-$DATA_DIR/media}"

STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
DB_OUT="$BACKUP_DIR/cinema-$STAMP.db"
MEDIA_OUT="$BACKUP_DIR/media-$STAMP.tar.gz"

log() { printf '%s cinema-backup: %s\n' "$(date -u +%FT%TZ)" "$*"; }

cleanup_partial() {
    rm -f "$DB_OUT" "$MEDIA_OUT" "$BACKUP_DIR/cinema-$STAMP.sha256"
}
trap cleanup_partial ERR

command -v sqlite3 >/dev/null || { log "sqlite3 not installed"; exit 1; }
[ -f "$DB_PATH" ] || { log "database not found: $DB_PATH"; exit 1; }

mkdir -p "$BACKUP_DIR"
chmod 0750 "$BACKUP_DIR"

log "snapshot database -> $DB_OUT"
sqlite3 "$DB_PATH" ".timeout 10000" ".backup '$DB_OUT'"
sqlite3 "$DB_OUT" "PRAGMA integrity_check;" | grep -qx ok || {
    log "integrity check failed"
    exit 1
}

if [ -d "$MEDIA_DIR" ]; then
    log "archive posters -> $MEDIA_OUT"
    tar -C "$DATA_DIR" -czf "$MEDIA_OUT.tmp" "$(basename "$MEDIA_DIR")"
    mv "$MEDIA_OUT.tmp" "$MEDIA_OUT"
fi

( cd "$BACKUP_DIR" && sha256sum "$(basename "$DB_OUT")" > "cinema-$STAMP.sha256" )
[ -f "$MEDIA_OUT" ] && ( cd "$BACKUP_DIR" && sha256sum "$(basename "$MEDIA_OUT")" >> "cinema-$STAMP.sha256" )

log "pruning backups older than ${RETENTION_DAYS}d"
find "$BACKUP_DIR" -maxdepth 1 -type f -mtime "+$RETENTION_DAYS" -delete

log "done: $(du -sh "$BACKUP_DIR" | cut -f1) total"
