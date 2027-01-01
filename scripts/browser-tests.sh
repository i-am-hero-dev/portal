#!/usr/bin/env bash
# browser-tests.sh [playwright args] — run the browser suite against a clean
# hub built from this tree. MongoDB, Redis, Temporal and an object storage (in
# place of R2, so files go the way they go in production) get a container each;
# the hub, the waiter and the browsers share one with everything Playwright
# needs. They have a network of their own and no port on this machine, so the
# run does not meet a dev hub. All of it is removed at the end. Runs on one
# Docker wait for each other (browser-tests-turn.sh). Needs Docker and Go.
#   REPORT_DIR  where the reports, screenshots and logs go
#               (default tests/playwright/test-results/fresh-hub)
#   E2E_WORKERS  how many tests run at the same time (default: one for
#               each processor of Docker, as far as its free memory goes, 8 at most)
#   BROWSER_TESTS_LIMIT_MIN  minutes the tests may take (default 60)
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/work-dir.sh
sweep_work browser-tests
# One browser needs 3.3 GB with the servers, each more about 600 MB.
export BROWSER_TESTS_NEED_MB=${BROWSER_TESTS_NEED_MB:-$((3300 + (${E2E_WORKERS:-1} - 1) * 600))}
. scripts/browser-tests-turn.sh
suite=tests/playwright
report=${REPORT_DIR:-$suite/test-results/fresh-hub}

# Every container of this run has this label. A job that is cancelled or runs
# out of time never gets to finish(), so the workflow removes them by it.
run=browser-tests-${GITHUB_RUN_ID:-local-$$}${PART:+-$PART}
label=iamhero.browser-tests=$run
new_work browser-tests
# Whatever ends the run, the report says at which step and has the logs.
step="the start"
# A CI run keeps no file of the logs, so the one that the failed step names is printed.
step_log() { # <logs that could not be collected>
  [[ $step =~ \((hub|seed|waiter|mongo|temporal|storage)\.log\)$ ]] || return 0
  local log=${BASH_REMATCH[1]}.log
  # The log comes out of a container: a link could name a file of the runner, and a pipe would
  # never end. It is read before anything is said about it.
  if [[ " $1 " != *" $log "* ]] && [ -f "$report/$log" ] && [ ! -L "$report/$log" ] &&
    tail -n 50 "$report/$log" >"$work/log.tail" 2>/dev/null; then
    echo "==> the last 50 lines of $log"
    cat "$work/log.tail"
  else
    echo "$log could not be read."
  fi
}
finish() {
  local status=$? unread=
  set +e; trap '' INT TERM HUP PIPE # whatever fails here, a full disk too, the folder goes
  if [ -n "$step" ] && [ $status != 0 ]; then
    echo "The run ended before the tests, at this step: $step." | tee "$report/problem.txt"
    [ -z "${turn_problem:-}" ] || echo "$turn_problem" | tee -a "$report/problem.txt"
    for name in mongo redis temporal; do docker logs "$run-$name" >"$report/$name.log" 2>&1 || unread+=" $name.log"; done
  fi
  turn_report "$run-hub" | tee -a "$work/memory" || true
  [ ! -s "$work/memory" ] || cat "$work/memory" >>"$report/problem.txt"
  docker cp -q "$run-hub:/report/." "$report" 2>/dev/null || unread+=" hub.log seed.log waiter.log"
  docker cp -q "$run-storage:/logs/rustfs.log" "$report/storage.log" 2>/dev/null || unread+=" storage.log" # it logs to a file
  [ $status = 0 ] || step_log "$unread"
  rm -f "$report"/*.ended
  docker ps -aq --filter "label=$label" | xargs docker rm -f -v >/dev/null 2>&1 || true
  docker network rm "$run" >/dev/null 2>&1 || true
  give_turn
  remove_work "$work"
}
trap finish EXIT
trap 'exit 130' INT TERM

mkdir -p "$report"
rm -rf "$report"/{files,html,results.json,problem.txt,seed.log,hub.log,waiter.log,mongo.log,redis.log,temporal.log,storage.log}

# start <name> <image> [command]: other containers reach it by its name.
start() {
  local name=$1; shift
  docker run -d --init --oom-score-adj 500 --label "$label" --label "$turn_label" --name "$run-$name" --network "$run" --network-alias "$name" ${opts[@]+"${opts[@]}"} "$@" >/dev/null
}
# until_ok <what> <command>: waits up to a minute for a service to answer.
until_ok() {
  local end=$((SECONDS + 60)) what=$1; shift
  until "$@" >/dev/null 2>&1; do
    [ $SECONDS -lt $end ] || { echo "$what does not answer" >&2; return 1; }
    sleep 1
  done
}

# server <app> <command>: starts the hub or the waiter and waits until the command,
# run beside it, says that it is up. One that ends while it starts, because a busy
# machine let MongoDB answer late, is started again, as systemd does on production.
server() {
  local app=$1 try end; shift
  for try in 1 2 3; do
    docker exec "$hub" rm -f "/report/$app.ended" /tmp/waiter-ready
    docker exec -d "$hub" sh -c "/app/$app >>/report/$app.log 2>&1; touch /report/$app.ended"
    end=$((SECONDS + 60))
    until docker exec "$hub" "$@" >/dev/null 2>&1; do
      if docker exec "$hub" test -e "/report/$app.ended"; then
        echo "The $app ended while it started, try $try of 3: see $app.log."
        continue 2
      fi
      [ $SECONDS -lt $end ] || { echo "The $app does not answer" >&2; return 1; }
      sleep 1
    done
    return 0
  done
  return 1
}

echo "==> build"
step="make css"
make --no-print-directory css
step="go build"
CGO_ENABLED=0 GOOS=linux GOARCH=$(docker version -f '{{.Server.Arch}}') go build -trimpath -buildvcs=false -o "$work/bin/" ./cmd/hub ./cmd/waiter ./cmd/seed

echo "==> turn"
step="waiting for the turn"
take_turn "$run" "$work"
# worker_count <processors> <free MB>: how many browsers run at the same time.
worker_count() {
  local n=$((($2 - turn_need_mb) / 600 + 1))
  n=$((n > $1 ? $1 : n))
  n=${E2E_WORKERS:-$n}
  echo $((n < 1 ? 1 : n > 8 ? 8 : n))
}
workers=$(worker_count "$(docker info -f '{{.NCPU}}')" "${turn_free:-0}")
emails=$(for i in $(seq 0 $((workers - 1))); do echo "e2e-w$i@example.com"; done) # the users of tests/user.ts
echo "$workers at a time"

echo "==> services"
step="start of the containers"
# Nothing of the services is kept on disk: on the CI machine builds keep the disk
# busy, and an upload waited half a minute for it.
docker network create --label "$label" --label "$turn_label" "$run" >/dev/null
opts=(--memory 768m --memory-swap 768m --tmpfs /data/db); start mongo mongo:7 --wiredTigerCacheSizeGB 0.25
opts=(--memory 128m --memory-swap 128m); start redis redis:7-alpine redis-server --save ""
opts=(--memory 256m --memory-swap 256m); start temporal temporalio/temporal:1.9.1 server start-dev --ip 0.0.0.0
storage_key=browser-tests storage_secret=$(openssl rand -hex 16)
opts=(--memory 512m --memory-swap 512m --tmpfs /data:uid=10001,gid=10001 -e "RUSTFS_ACCESS_KEY=$storage_key" -e "RUSTFS_SECRET_KEY=$storage_secret" -e RUSTFS_CORS_ALLOWED_ORIGINS=http://localhost:3000)
start storage rustfs/rustfs:1.1.0
# The image has the browsers of this Playwright version and their libraries.
version=$(sed -n '/"node_modules\/@playwright\/test"/,/version/s/.*"version": "\(.*\)".*/\1/p' "$suite/package-lock.json")
# Nothing of the caller's settings, no key or token, gets into the hub.
# The test users are owners, so /admin opens. The model is one the tests play
# themselves on this address (startModelAPI in helpers.ts); no request leaves.
opts=(--ipc=host -e APP_ENV=development -e APP_BASE_URL=http://localhost:3000
  -e MONGO_URI=mongodb://mongo:27017 -e MONGO_DATABASE=browser_tests
  -e REDIS_URI=redis://redis:6379 -e TEMPORAL_HOST=temporal:7233 -e WAITER_READY_FILE=/tmp/waiter-ready
  -e "ENCRYPTION_KEY=$(openssl rand -hex 16)" -e PAGES_BASE_URL=http://pages.localhost:3000
  -e R2_ENDPOINT=http://storage:9000 -e R2_BUCKET=uploads -e "R2_ACCESS_KEY_ID=$storage_key" -e "R2_SECRET_ACCESS_KEY=$storage_secret"
  -e E2E_DIRECT_UPLOADS=1 -e ASSISTANT_URL=http://127.0.0.1:8095 -e "ASSISTANT_SECRET=$(openssl rand -hex 16)"
  -e "FEEDBACK_ADMIN_EMAILS=$(echo $emails | tr ' ' ,)" -e "E2E_WORKERS=$workers" -e ANTHROPIC_API_KEY=browser-tests -e ANTHROPIC_BASE_URL=http://127.0.0.1:8096
  -e GITHUB_CLIENT_ID=demo -e GITHUB_CLIENT_SECRET=demo -e GOOGLE_CLIENT_ID=demo -e GOOGLE_CLIENT_SECRET=demo
  -e PLAYWRIGHT_JSON_OUTPUT_NAME=/report/results.json -e PLAYWRIGHT_HTML_OUTPUT_DIR=/report/html -e PLAYWRIGHT_HTML_OPEN=never)
start hub "mcr.microsoft.com/playwright:v$version-noble" sleep infinity
hub=$run-hub
docker exec "$hub" mkdir /report /suite
docker cp -q "$work/bin" "$hub:/app"
# Without what a developer's own runs left there, .env above all.
COPYFILE_DISABLE=1 tar -C "$suite" --exclude ./node_modules --exclude ./test-results --exclude ./playwright-report --exclude ./.auth --exclude ./.env -cf - . |
  docker exec -i "$hub" tar -C /suite --no-same-owner -xf -

# Meanwhile, because both take a while: npm ci, and the first start of each browser. From
# a slow disk that takes over a minute, longer than a test may wait.
docker exec -w /suite "$hub" sh -c 'npm ci --no-audit --no-fund && exec node -e "$1"' sh '
  const pw = require("@playwright/test");
  Promise.all(["chromium", "webkit"].map(async (name) => {
    const browser = await pw[name].launch({ timeout: 300000 });
    await (await browser.newPage()).setContent("<h1>ready</h1>", { timeout: 300000 });
    await browser.close();
  })).catch((e) => { console.error(e.message); process.exit(1); });' &
browsers=$!

step="MongoDB answers (mongo.log)"
until_ok MongoDB docker exec "$run-mongo" mongosh --quiet --eval 'db.runCommand({ping: 1})'
step="Temporal answers (temporal.log)"
until_ok Temporal docker exec "$run-temporal" temporal operator namespace describe default
step="the object storage answers (storage.log)"
until_ok "The object storage" docker exec "$hub" curl -fsS --aws-sigv4 aws:amz:auto:s3 -u "$storage_key:$storage_secret" -X PUT http://storage:9000/uploads
step="seed (seed.log)"
docker exec "$hub" sh -c '/app/seed >/report/seed.log 2>&1'
step="the hub starts (hub.log)"
server hub curl -fsS http://localhost:3000/ready
# After the hub: both make indexes, and the first time that is slow.
step="the waiter starts (waiter.log)"
server waiter test -s /tmp/waiter-ready

step="login of the test users (hub.log)"
# The suite sends more requests a minute than the free plan allows one user.
# The pro tier is what lets a task be planned.
for email in $emails; do
  docker exec "$hub" curl -fsS -o /dev/null -H 'Content-Type: application/json' -d "{\"email\":\"$email\"}" http://localhost:3000/auth/dev-login
  docker exec "$run-mongo" mongosh --quiet browser_tests --eval "
    const user = db.users.findOneAndUpdate({email: '$email'}, {\$set: {rateTier: 'advanced'}});
    const now = new Date();
    db.subscriptions.updateOne({tenantID: user._id.toHexString()},
      {\$set: {plan: 'owner', tier: 'pro', updatedAt: now}, \$setOnInsert: {changedAt: now, createdAt: now}}, {upsert: true});
  " >/dev/null
done

echo "==> browser tests"
step="npm ci and the first start of the browsers"
wait "$browsers"

step=""
status=0
# The time limit is Playwright's own, so that a hub where every test waits
# for its timeout still gives a report with names.
docker exec -w /suite "$hub" npx playwright test \
  --reporter=list,json,html --output=/report/files --forbid-only "--global-timeout=$((${BROWSER_TESTS_LIMIT_MIN:-60} * 60000))" "$@" || status=$?
if docker exec "$hub" sh -c 'ls /report/*.ended' >/dev/null 2>&1; then
  echo "The hub or the waiter ended during the tests: see hub.log and waiter.log." | tee "$report/problem.txt"
  status=1
fi
exit "$status"
