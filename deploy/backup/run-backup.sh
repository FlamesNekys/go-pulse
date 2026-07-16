#!/bin/sh
# Обёртка для cron: подгружает env контейнера и запускает backup.sh.
. /etc/backup.env 2>/dev/null || true
exec /usr/local/bin/backup.sh
