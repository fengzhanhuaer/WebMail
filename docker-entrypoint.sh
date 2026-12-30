#!/bin/sh
set -e

DATA_DIR="${DATA_DIR:-/data}"
PUID="${PUID:-10001}"
PGID="${PGID:-10001}"

if [ "$(id -u)" = "0" ]; then
  mkdir -p "${DATA_DIR}"
  chown -R "${PUID}:${PGID}" "${DATA_DIR}"
  exec su-exec "${PUID}:${PGID}" /app/webmail "$@"
fi

exec /app/webmail "$@"
