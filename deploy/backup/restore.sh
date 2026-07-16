#!/usr/bin/env bash
# restore.sh — восстановление Postgres из дампа backup.sh.
# Использование (внутри backup-контейнера):
#   docker compose --env-file .env.prod -f docker-compose.prod.yml \
#     run --rm backup restore.sh /backups/pulse-YYYYmmdd-HHMMSS.dump
# Скачать из R2 заранее (если нужно):
#   rclone copy r2:$R2_BUCKET/postgres/pulse-...dump /backups/
set -euo pipefail

log() { printf '%s  %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*"; }
: "${PULSE_PG_DSN:?PULSE_PG_DSN не задан}"

FILE="${1:?укажи путь к .dump файлу}"
[ -f "$FILE" ] || { log "файл не найден: $FILE"; exit 1; }

# Проверка контрольной суммы, если есть
if [ -f "$FILE.sha256" ]; then
  ( cd "$(dirname "$FILE")" && sha256sum -c "$(basename "$FILE").sha256" ) \
    && log "checksum OK" || { log "CHECKSUM НЕ СОВПАЛ — прерываю"; exit 1; }
fi

log "ВНИМАНИЕ: восстановление перезапишет данные в целевой БД."
log "Цель (host/db из DSN): $(echo "$PULSE_PG_DSN" | sed -E 's#://[^@]*@#://***@#')"
printf 'Продолжить? [yes/NO]: '
read -r ans
[ "$ans" = "yes" ] || { log "отменено"; exit 1; }

# --clean --if-exists: дропает объекты перед пересозданием; single-transaction:
# либо всё, либо ничего.
log "pg_restore →"
pg_restore --clean --if-exists --no-owner --single-transaction \
  -d "$PULSE_PG_DSN" "$FILE"
log "восстановление завершено."
