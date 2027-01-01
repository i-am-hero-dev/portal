#!/bin/sh
# Removes the run's containers, network and volumes; nothing left is fine.
set -eu
export IAMHERO_BIND="${IAMHERO_VM_HOST:-127.0.0.1}"
docker compose -f "$IAMHERO_RECIPE/compose.yml" -p "$IAMHERO_RUN" down -v --remove-orphans
