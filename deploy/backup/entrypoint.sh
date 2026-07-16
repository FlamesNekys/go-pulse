#!/usr/bin/env bash
# entrypoint бэкап-контейнера: ставит cron из BACKUP_CRON и держит crond в
# foreground. crond не наследует env контейнера — сохраняем его в файл, который
# cron-задача подхватит через run-backup.sh.
set -euo pipefail

mkdir -p /var/log /etc/crontabs
: > /var/log/backup.log

# env для cron (только нужные префиксы; секреты не логируем)
printenv | grep -E '^(PULSE_|R2_|SB_|BACKUP_|POSTGRES_|TZ)=' | sed 's/^/export /' > /etc/backup.env
chmod 600 /etc/backup.env

CRON="${BACKUP_CRON:-0 3 * * *}"
echo "$CRON /usr/local/bin/run-backup.sh >> /var/log/backup.log 2>&1" > /etc/crontabs/root

echo "backup: расписание '$CRON' | R2=${R2_ENABLED:-false} | StorageBox=${SB_ENABLED:-false} | retention=${BACKUP_RETENTION_DAYS:-14}d"

# Прогон при старте — сразу проверяем, что дамп/выгрузка настроены (не валим контейнер при ошибке).
( /usr/local/bin/run-backup.sh || echo "backup: стартовый прогон с ошибкой — см. /var/log/backup.log" ) &

crond -b -l 2 -c /etc/crontabs
exec tail -F /var/log/backup.log
