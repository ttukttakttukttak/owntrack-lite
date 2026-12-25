#!/bin/sh
set -eu

DATA_DIR="${DATA_DIR:-/data}"
TARGET_UID="${PUID:-}"
TARGET_GID="${PGID:-}"

if [ "$(id -u)" -eq 0 ]; then
  if [ -z "$TARGET_UID" ] || [ -z "$TARGET_GID" ]; then
    if [ -d "$DATA_DIR" ]; then
      DETECTED_UID="$(stat -c '%u' "$DATA_DIR" 2>/dev/null || echo 0)"
      DETECTED_GID="$(stat -c '%g' "$DATA_DIR" 2>/dev/null || echo 0)"
      if [ "$DETECTED_UID" != "0" ]; then
        TARGET_UID="$DETECTED_UID"
        TARGET_GID="$DETECTED_GID"
      fi
    fi
  fi

  TARGET_UID="${TARGET_UID:-10001}"
  TARGET_GID="${TARGET_GID:-10001}"

  mkdir -p "$DATA_DIR"

  # Test actual file creation (works reliably on Synology Btrfs/SMB ACLs, unlike POSIX `test -w`)
  if ! su-exec "${TARGET_UID}:${TARGET_GID}" sh -c "touch \"$DATA_DIR/.write_test\" && rm -f \"$DATA_DIR/.write_test\"" 2>/dev/null; then
    chown -R "${TARGET_UID}:${TARGET_GID}" "$DATA_DIR" 2>/dev/null || true
    chmod u+rwx "$DATA_DIR" 2>/dev/null || true
    if [ -f "$DATA_DIR/owntrack.db" ]; then
      chmod u+rw "$DATA_DIR/owntrack.db" 2>/dev/null || true
    fi
  fi

  exec su-exec "${TARGET_UID}:${TARGET_GID}" /app/owntrack-lite "$@"
fi

exec /app/owntrack-lite "$@"
