#!/usr/bin/env bash
# deploy-marker.sh — tell iamhero which commits just went live, or that
# production went back to an older release.
#
# Usage: scripts/deploy-marker.sh <env> <base_url> <prev_sha> [rollback [id]]
#   prev_sha is the gitCommit /version reported BEFORE the deploy; the
#   released head is what /version reports now. Every commit in
#   prev..head is sent; tasks holding one are marked deployed to <env>.
#   When head is older than prev (a rollback, or a lost marker of one
#   sent again) the commits head..prev are sent as rolled back: their tasks are
#   not deployed any more, and the first of them is held until a person clears it.
#   id names one rollback: sent again with the same id, its marker does not bring
#   back a hold that was cleared. Without one it counts as another rollback.
#
# Token: $IAMHERO_TOKEN, else ~/.config/iamhero/release-token, else
# ~/.config/iamhero/hook-token (iamhero API tokens). Only a token with the
# releases:write scope says what is on production; the computer's own hook-token
# has no such scope and marks the tasks alone. The marker never fails the deploy: on any error it only warns.
# With "rollback" it fails instead: until the marker is taken, iamhero names the wrong commit as production.
set -uo pipefail

ENV_NAME=${1:?env}
BASE=${2:?base url}
PREV=${3:-}
MODE=${4:-}
ID=${5:-}
[ "$MODE" != rollback ] || [ -n "$ID" ] || ID=$(python3 -c 'import uuid;print(uuid.uuid4())')

warn() {
  echo "deploy-marker: $*" >&2
  if [ "$MODE" = rollback ]; then
    echo "deploy-marker: iamhero may still name the newer commit as production. When this is mended: scripts/deploy-marker.sh $ENV_NAME $BASE <commit before the rollback> rollback $ID (that commit is production in release_candidate and on the Release card; if they name the running commit, the last deploy marker was lost: take the commit that deploy released)" >&2
    exit 1
  fi
  exit 0
}

TOKEN=${IAMHERO_TOKEN:-}
for name in release-token hook-token; do
  TOKEN_FILE="$HOME/.config/iamhero/$name"
  if [ -z "$TOKEN" ] && [ -r "$TOKEN_FILE" ]; then
    TOKEN=$(tr -d '[:space:]' < "$TOKEN_FILE")
  fi
done
[ -n "$TOKEN" ] || warn "no token, skipped"

SHORT=$(curl -fsS "$BASE/version" | python3 -c 'import sys,json;print(json.load(sys.stdin)["data"]["gitCommit"])') ||
  warn "cannot read $BASE/version"
HEAD=$(git rev-parse --verify -q "$SHORT^{commit}") || warn "released commit $SHORT is not in this repo"

if [ -n "$PREV" ]; then
  PREV=$(git rev-parse --verify -q "$PREV^{commit}")
fi
FIELD=commits
if [ -n "$PREV" ] && [ "$PREV" != "$HEAD" ] && git merge-base --is-ancestor "$HEAD" "$PREV"; then
  FIELD=rolled_back
  # The server holds the last one: the first commit after HEAD on the branch itself.
  FIRST=$(git rev-list --first-parent "$HEAD..$PREV" | tail -1)
  COMMITS=$(git rev-list --max-count=499 "$HEAD..$PREV" | grep -vx "$FIRST"; echo "$FIRST")
elif [ "$MODE" = rollback ]; then
  # Never the last 500 here: they would all count as deployed now.
  [ -n "$PREV" ] || warn "the commit before the rollback is not known"
  warn "production runs $SHORT, which is not older than ${PREV:0:8}: nothing was rolled back"
elif [ -n "$PREV" ]; then
  COMMITS=$(git rev-list --max-count=500 "$PREV..$HEAD")
else
  COMMITS=$(git rev-list --max-count=500 "$HEAD") # first marker or unknown previous release: the last 500
fi
# owner/name of the repo, so that iamhero knows whose production this is.
REPO=$("$(dirname "$0")/repo-slug.sh")
[ -n "$REPO" ] || echo "deploy-marker: origin is not a GitHub repo: iamhero does not know what is on production" >&2
BODY=$(printf '%s\n' "$COMMITS" | python3 -c '
import sys, json
body = {"env": sys.argv[1], "sha": sys.argv[2], "repo": sys.argv[3], sys.argv[4]: sys.stdin.read().split()}
if sys.argv[4] == "rolled_back" and sys.argv[5]:
    body["rollback_id"] = sys.argv[5]
print(json.dumps(body))' "$ENV_NAME" "$HEAD" "$REPO" "$FIELD" "$ID")

# The token goes in a curl config read from a pipe, not as -H on the command
# line, where `ps` shows it to every user of the machine.
OUT=$(curl -fsS -X POST "$BASE/api/v1/deploys" \
  -K <(printf 'header = "Authorization: Bearer %s"\n' "$TOKEN") \
  -H "Content-Type: application/json" --data-binary "$BODY") || warn "POST /api/v1/deploys failed; a revoked token in release-token does this too"
echo "deploy-marker: $ENV_NAME $SHORT -> $OUT"
# Projects that have the repo but release another one, or none yet: "KEY has ...; KEY ...".
SKIPPED=$(python3 -c 'import sys,json;print("; ".join(json.loads(sys.argv[1]).get("release_skipped") or []))' "$OUT" 2>/dev/null)
[ -z "$SKIPPED" ] || echo "deploy-marker: not taken as production: $SKIPPED"
case "$OUT" in
  *'"release_refused"'*'releases:write'*) warn "iamhero does not know what is on production: put a token with the releases:write scope (Settings, API tokens, \"decide releases\") into ~/.config/iamhero/release-token" ;;
  *'"release_refused"'*) warn "iamhero did not take $SHORT as production, see release_refused above" ;;
  *'"release_projects":0'*'"release_skipped"'*) warn "iamhero does not know what is on production: $SKIPPED" ;;
  *'"release_projects":0'*) warn "no iamhero project has the repo $REPO: iamhero does not know what is on production" ;;
esac
if [ "$FIELD" = rolled_back ] && [ "$ENV_NAME" = production ]; then
  case "$OUT" in
    *'"release_held":0'*) echo "deploy-marker: the rollback was known already and somebody cleared its hold: ${FIRST:0:8} is not held" ;;
    *'"release_held"'*) echo "deploy-marker: ${FIRST:0:8} is held: clear the hold on the Release card of the project when the fault is fixed" ;;
    *) warn "$SHORT did not confirm a hold, it may be too old to know rollbacks: then the tasks after it still look deployed too. Hold ${FIRST:0:8} now (hold_commit), or the release that failed is the next candidate" ;;
  esac
fi
