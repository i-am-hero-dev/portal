#!/usr/bin/env bash
# Run the Go tests with one MongoDB and one Redis for all packages, each test in
# databases of its own (pkg/dockertool/pool.go). Needs Docker. The exit code is the command's.
#
# with-test-servers.sh <mongodb servers> <redis servers> <command...>
#   Servers for this run, for CI. The command does not wait for them: they come up
#   while Go compiles. A test that asks earlier waits: a server on its way has a
#   file .starting, and then its address or a file .failed. A test that does not
#   get the shared server fails here and says why, it starts none instead. At the end it
#   prints how many containers and databases the run made. TEST_SERVERS_MISSING names a file
#   that gets a line, mongo or redis, for each server that did not start.
# with-test-servers.sh machine <command...>
#   The servers of this machine, for all checkouts and sessions. They are started when
#   they are not there, and stay. Inside another with-test-servers.sh its servers count.
#   A package starts a server of its own only when none answers.
#   With DOCKER_HOST the Docker may be one that removes all of a job at its end (the
#   runner's test jobs, an agent's box): there the servers are only for this run.
set -euo pipefail
# In memory: the Docker of the CI runners is on a slow disk. It deletes nothing past
# its date and lets go of dropped databases soon, as in pkg/dockertool/server.go. Redis: a test has a database number of its
# own, pkg/dockertool/dockerredis knows how many there are.
# As there: without memory the kernel ends a test server first, and never swap.
limits=(--init --oom-score-adj 500)
# TOKEN is random for each server, so that nobody empties another one that got its port:
# the password of the Redis user iamhero, whom another Redis does not know (one without a
# password takes any for its default user), and the host name of MongoDB,
# which its address file has as the second word and pkg/dockertool/dockermongo asks for.
mongo_run=("${limits[@]}" --hostname iamhero-TOKEN --memory 3g --memory-swap 3g --tmpfs /data/db:rw,size=2g --entrypoint timeout mongo:7 -k 10 END docker-entrypoint.sh mongod --wiredTigerCacheSizeGB 0.5 --setParameter ttlMonitorEnabled=false --syncdelay 5 --wiredTigerEngineConfigString "file_manager=(close_idle_time=2,close_scan_interval=1,close_handle_minimum=0)")
redis_run=("${limits[@]}" --memory 256m --memory-swap 256m --tmpfs /data --entrypoint timeout redis:7-alpine -k 10 END docker-entrypoint.sh redis-server --save '' --databases 64 --user iamhero on '>TOKEN' '~*' '&*' +@all)
mongo_ping=(mongosh --quiet --eval 'db.runCommand({ping: 1})')
redis_ping=(redis-cli ping)
mongo_uri='mongodb://127.0.0.1:PORT/?timeoutMS=15000 iamhero-TOKEN' redis_uri=redis://iamhero:TOKEN@127.0.0.1:PORT
# Go keeps the result of a test with the variables it read: shared servers or not, and how
# this file starts them. The folder is another one in each run and is not read that way.
version=$(cksum <"$0" | tr ' ' -)
servers="shared $version"

new_token() { od -An -N16 -tx1 /dev/urandom | tr -d ' \n'; }

# port_of <kind> <container>: the port on this machine.
port_of() {
  local at
  at=$(docker port "$2" "$([ "$1" = mongo ] && echo 27017 || echo 6379)/tcp" 2>/dev/null | head -1)
  [ -n "$at" ] && echo "${at##*:}"
}

# address <kind> <port> <token> <file>: writes where the server answers, whole or not at all.
address() {
  local uri=$1_uri
  uri=${!uri} uri=${uri/PORT/$2}
  { echo "${uri/TOKEN/$3}" >"$4.$$"; } 2>/dev/null && mv "$4.$$" "$4"
}

# reached <kind> <port> <token>: does the server answer there, from outside its container?
# Docker Desktop sometimes gives a port that leads to another container.
reached() (
  if [ "$1" = mongo ]; then # it tells an HTTP client what it is
    command -v curl >/dev/null || return 0
    curl -s -m 5 --noproxy '*' "http://127.0.0.1:$2" 2>/dev/null | grep -q MongoDB
  else
    { exec 3<>"/dev/tcp/127.0.0.1/$2"; } 2>/dev/null || return 1
    printf 'AUTH iamhero %s\r\nPING\r\n' "$3" >&3
    read -r -t 5 knows <&3 && read -r -t 5 answer <&3 || true
    [[ ${knows:-} == +OK* && ${answer:-} == +PONG* ]]
  fi
)

# shared <kind>: the server of the machine answers and its address is written.
#
# A new one has a name of its own first, which nobody looks for. When it was reached it
# gets the shared name: of two sessions at once one does, the other ends its own and takes
# that one. From then on others may be testing on it, and nobody here ends it while it
# runs, whatever this shell can see of it. It ends after a week; docker-sweep.sh ends one of an
# older version of this file sooner, when nobody uses it (use).
#
# Its first name has the process id, by which docker-sweep.sh ends it when this process was
# killed, and its token: a shell in a container can have the same process id.
fresh= # the token of the new one
shared() {
  local kind=$1 name begin id= state= token= port run="$1_run[@]" ping="$1_ping[@]"
  name=iamhero-test-server-$kind-$(id -u)-$version
  run=("${!run}") ping=("${!ping}")
  read -r id state token < <(docker inspect -f '{{.Id}} {{.State.Status}} {{index .Config.Labels "iamhero.test.token"}}' "$name" 2>/dev/null) || true
  if [ "$state" != running ]; then
    [ -z "$id" ] || docker container rm --force "$id" >/dev/null 2>&1 || true
    token=$(new_token) fresh=$token run=("${run[@]/TOKEN/$token}")
    id=$(docker run -d --rm --label iamhero.test-server=1 --label iamhero.test.package=machine --label "iamhero.test.token=$token" --name "$name-new-$$-$token" -p "127.0.0.1::$([ "$kind" = mongo ] && echo 27017 || echo 6379)" "${run[@]/#END/604800}" 2>/dev/null) || { end_fresh; return 1; }
    begin=$SECONDS
    until docker exec "$id" "${ping[@]}" >/dev/null 2>&1; do
      [ $((SECONDS - begin)) -lt 60 ] && docker inspect "$id" >/dev/null 2>&1 || break
      sleep 0.3
    done
  fi
  for _ in 1 2 3 4; do
    if port=$(port_of "$kind" "$id") && reached "$kind" "$port" "$token"; then
      [ -z "$fresh" ] || claim_name "$id" "$name" || return 1
      address "$kind" "$port" "$token" "$dir/1.$kind"
      return
    fi
    sleep 0.5
  done
  [ -n "$fresh" ] || echo "with-test-servers: $name runs and cannot be reached from here; if no session can, end it with: docker stop $name" >&2
  end_fresh
  return 1
}
# claim_name <id> <name>: gives the new server the shared name. Once that is asked for, Docker
# may do it at any later moment, also after the client failed or was interrupted: from then
# on only a refusal lets this shell end the container, else docker-sweep.sh does.
claim_name() {
  local mine=$fresh said
  fresh=
  said=$(docker rename "$1" "$2" 2>&1) && return 0
  case $said in *"already in use"*) fresh=$mine; end_fresh ;; esac
  return 1
}
# end_fresh: ends the container of this start, never one of somebody else that has its name,
# nor its own once it has the shared name: a signal can come before fresh is empty.
end_fresh() {
  [ -z "$fresh" ] || docker ps -aq --filter "label=iamhero.test.token=$fresh" --filter "name=-new-$$-$fresh" | xargs docker container rm --force >/dev/null 2>&1 || true
  fresh=
}

# lock <fd> [seconds]: takes the lock of an open file, for all who have it open from here. macOS has
# lockf and no flock.
lock() {
  local end=$((SECONDS + ${2:-0}))
  if ! command -v flock >/dev/null; then
    lockf -s ${2:+-t "$2"} "$1" 2>/dev/null
  elif [ -z "${2:-}" ]; then
    flock "$1"
  else # not every flock can wait for a time
    until flock -n "$1" 2>/dev/null; do [ $SECONDS -lt $end ] || return 1; sleep 0.1; done
  fi
}
# use: this process, and the command it becomes, use the servers of the folder. docker-sweep.sh
# ends those of another version when nobody did for an hour, and reads there:
#   gate   locked by who comes, looks whether somebody is left, or removes a server
#   run.*  one for each user, locked while it lives (pkg/dockertool/pool_use.go has its own)
#   idle   the time of the last end that was seen
# Descriptor 9 stays open for the command: it holds the lock when this shell was killed.
use() {
  local run
  exec 8>>"$dir/gate" && lock 8 60 || return 1
  run=$(mktemp "$dir/run.XXXXXX") && exec 9<"$run" && lock 9 0 && rm -f "$dir/idle" || return 1
  exec 8>&-
  # Beside the command and not its child. When this one is killed too, the next sweep sees the end.
  (note_end "$run" </dev/null >/dev/null 2>&1 &)
}
# note_end <run>: waits for the end of the run and writes when it was.
note_end() {
  trap '' HUP INT TERM
  exec 3>&- 4>&- 5>&- 6>&- 9>&-
  exec 7<"$1" && lock 7 && exec 8>>"$dir/gate" && lock 8 60 || return 0
  date +%s >"$dir/.idle.$$" && mv "$dir/.idle.$$" "$dir/idle" || return 0
  for run in "$dir"/run.*; do # also those of its tests
    exec 7<"$run" && lock 7 0 && rm -f "$run"
  done
}

# The command does not see it: a test may run this file with servers that fail on purpose.
missing=${TEST_SERVERS_MISSING:-}
unset TEST_SERVERS_MISSING

if [ "$1" = machine ]; then
  shift
  # Without Docker there is nothing to start: the tests that need it are skipped.
  if [ -n "${TEST_SERVER_POOL:-}" ] || ! docker version >/dev/null 2>&1; then exec "$@"; fi
  [ -z "${DOCKER_HOST:-}" ] || exec "$0" 1 1 "$@"
  # Not in TMPDIR: sessions may have different ones, and the numbers of the Redis
  # databases are taken by files here.
  dir=/tmp/iamhero-test-servers-$(id -u)-$version
  mkdir -p -m 700 "$dir" 2>/dev/null || true
  if ! [ -d "$dir" ] || ! [ -O "$dir" ] || ! [ -w "$dir" ]; then
    echo "with-test-servers: $dir is not ours to write, each package starts its own servers" >&2
    exec "$@"
  fi
  if ! use; then
    echo "with-test-servers: $dir cannot note who uses the servers, each package starts its own" >&2
    exec 8>&- 9>&-
    exec "$@"
  fi
  trap 'end_fresh; exit 130' INT TERM
  for kind in mongo redis; do
    # Another session may replace a server at the same time: a second try.
    shared "$kind" || shared "$kind" || {
      # An empty address is no server. That of one that runs stays: others use it.
      docker inspect "iamhero-test-server-$kind-$(id -u)-$version" >/dev/null 2>&1 || { : >"$dir/1.$kind"; } 2>/dev/null || true
      echo "with-test-servers: no shared $kind, each package starts its own" >&2
    }
  done
  TEST_SERVERS=$servers TEST_SERVER_POOL=$dir exec "$@"
fi

mongos=$1 redises=$2; shift 2
# Random, not the process id: two runs in containers of their own can have the same one, and
# each ends what has its label.
run_id=$(new_token)
label=iamhero.test-servers=$run_id
dir=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/test-servers.XXXXXX")
touch "$dir/count" # the packages note here how long they wait
docker events --since "$(date +%s)" --filter type=container --filter event=start \
  --format '{{.Actor.Attributes.image}} {{index .Actor.Attributes "iamhero.test.package"}}' >"$dir/started" 2>/dev/null &
events=$!
pids=()
# count: what Docker started since the beginning, whoever asked for it and whatever the image,
# the databases that the tests of MongoDB used, and how long the tests waited
# (pkg/dockertool/count.go). A result from the cache made nothing. On a machine where others
# use the same Docker theirs are in it too; in CI each runner has its own.
count() {
  sleep 1 # the last events are on their way
  local counted=1
  kill "$events" 2>/dev/null || counted=
  { cat "$dir/started"; cat "$dir"/note.* 2>/dev/null; } | awk -v own="shared.$run_id" -v counted="$counted" -v mongos="$mongos" -v redises="$redises" '
    $1 == "waited" { ms += $3; long[$4] += $3; next }
    $1 == "database" { made++; in_[$2]++; next }
    { kind = $1 ~ /^mongo:/ ? "mongo" : $1 ~ /^redis:/ ? "redis" : "else" }
    $2 == own { shared[kind]++; next }
    { all++; n[kind]++; by[$2 == "" ? "no label" : $2]++ }
    END { waited = sprintf("databases of tests: %d", made)
          for (p in in_) if (in_[p] >= 10) waited = waited sprintf(", %s %d", p, in_[p])
          waited = waited sprintf("; tests waited %.1f s for servers", ms / 1000)
          for (p in long) if (long[p] >= 1000) waited = waited sprintf(", %s %.1f", p, long[p] / 1000)
          if (!counted) { print "with-test-servers: the events of Docker ended early, no count of servers; " waited; exit }
          printf "with-test-servers: shared: started %d of %d mongo and %d of %d redis", shared["mongo"], mongos, shared["redis"], redises
          printf "; other containers: %d", all
          if (all) printf " (%d mongo, %d redis, %d of other images), by package", n["mongo"], n["redis"], n["else"]
          for (p in by) printf ", %s %d", p, by[p]
          print "; " waited }'
}
# remove <filter...>: ends the containers of this run that fit, never one of somebody else.
remove() {
  docker ps -aq --filter "label=$label" "$@" | xargs docker rm -f -v >/dev/null 2>&1 || true
}
finish() {
  touch "$dir/stop" # a server on its way must be there to be removed
  # Without a number it would wait for docker events too, which ends only in count.
  [ ${#pids[@]} -eq 0 ] || wait "${pids[@]}" 2>/dev/null || true
  count >&2 || true
  remove
  rm -rf "$dir"
}
trap finish EXIT
trap 'exit 130' INT TERM

# one <mongo|redis> <n>: starts a server and writes its address when it answers.
# The tests that need a server that does not come up fail. It
# ends by itself after an hour, should this script be killed.
# Docker chooses the port, and it can still be taken when it binds it: up to three tries,
# whatever it says, each with a name of its own, as Docker may still hold the last one.
one() {
  local port token name try run at kind=$1 end=$((SECONDS + 120)) template="$1_run[@]" ping="$1_ping[@]"
  ping=("${!ping}")
  for try in 1 2 3; do
    name=test-$kind-$run_id-$2-$try token=$(new_token)
    run=("${!template}")
    run=("${run[@]/TOKEN/$token}")
    at=127.0.0.1::$([ "$kind" = mongo ] && echo 27017 || echo 6379)
    if [ "$try" -gt 1 ]; then
      [ $SECONDS -lt $end ] && [ ! -e "$dir/stop" ] || return 1
      echo "with-test-servers: $kind $2 did not start at try $((try - 1)), once more"
      # Again right before the start: the echo can wait for its reader for a long time.
      [ $SECONDS -lt $end ] && [ ! -e "$dir/stop" ] || return 1
    fi
    docker run -d --rm --label iamhero.test=1 --label "iamhero.test.package=shared.$run_id" --label "$label" --name "$name" -p "$at" "${run[@]/#END/3600}" >/dev/null && break
    remove --filter "name=^/$name\$"
    [ "$try" -lt 3 ] || return 1
  done
  until docker exec "$name" "${ping[@]}" >/dev/null 2>&1; do
    [ $SECONDS -lt $end ] && [ ! -e "$dir/stop" ] || return 1
    sleep 0.5
  done
  # Without its port the address would be that of any Redis on the standard one.
  port=$(port_of "$kind" "$name") && address "$kind" "$port" "$token" "$dir/$2.$kind"
}
# say_missing <kind>: not when the command ended first, for then nobody waited for it.
say_missing() {
  [ -z "$missing" ] || [ -e "$dir/stop" ] || echo "$1" >>"$missing" || true
}
bring_up() {
  local n
  for ((n = 1; n <= $2; n++)); do
    touch "$dir/$n.$1.starting"
    { one "$1" "$n" && echo "with-test-servers: $1 $n after ${SECONDS}s" || { echo "with-test-servers: $1 $n did not start"; say_missing "$1"; touch "$dir/$n.$1.failed"; }; } &
    pids+=($!)
  done
}
bring_up mongo "$mongos"
bring_up redis "$redises"
TEST_SERVERS=$servers TEST_SERVER_POOL=$dir "$@"
