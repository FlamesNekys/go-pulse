#!/usr/bin/env bash
# migrate-all.sh — одна команда для миграций ОБОИХ проектов Pulse.
#   back  = Go/Postgres через Atlas (migrations/, источник — GORM-теги)
#   front = Nuxt/D1(SQLite) через `nuxt db` (@nuxthub/core, drizzle)
#
# Запуск (из репо pulse-go): `make migrate-all`, `make migrate-all-status`,
# либо напрямую: `scripts/migrate-all.sh <apply|status|generate> [all|back|front]`.
set -euo pipefail

# --- расположение репозиториев -----------------------------------------------
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BACK_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"                 # pulse-go
FRONT_DIR="$(cd "${PULSE_FRONT_DIR:-$BACK_DIR/../pulse}" 2>/dev/null && pwd || true)"

# --- параметры ----------------------------------------------------------------
CMD="${1:-help}"
TARGET="${2:-all}"
NAME="${NAME:-}"                                          # имя миграции для generate
PG_DSN="${PULSE_PG_DSN:-postgres://pulse:pulse@localhost:5432/pulse?sslmode=disable}"

c_green='\033[32m'; c_yellow='\033[33m'; c_red='\033[31m'; c_dim='\033[2m'; c_off='\033[0m'
say()  { printf "${c_green}▸ %s${c_off}\n" "$*"; }
warn() { printf "${c_yellow}! %s${c_off}\n" "$*"; }
die()  { printf "${c_red}✗ %s${c_off}\n" "$*" >&2; exit 1; }

need() { command -v "$1" >/dev/null 2>&1 || die "не найдена команда '$1' ($2)"; }

want_back()  { [ "$TARGET" = "all" ] || [ "$TARGET" = "back" ]; }
want_front() { [ "$TARGET" = "all" ] || [ "$TARGET" = "front" ]; }

check_front_dir() {
  [ -n "$FRONT_DIR" ] && [ -f "$FRONT_DIR/package.json" ] \
    || die "фронт не найден. Задай PULSE_FRONT_DIR (сейчас: ${PULSE_FRONT_DIR:-../pulse})"
}

# --- backend (Atlas) ----------------------------------------------------------
back_apply()    { need atlas "https://atlasgo.io"; say "back · atlas migrate apply"; ( cd "$BACK_DIR" && atlas migrate apply --env local --url "$PG_DSN" ); }
back_status()   { need atlas "https://atlasgo.io"; say "back · atlas migrate status"; ( cd "$BACK_DIR" && atlas migrate status --env local --url "$PG_DSN" ); }
back_generate() {
  need atlas "https://atlasgo.io"; need docker "нужен для dev-БД Atlas"
  [ -n "$NAME" ] || die "для generate задай NAME=<имя_миграции>"
  say "back · atlas migrate diff $NAME"
  ( cd "$BACK_DIR" && atlas migrate diff "$NAME" --env local )
}

# --- frontend (nuxt db) -------------------------------------------------------
front_apply()    { check_front_dir; need pnpm "corepack enable"; say "front · nuxt db migrate"; ( cd "$FRONT_DIR" && pnpm db:migrate ); }
front_generate() {
  check_front_dir; need pnpm "corepack enable"; say "front · nuxt db generate"
  ( cd "$FRONT_DIR" && if [ -n "$NAME" ]; then pnpm db:generate --name "$NAME"; else pnpm db:generate; fi )
}
front_status() {
  check_front_dir; say "front · миграции D1 (файлы vs журнал)"
  local dir="$FRONT_DIR/server/db/migrations/sqlite"
  if [ -d "$dir" ]; then
    ls -1 "$dir"/*.sql 2>/dev/null | sed 's#.*/#  #' || warn "нет .sql в $dir"
    printf "${c_dim}  (nuxt db migrate идемпотентен и применяет только новые; на deploy — авто)${c_off}\n"
  else
    warn "каталог миграций не найден: $dir"
  fi
}

case "$CMD" in
  apply)
    want_back  && back_apply
    want_front && front_apply
    say "готово: apply ($TARGET)"
    ;;
  status)
    want_back  && back_status
    want_front && front_status
    ;;
  generate|diff)
    want_back  && back_generate
    want_front && front_generate
    say "готово: generate ($TARGET). Проверь diff и закоммить новые файлы миграций."
    ;;
  help|*)
    cat <<EOF
migrate-all — миграции обоих проектов Pulse одной командой.

  scripts/migrate-all.sh <command> [target]

command:
  apply       применить все НОВЫЕ миграции (back: Atlas, front: nuxt db migrate)
  status      показать статус миграций обоих
  generate    сгенерировать новую миграцию из схемы (NAME=<имя> обязательно для back)

target (по умолчанию all):
  all | back | front

env:
  PULSE_FRONT_DIR   путь к фронту (default: ../pulse)
  PULSE_PG_DSN      DSN Postgres для Atlas (back)
  NAME              имя миграции (для generate)

примеры:
  NAME=add_streak_col scripts/migrate-all.sh generate
  PULSE_PG_DSN="\$PROD_DSN" scripts/migrate-all.sh apply
  scripts/migrate-all.sh status front
EOF
    ;;
esac
