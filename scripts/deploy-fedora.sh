#!/usr/bin/env sh
# Sync the working tree to the home server.
#
# --delete is deliberate: a stale file left behind on the server is worse than a
# slow sync. But it once removed fedora:~/corpoethics/.env, which held the only copy
# of the Postgres password and the admin token. Everything that lives only on the
# server is excluded here, and this script is the only sanctioned way to sync.
set -eu

HOST="${CE_DEPLOY_HOST:-fedora}"
DEST="${CE_DEPLOY_PATH:-corpoethics}"

# Server-only state. Add to this list, never remove from it.
EXCLUDES="
--exclude=.git
--exclude=.env
--exclude=.env.bak.*
--exclude=.envrc.local
--exclude=data
--exclude=logs-*.log
--exclude=bin
--exclude=node_modules
--exclude=web/node_modules
--exclude=web/.svelte-kit
--exclude=web/build
--exclude=web/test-results
--exclude=web/playwright-report
"

# Refuse to run if the server has no .env: that means a previous sync already ate it,
# and overwriting the tree again would bury the evidence.
if ! ssh "$HOST" "test -f $DEST/.env"; then
  echo "refusing to sync: $HOST:$DEST/.env is missing." >&2
  echo "Restore it first. POSTGRES_PASSWORD is recoverable from .envrc.local;" >&2
  echo "ADMIN_TOKEN from 'docker inspect corpoethics-api-1'." >&2
  exit 1
fi

echo "syncing to $HOST:$DEST/"
# shellcheck disable=SC2086
rsync -a --delete $EXCLUDES ./ "$HOST:$DEST/"
ssh "$HOST" "cd $DEST && GOTOOLCHAIN=auto go build ./... && echo 'build ok'"
