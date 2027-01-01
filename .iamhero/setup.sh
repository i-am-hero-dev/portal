#!/bin/sh
# Brings up the run's test MongoDB and Redis and tells the agent where they
# are in $IAMHERO_FOLDER/.env.test. Idempotent: a second up is a no-op.
# An agent run (sandbox VM) sets IAMHERO_VM_HOST: the databases then listen on
# the host's address on the container network and are listed in
# $IAMHERO_FORWARDS, so the runner forwards them to the agent (HERO-203).
set -eu
export IAMHERO_BIND="${IAMHERO_VM_HOST:-127.0.0.1}"
if [ -L "$IAMHERO_FOLDER" ] || [ ! -d "$IAMHERO_FOLDER" ]; then
	echo "run folder $IAMHERO_FOLDER is not a plain folder" >&2
	exit 1
fi
docker compose -f "$IAMHERO_RECIPE/compose.yml" -p "$IAMHERO_RUN" up -d --wait
mongo=$(docker compose -f "$IAMHERO_RECIPE/compose.yml" -p "$IAMHERO_RUN" port mongo 27017)
redis=$(docker compose -f "$IAMHERO_RECIPE/compose.yml" -p "$IAMHERO_RUN" port redis 6379)
# Docker publishes no port when it cannot bind $IAMHERO_BIND (for an agent
# run: the container network bridge is down) and `port` then prints ":0".
case "$mongo$redis" in
*":0"*) echo "test services got no port on $IAMHERO_BIND (mongo=$mongo redis=$redis): is the container network up?" >&2; exit 1 ;;
esac
# The run folder is reused by later runs of the task and the agent can
# write it: never follow a symlink it left (HERO-163 review). Write a new
# file next to it and rename it over whatever is there; mv replaces a
# symlink itself, not its target.
tmp=$(mktemp "$IAMHERO_FOLDER/.env.test.XXXXXX")
if [ -n "${IAMHERO_VM_HOST:-}" ]; then
	# Agent run: the VM reaches the services only through the gateway's
	# forwards, whose address the runner gives the agent as SANDBOX_FWD_*
	# (HERO-203 review); the host addresses would not work there.
	cat > "$tmp" <<'ENV'
MONGODB_URI=mongodb://${SANDBOX_FWD_MONGO}
REDIS_ADDR=${SANDBOX_FWD_REDIS}
ENV
else
	cat > "$tmp" <<ENV
MONGODB_URI=mongodb://$mongo
REDIS_ADDR=$redis
ENV
fi
mv -f "$tmp" "$IAMHERO_FOLDER/.env.test"
if [ -n "${IAMHERO_FORWARDS:-}" ]; then
	# One line per service, appended: several repos of one run each add
	# theirs (HERO-203 review). The file is the runner's, not the agent's.
	printf 'mongo=%s\nredis=%s\n' "$mongo" "$redis" >> "$IAMHERO_FORWARDS"
fi
