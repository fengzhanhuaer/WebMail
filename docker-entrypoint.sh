#!/bin/sh
set -e

DATA_DIR="${DATA_DIR:-/data}"
PUID="${PUID:-10001}"
PGID="${PGID:-10001}"

IMG_BIN="/app/webmail"
PERSIST_BIN="${DATA_DIR}/bin/webmail"
RUN_BIN="${IMG_BIN}"

if [ -x "${PERSIST_BIN}" ]; then
  PERSIST_TIME=$("${PERSIST_BIN}" --build-time 2>/dev/null || echo "")
  IMG_TIME=$("${IMG_BIN}" --build-time 2>/dev/null || echo "")
  if [ -n "${PERSIST_TIME}" ] && [ "${PERSIST_TIME}" != "unknown" ]; then
    if [ -z "${IMG_TIME}" ] || [ "${IMG_TIME}" = "unknown" ]; then
      RUN_BIN="${PERSIST_BIN}"
    else
      OLDER=$(printf '%s\n%s\n' "${PERSIST_TIME}" "${IMG_TIME}" | sort | head -n 1)
      if [ "${OLDER}" = "${IMG_TIME}" ]; then
        RUN_BIN="${PERSIST_BIN}"
      fi
    fi
  fi
fi

if [ "$(id -u)" = "0" ]; then
  mkdir -p "${DATA_DIR}" "${DATA_DIR}/bin"
  chown -R "${PUID}:${PGID}" "${DATA_DIR}"
  exec su-exec "${PUID}:${PGID}" "${RUN_BIN}" "$@"
fi

exec "${RUN_BIN}" "$@"
