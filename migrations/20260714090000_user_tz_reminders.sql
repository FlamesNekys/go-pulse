-- users: предпочтения напоминаний бота (per-user timezone + время пинка + тихие часы).
-- Форматы согласованы с веб-D1 (server/db/schema.ts): timezone — IANA-строка,
-- тихие часы — "HH:MM" локального времени. nudge_hour NULL => глобальный дефолт.
-- Modify "users" table
ALTER TABLE "users" ADD COLUMN "timezone" text NULL DEFAULT 'Etc/UTC', ADD COLUMN "nudge_hour" bigint NULL, ADD COLUMN "quiet_from" text NULL DEFAULT '23:00', ADD COLUMN "quiet_to" text NULL DEFAULT '07:00';
