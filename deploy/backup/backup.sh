#!/usr/bin/env bash
# backup.sh — дамп Postgres (канон Pulse) → локальный /backups, затем offsite в
# Cloudflare R2 и/или Hetzner Storage Box, с ротацией по BACKUP_RETENTION_DAYS.
#
# Backup-скоуп: ТОЛЬКО Postgres (единственный источник истины). Redis (кэш/
# идемпотентность/стрики) и Kafka (транспорт событий) — восстановимы, не бэкапим.
set -euo pipefail

log() { printf '%s  %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*"; }
die() { log "ОШИБКА: $*"; exit 1; }

: "${PULSE_PG_DSN:?PULSE_PG_DSN не задан}"
DIR="${BACKUP_DIR:-/backups}"
RETENTION="${BACKUP_RETENTION_DAYS:-14}"
STAMP="$(date -u +%Y%m%d-%H%M%S)"
FILE="$DIR/pulse-$STAMP.dump"

mkdir -p "$DIR"

# 1) Дамп в custom-формате (-Fc: сжатый, для pg_restore). sslmode=require в DSN.
log "pg_dump → $FILE"
if ! pg_dump "$PULSE_PG_DSN" -Fc -f "$FILE"; then
  rm -f "$FILE"
  die "pg_dump не удался"
fi
SIZE="$(du -h "$FILE" | cut -f1)"
log "дамп готов ($SIZE)"

# Контрольная сумма рядом
sha256sum "$FILE" > "$FILE.sha256" || true

# 2) Offsite → Cloudflare R2 (S3-совместимо, remote через env — без конфиг-файла)
if [ "${R2_ENABLED:-false}" = "true" ]; then
  : "${R2_BUCKET:?R2_BUCKET}"; : "${R2_ENDPOINT:?R2_ENDPOINT}"
  export RCLONE_CONFIG_R2_TYPE=s3
  export RCLONE_CONFIG_R2_PROVIDER=Cloudflare
  export RCLONE_CONFIG_R2_ACCESS_KEY_ID="${R2_ACCESS_KEY_ID:?}"
  export RCLONE_CONFIG_R2_SECRET_ACCESS_KEY="${R2_SECRET_ACCESS_KEY:?}"
  export RCLONE_CONFIG_R2_ENDPOINT="$R2_ENDPOINT"
  export RCLONE_CONFIG_R2_ACL=private
  if rclone copy "$FILE" "r2:$R2_BUCKET/postgres/" && \
     rclone copy "$FILE.sha256" "r2:$R2_BUCKET/postgres/"; then
    log "R2: выгружено в r2:$R2_BUCKET/postgres/"
    rclone delete "r2:$R2_BUCKET/postgres/" --min-age "${RETENTION}d" 2>/dev/null \
      && log "R2: ротация >${RETENTION}d выполнена" || log "R2: ротация пропущена"
  else
    log "R2: ВЫГРУЗКА НЕ УДАЛАСЬ (дамп остался локально)"
  fi
fi

# 3) Offsite → Hetzner Storage Box (rsync/ssh, ключ монтируется в /keys/sb_key)
if [ "${SB_ENABLED:-false}" = "true" ]; then
  : "${SB_HOST:?}"; : "${SB_USER:?}"; : "${SB_PATH:?}"
  SSH="ssh -p ${SB_PORT:-23} -o StrictHostKeyChecking=accept-new -i /keys/sb_key"
  if rsync -az -e "$SSH" "$FILE" "$FILE.sha256" "${SB_USER}@${SB_HOST}:${SB_PATH}/"; then
    log "StorageBox: выгружено в ${SB_HOST}:${SB_PATH}/"
    $SSH "${SB_USER}@${SB_HOST}" "find ${SB_PATH} -name 'pulse-*.dump*' -mtime +${RETENTION} -delete" 2>/dev/null \
      && log "StorageBox: ротация >${RETENTION}d выполнена" || log "StorageBox: ротация пропущена (rsync-only?)"
  else
    log "StorageBox: ВЫГРУЗКА НЕ УДАЛАСЬ"
  fi
fi

# 4) Локальная ротация
find "$DIR" -name 'pulse-*.dump*' -mtime "+${RETENTION}" -delete 2>/dev/null || true
log "локальная ротация >${RETENTION}d выполнена"
log "backup завершён: $FILE"
