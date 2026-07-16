# Бэкап-сайдкар: pg_dump по расписанию → Cloudflare R2 (+ опц. Hetzner Storage
# Box), с ротацией. Лёгкий alpine + postgresql16-client + rclone + openssh.
FROM alpine:3.20

RUN apk add --no-cache \
      bash \
      postgresql16-client \
      rclone \
      openssh-client \
      rsync \
      tzdata \
      coreutils

COPY backup.sh restore.sh run-backup.sh entrypoint.sh /usr/local/bin/
RUN chmod +x /usr/local/bin/backup.sh /usr/local/bin/restore.sh \
             /usr/local/bin/run-backup.sh /usr/local/bin/entrypoint.sh

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
