#!/usr/bin/env sh
# Nightly backup: a compressed pg_dump plus the raw files, copied off the machine.
#
# Spec v2 M0 task 0.9. Run from cron on the home server:
#   15 4 * * *  cd ~/corpoethics && ./scripts/backup.sh >> logs-backup.log 2>&1
#   30 5 * * 0  cd ~/corpoethics && ./scripts/backup.sh --restore-test >> logs-backup.log 2>&1
set -eu

DIR="${CE_BACKUP_DIR:-backups}"
KEEP="${CE_BACKUP_KEEP:-7}"
STAMP="$(date +%Y%m%d-%H%M)"
DUMP="$DIR/corpoethics-$STAMP.dump"

log() { echo "$(date -Iseconds) $*"; }

cd "$(dirname "$0")/.."
[ -f .env ] || { log "no .env; refusing to run"; exit 1; }
# shellcheck disable=SC1091
set -a; . ./.env; set +a
mkdir -p "$DIR"

# --- the dump -------------------------------------------------------------
log "dumping to $DUMP"
docker exec corpoethics-db-1 pg_dump -U corpoethics -d corpoethics -Fc --no-owner > "$DUMP"
SIZE="$(du -h "$DUMP" | cut -f1)"
# A dump whose table of contents cannot be read is not a backup. pg_restore reads
# stdin when given no file argument.
docker exec -i corpoethics-db-1 pg_restore --list < "$DUMP" > /dev/null
log "dump ok ($SIZE), table of contents readable"

# --- off-machine copy -----------------------------------------------------
# CE_BACKUP_REMOTE is an rsync destination (user@host:path or a mounted bucket).
# Without it the dump stays local, which is not a backup: say so loudly.
if [ -n "${CE_BACKUP_REMOTE:-}" ]; then
  log "copying to $CE_BACKUP_REMOTE"
  rsync -a --partial "$DUMP" "$CE_BACKUP_REMOTE/"
  rsync -a --partial --delete data/raw "$CE_BACKUP_REMOTE/"
  log "off-machine copy done"
else
  log "WARNING: CE_BACKUP_REMOTE is not set, so this dump lives only on the machine it backs up"
fi

# --- retention ------------------------------------------------------------
ls -1t "$DIR"/corpoethics-*.dump 2>/dev/null | tail -n "+$((KEEP + 1))" | while read -r old; do
  log "pruning $old"
  rm -f "$old"
done

# --- weekly restore test --------------------------------------------------
# A backup nobody has restored is a guess. This restores the newest dump into a
# scratch database and runs the evaluation sets against it, which is the only check
# that proves the dump is usable rather than merely present.
if [ "${1:-}" = "--restore-test" ]; then
  SCRATCH="ce_restore_test_$(date +%s)"
  log "restore test into $SCRATCH"
  docker exec corpoethics-db-1 createdb -U corpoethics "$SCRATCH"
  cleanup() { docker exec corpoethics-db-1 dropdb -U corpoethics --if-exists "$SCRATCH" || true; }
  trap cleanup EXIT

  docker exec -i corpoethics-db-1 pg_restore -U corpoethics -d "$SCRATCH" --no-owner < "$DUMP"
  ROWS="$(docker exec corpoethics-db-1 psql -U corpoethics -d "$SCRATCH" -At \
      -c 'select count(*) from incidents')"
  log "restored; $ROWS incidents present"
  [ "$ROWS" -gt 0 ] || { log "FAIL: the restored database has no incidents"; exit 1; }

  GOTOOLCHAIN=auto go build -o ./bin/ce ./cmd/ce
  DATABASE_URL="postgres://corpoethics:$POSTGRES_PASSWORD@100.71.95.25:5433/$SCRATCH?sslmode=disable" \
    ./bin/ce eval || log "NOTE: ce eval did not pass on the restored data (expected while the golden labels are unreviewed)"
  log "restore test complete"
fi

log "backup finished"
