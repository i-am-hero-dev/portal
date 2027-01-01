# browser-tests-turn.sh — sourced by browser-tests.sh: runs on one Docker take
# turns, and a report says when Docker had too little memory.
#
# One stand needs up to 3.2 GB, Docker Desktop has about 6 for everything. Two at
# once run it out of memory: the kernel kills a browser ("Page crashed" in a
# test) and requests wait for seconds, which the code did not cause.
#
# The turn is a container with a fixed name, so Docker lets only one run have
# it. A loop beside the script keeps the input of that container open while the
# script lives, so a killed script gives the turn back too. The script itself
# holds nothing: its children would inherit it and keep the turn after its end.
# What a killed script left running is removed by the next run that has the turn.
turn=${BROWSER_TESTS_TURN:-iamhero-browser-tests-turn}
turn_need_mb=${BROWSER_TESTS_NEED_MB:-3300}  # free memory before the start
turn_wait_s=${BROWSER_TESTS_WAIT_S:-3600}    # for the turn and the memory, together
turn_poll_s=${BROWSER_TESTS_POLL_S:-10}
turn_ask_s=${BROWSER_TESTS_ASK_S:-60}        # for one sweep, or one look at what holds the memory
turn_sweep=${BROWSER_TESTS_SWEEP:-$(dirname "${BASH_SOURCE[0]}")/docker-sweep.sh}
turn_job="" turn_alive="" turn_free=0
# Label of every container and network that belongs to the run with the turn.
turn_label=iamhero.turn-stand=$turn

in_turn() { docker exec "$turn" "$@" </dev/null 2>/dev/null; }
turn_free_mb() { in_turn awk '/^MemAvailable:/ { print int($2 / 1024) }' /proc/meminfo; }
turn_kills() { in_turn awk '$1 == "oom_kill" { print $2 }' /proc/vmstat; }
# Microseconds in which some program waited for memory.
turn_stalled() { in_turn sed -n 's/^some .*total=//p' /proc/pressure/memory; }

# turn_within <end> <command...>: ends the command, and all that it started, after a minute or at
# that time: a Docker that hangs too.
turn_within() {
  local end=$1 job; shift
  [ "$end" -lt $((SECONDS + turn_ask_s)) ] || end=$((SECONDS + turn_ask_s))
  set -m # a process group of its own
  "$@" </dev/null 2>/dev/null &
  job=$!
  set +m
  while kill -0 "$job" 2>/dev/null; do
    [ $SECONDS -lt "$end" ] || kill -KILL -- "-$job" 2>/dev/null || true
    sleep 0.2
  done
  wait "$job" 2>/dev/null
}
# turn_biggest <file of docker stats>: the containers that hold the most memory.
turn_biggest() {
  awk 'BEGIN { mb["B"] = 1 / 1048576; mb["KiB"] = 1 / 1024; mb["MiB"] = 1; mb["GiB"] = 1024 }
    { unit = $1; sub(/^[0-9.]+/, "", unit) }
    unit in mb && NF > 1 { printf "%d %s\n", $1 * mb[unit], $NF }' "$1" | sort -rn |
    awk 'NR <= 5 { printf "%s%s %d MB", (NR > 1 ? ", " : ""), $2, $1 }'
}

# turn_try <run> <folder>: takes the turn, or fails when another run has it.
turn_try() {
  local holder
  turn_alive=$(mktemp "$2/alive.XXXXXX")
  while kill -0 $$ 2>/dev/null && [ -e "$turn_alive" ]; do sleep 0.5; done |
    docker run -i --rm --name "$turn" --label "iamhero.turn=$1" redis:7-alpine cat >/dev/null 2>"$2/turn.err" &
  turn_job=$!
  while kill -0 "$turn_job" 2>/dev/null; do
    holder=$(docker inspect -f '{{if .State.Running}}{{index .Config.Labels "iamhero.turn"}}{{end}}' "$turn" 2>/dev/null) || holder=""
    [ "$holder" != "$1" ] || return 0
    sleep 0.2
  done
  give_turn
  return 1
}

# take_turn <run> <folder>: returns when this run has the turn and there is
# memory for it. Else it fails and turn_problem says why.
take_turn() {
  local end=$((SECONDS + turn_wait_s)) told="" swept="" now free big look nap
  until turn_try "$1" "$2"; do
    if ! grep -q 'already in use' "$2/turn.err"; then
      turn_problem="Docker did not start the container of the turn: $(head -1 "$2/turn.err")"
      return 1
    fi
    now=$(docker inspect -f '{{index .Config.Labels "iamhero.turn"}}' "$turn" 2>/dev/null) || now=""
    if [ $SECONDS -ge $end ]; then
      turn_problem="Other browser tests (${now:-unknown}) kept this Docker busy for $((turn_wait_s / 60)) minutes."
      return 1
    fi
    if [ -n "$now" ] && [ "$now" != "$told" ]; then
      echo "Waiting: $now runs on this Docker, two at once do not fit in its memory."
      told=$now
    fi
    sleep "$turn_poll_s"
  done
  # The turn is ours, so whatever has the label belongs to a run that is gone.
  docker ps -aq --filter "label=$turn_label" | xargs docker rm -f -v >/dev/null 2>&1 || true
  docker network ls -q --filter "label=$turn_label" | xargs docker network rm >/dev/null 2>&1 || true
  told=""
  # Only the first look may end after the time to wait: the turn can come just before it.
  look=$((SECONDS + turn_ask_s))
  while :; do
    free=""
    turn_within "$look" turn_free_mb >"$2/turn.free" && free=$(cat "$2/turn.free")
    look=$end
    if [ -z "$free" ] || [ "$free" -ge "$turn_need_mb" ]; then
      turn_free=${free:-0}
      [ -z "$swept" ] || [ $SECONDS -lt $end ] || return 1 # memory that comes too late
      break
    fi
    turn_free=$free
    turn_problem="Docker is short of memory: $free MB are free, the browser tests need $turn_need_mb MB. Stop other containers (docker stats) or give Docker more memory."
    if [ -z "$swept" ]; then # what tests left there may be all that is missing
      swept=yes
      turn_within "$end" "$turn_sweep" || true
      continue
    fi
    [ $SECONDS -lt $end ] || return 1
    if [ -z "$told" ]; then
      echo "Waiting: $turn_problem"
      turn_within "$end" docker stats --no-stream --format '{{.MemUsage}} {{.Name}}' >"$2/turn.stats" || true
      big=$(turn_biggest "$2/turn.stats") || big=""
      [ -z "$big" ] || echo "The most memory is in: $big."
    fi
    told=yes
    nap=$((end - SECONDS))
    [ "$nap" -lt "$turn_poll_s" ] || nap=$turn_poll_s
    [ "$nap" -le 0 ] || sleep "$nap"
  done
  turn_problem=""
  turn_from=$SECONDS
  turn_kills0=$(turn_within $((SECONDS + turn_ask_s)) turn_kills) || true
  turn_stalled0=$(turn_within $((SECONDS + turn_ask_s)) turn_stalled) || true
}

# turn_report <container of the browsers>: says so when memory ran out during
# the run, nothing otherwise. Call it before the containers are removed.
turn_report() {
  local all own stalled share
  [ -n "${turn_kills0:-}" ] || return 0
  all=$(turn_kills) || return 0
  own=$(docker exec "$1" awk '$1 == "oom_kill" { print $2 }' /sys/fs/cgroup/memory.events 2>/dev/null) || own=0
  if [ "$((all - turn_kills0))" -gt 0 ] || [ "${own:-0}" -gt 0 ]; then
    echo "Memory ran out during this run: the kernel killed $((all - turn_kills0)) processes in Docker, ${own:-0} of them browsers, the hub or the waiter of this run. A crashed page or a slow request may come from that."
  fi
  stalled=$(turn_stalled)
  [ -n "$stalled" ] && [ -n "$turn_stalled0" ] && [ $SECONDS -gt "$turn_from" ] || return 0
  share=$(((stalled - turn_stalled0) / 10000 / (SECONDS - turn_from)))
  if [ "$share" -ge 10 ]; then
    echo "Docker was short of memory: programs waited for it $share% of the time. The times of requests in this run prove nothing."
  fi
}

give_turn() {
  [ -n "$turn_job" ] || return 0
  rm -f "$turn_alive"
  wait "$turn_job" 2>/dev/null || true
  turn_job=""
}
