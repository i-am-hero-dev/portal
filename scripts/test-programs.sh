#!/usr/bin/env bash
# test-programs.sh — one line that changes when a program that the Go tests run was
# replaced: the checksum of each file, "none" when it is not installed. Go's test
# cache does not look at files outside the repository, so make hands it over in
# TEST_PROGRAMS and the packages that run programs read it (pkg/testfiles).
set -euo pipefail
mac_chrome="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
# What the tests, the code they run and the scripts under test start. A test of
# pkg/testfiles misses a name that is written in a call of exec, not one in a script.
names=(
  ansible-playbook awk base64 basename bash cat chmod cksum cmp codesign cp curl cut date diff dirname docker du env false
  find flock git go grep gzip head hostname id install jq kill launchctl ln ls lsof make mkdir mkfifo mktemp mv node od openssl
  perl pgrep pkill ps python3 readlink rm rmdir rsync security sed seq setsid sh sha1sum sha256sum shasum sleep sort stat
  systemctl systemd-run tail tar tee timeout touch tr true uname uniq vm_stat wc xargs
  chromium google-chrome
)
files=()
for name in "${names[@]}"; do
  if file=$(type -P "$name"); then
    files+=("$file")
  elif [ "$name" = google-chrome ] && [ -f "$mac_chrome" ]; then
    files+=("$mac_chrome")
  else
    printf '%s=none ' "$name"
  fi
done
# Without the folder: each CI runner has its own copy of Go, and they share the results.
{ cksum "${files[@]}" || echo "one cannot be read"; } | while read -r sum size file; do
  printf '%s=%s-%s ' "${file##*/}" "$sum" "$size"
done
# On a Mac these files are only pointers to the real ones.
echo "$(git --version 2>/dev/null)" "$(node --version 2>/dev/null)" "$(python3 --version 2>/dev/null)"
