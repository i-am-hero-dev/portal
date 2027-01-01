#!/usr/bin/env bash
# Removes what tests that were killed left in Docker: old stopped containers of
# the test databases, and the boxes (containers and network) of the runner's
# tests. A leftover network can cover an address that other containers need.
#
# Only names and images that nothing but a test uses count:
#   iamhero-test/agent:<pid>-…    the image of a test's agent; its box is the
#                                 value of the label cag.sandbox
#   iamhero-check-itest-<pid>-…   the containers and network of a browser check
#   label iamhero.test.pid=<pid>  a service, and all that test-docker-sweep.sh made
#   label iamhero.test=1          a test database; it goes after an hour, running or not
#   iamhero-test-server-<kind>-…  a server that all tests of this user share: one of another
#                                 version that nobody has used for an hour
# A real session has another image, a real check the id of its run. <pid> is the
# test's process: its things go as soon as it is gone. Without a pid (made by an
# older version) they go after an hour: `go test` ends a package after 10 minutes.
# Such an old box without its agent, and an old service, cannot be told from a
# real one and stay.
set -uo pipefail
docker version >/dev/null 2>&1 || exit 0
docker container prune -f --filter label=iamhero.test --filter until=30m >/dev/null 2>&1

now=$(date +%s)
hour_ago=$((now - 3600)) day_ago=$((now - 86400))
# over <pid or ""> <kind> <name>: is the test that made it over?
over() {
  local limit=$hour_ago
  if [ -n "$1" ]; then
    ps -p "$1" >/dev/null 2>&1 || return 0
    [ "$2" != image ] || return 1 # no container shows that its test still needs it
    limit=$day_ago # no test runs that long: another program has the pid now
  fi
  made_before "$2" "$3" "$limit"
}
# made_before <kind> <name> <time>
made_before() {
  local at
  if [ "$1" = image ]; then # its Created is that of the build cache
    at=$(docker image inspect -f '{{.Metadata.LastTagTime.Unix}}' "$2" 2>/dev/null)
    [[ "$at" =~ ^- ]] && at=
  elif [ "$1" = network ]; then
    at=$(docker network inspect -f '{{.Created.Unix}}' "$2" 2>/dev/null)
  else
    at=$(docker inspect -f '{{.Created}}' "$2" 2>/dev/null) # always UTC
    at=$(date -u -j -f %Y-%m-%dT%H:%M:%S "${at%%.*}" +%s 2>/dev/null || date -u -d "$at" +%s 2>/dev/null)
  fi
  [[ "$at" =~ ^[0-9]+$ ]] && [ "$at" -lt "$3" ]
}
pid_in() { [[ "$1" =~ ^([0-9]{1,7})- ]] && echo "${BASH_REMATCH[1]}"; }

remove_box() { # <sandbox name>
  [ -n "$1" ] || return 0
  docker ps -aq --filter "label=cag.sandbox=$1" | xargs docker rm -fv >/dev/null 2>&1
  docker network rm "$1-net" >/dev/null 2>&1 && echo "removed the box of a test: $1"
}

test_image='iamhero-test/agent:'
# The agent may be gone already: then the network tells whose box it was.
docker network ls --filter label=iamhero.image --format '{{.Name}}' | while read -r net; do
  image=$(docker network inspect -f '{{index .Labels "iamhero.image"}}' "$net" 2>/dev/null)
  case $image in "$test_image"*) ;; *) continue ;; esac
  if over "$(pid_in "${image#"$test_image"}")" network "$net"; then
    remove_box "$(docker network inspect -f '{{index .Labels "cag.sandbox"}}' "$net" 2>/dev/null)"
  fi
done
docker ps -a --filter label=cag.sandbox --format '{{.ID}} {{.Image}} {{.Label "cag.sandbox"}}' | while read -r id image box; do
  case $image in "$test_image"*) ;; *) continue ;; esac
  if over "$(pid_in "${image#"$test_image"}")" container "$id"; then remove_box "$box"; fi
done
docker image ls --format '{{.Repository}}:{{.Tag}}' | while read -r image; do
  case $image in
    "$test_image"*) pid=$(pid_in "${image#"$test_image"}") ;;
    iamhero-sweeptest/agent:*-sweeptest-*) pid=${image##*-} ;; # of test-docker-sweep.sh
    *) continue ;;
  esac
  if over "$pid" image "$image"; then docker rmi "$image" >/dev/null 2>&1; fi
done

# A test database ends by itself after half an hour (pkg/dockertool/server.go).
# One that is older than an hour was made by an older version.
docker ps -aq --filter label=iamhero.test=1 | while read -r id; do
  if over "" container "$id"; then docker rm -fv "$id" >/dev/null 2>&1 && echo "removed an old test container: $id"; fi
done
# A shared server that with-test-servers.sh was still trying when it was killed. One that
# has its final name: see below. A young one stays: the script may run in a container, where
# ps here does not see its process, and a start takes a minute or two.
docker ps -a --filter label=iamhero.test-server=1 --format '{{.Names}}' | while read -r name; do
  case $name in *-new-*) ;; *) continue ;; esac
  if over "$(pid_in "${name##*-new-}-")" container "$name" && made_before container "$name" $((now - 300)); then
    docker rm -fv "$name" >/dev/null 2>&1
  fi
done

# lock <fd>: takes the lock of an open file if nobody has it.
lock() {
  if command -v flock >/dev/null; then flock -n "$1"; else lockf -s -t 0 "$1"; fi 2>/dev/null
}
# end_idle <kind> <container name> <folder>: removes a shared server that nobody has used for an
# hour. The folder says so, see `use` in with-test-servers.sh. Whatever is missing there or cannot
# be read: the server stays. Under the gate nobody else can start to use it.
end_idle() (
  [ -d "$3" ] && [ ! -L "$3" ] && [ -O "$3" ] && [ -r "$3/gate" ] || return
  exec 8<"$3/gate" && lock 8 || return
  over=() lives=''
  for run in "$3"/run.*; do
    [ -e "$run" ] || continue
    if [ -r "$run" ] && exec 7<"$run" && lock 7; then over+=("$run"); else lives=yes; fi
  done
  if [ ${#over[@]} -gt 0 ]; then # nobody saw when it ended: the hour begins now
    date +%s >"$3/.idle.$$" && mv "$3/.idle.$$" "$3/idle" && rm -f -- "${over[@]}"
    return
  fi
  idle=$(cat "$3/idle" 2>/dev/null)
  [ -z "$lives" ] && [[ "$idle" =~ ^[1-9][0-9]{8,10}$ ]] && [ $(($(date +%s) - idle)) -gt 3600 ] || return
  # The record is about the server whose address is there.
  read -r id token < <(docker inspect -f '{{.Id}} {{index .Config.Labels "iamhero.test.token"}}' "$2" 2>/dev/null)
  [ ${#token} -ge 16 ] && grep -qF -- "$token" "$3/1.$1" 2>/dev/null || return
  # Its open connections (state 01), whoever made them.
  port=$([ "$1" = mongo ] && echo 6989 || echo 18EB)
  docker exec "$id" cat /proc/net/tcp /proc/net/tcp6 2>/dev/null |
    awk -v port=":$port\$" '/local_address/ { read_ = 1 } $2 ~ port && $4 == "01" { client = 1 } END { exit client || !read_ }' || return
  docker rm -fv "$id" >/dev/null 2>&1 && echo "removed a test server that nobody uses: $2"
)
current=$(cksum <"$(dirname "$0")/with-test-servers.sh" 2>/dev/null | tr ' ' -)
docker ps --filter label=iamhero.test-server=1 --format '{{.Names}}' | while read -r name; do
  [[ "$name" =~ ^iamhero-test-server-(mongo|redis)-$(id -u)-([0-9]+-[0-9]+)$ ]] && [ -n "$current" ] || continue
  [ "${BASH_REMATCH[2]}" != "$current" ] || continue
  end_idle "${BASH_REMATCH[1]}" "$name" "/tmp/iamhero-test-servers-$(id -u)-${BASH_REMATCH[2]}" </dev/null
done
docker ps -a --filter label=iamhero.test.pid --format '{{.ID}} {{.Label "iamhero.test.pid"}}' | while read -r id pid; do
  if [[ "$pid" =~ ^[0-9]+$ ]] && over "$pid" container "$id"; then docker rm -fv "$id" >/dev/null 2>&1; fi
done
docker network ls --filter label=iamhero.test.pid --format '{{.Name}} {{.Label "iamhero.test.pid"}}' | while read -r net pid; do
  if [[ "$pid" =~ ^[0-9]+$ ]] && over "$pid" network "$net"; then docker network rm "$net" >/dev/null 2>&1; fi
done

check=iamhero-check-itest-
docker ps -a --format '{{.Names}}' | while read -r name; do
  case $name in "$check"*) ;; *) continue ;; esac
  if over "$(pid_in "${name#"$check"}")" container "$name"; then
    docker rm -fv "$name" >/dev/null 2>&1 && echo "removed a container of a test: $name"
  fi
done
docker network ls --format '{{.Name}}' | while read -r name; do
  case $name in "$check"*) ;; *) continue ;; esac
  if over "$(pid_in "${name#"$check"}")" network "$name"; then
    docker network rm "$name" >/dev/null 2>&1 && echo "removed a network of a test: $name"
  fi
done
exit 0
