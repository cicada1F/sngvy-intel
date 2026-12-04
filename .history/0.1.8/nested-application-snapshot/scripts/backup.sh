#!/usr/bin/env sh
set -eu
DB_PATH="${1:-./data/sngvy-intel.db}"
DEST_DIR="${2:-./backups}"
mkdir -p "$DEST_DIR"
if [ ! -f "$DB_PATH" ]; then
  echo "SQLite database not found: $DB_PATH" >&2
  exit 1
fi
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
# SQLite online backup through the sqlite3 CLI; install sqlite3 on the host first.
command -v sqlite3 >/dev/null 2>&1 || { echo "sqlite3 CLI is required" >&2; exit 1; }
sqlite3 "$DB_PATH" ".backup '$DEST_DIR/sngvy-intel-$STAMP.db'"
sqlite3 "$DEST_DIR/sngvy-intel-$STAMP.db" 'PRAGMA integrity_check;' | grep -qx 'ok'
echo "Backup verified: $DEST_DIR/sngvy-intel-$STAMP.db"
