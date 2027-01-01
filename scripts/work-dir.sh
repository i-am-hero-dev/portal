# work-dir.sh — sourced by scripts that build into a folder of their own under the
# temp dir, 270 MB to 1.8 GB each time. A run that is killed never removes its own, so
# the next one does.
work_temp=${RUNNER_TEMP:-${TMPDIR:-/tmp}}
work_logs_max=8000000 # bytes that all logs of a failed run may take together

# sweep_work <name>: removes what earlier runs of this user left there more than a day ago,
# with the logs of failed ones. It leaves the folder of a run that still goes on, and one
# that was kept on purpose. Called first of all: a version that cannot be read, or a full
# disk on which Git does not start, must not keep the old folders.
sweep_work() {
  local name=$1 old mark pid says
  # -mmin and not -mtime: macOS and Linux round days differently.
  { find "$work_temp/" -maxdepth 1 -type d -name "$name.*" -user "$(id -u)" -mmin +1440 -print0 2>/dev/null || true; } |
    while IFS= read -r -d '' old; do
      # Only what new_work or keep_logs made: by its name, and by the exact line of their mark.
      [[ ${old##*/} =~ ^$name\.[A-Za-z0-9]{6}(\.logs)?$ && -f $old/.run && ! -L $old/.run && ! -e $old/.kept ]] || continue
      mark=$(cat "$old/.run" 2>/dev/null) || continue
      [[ $mark =~ ^made\ by\ work-dir\.sh\ for\ $name,\ process\ ([1-9][0-9]*)$ ]] || continue
      pid=${BASH_REMATCH[1]}
      # The process of a folder of logs is over: they are made at the end of a run.
      if [[ $old != *.logs ]] && kill -0 "$pid" 2>/dev/null; then
        # The number can belong to another program by now. When that cannot be told, it stays.
        says=$(ps -ww -o command= -p "$pid" 2>/dev/null) && [[ -n $says && $says != *"$name"* ]] || continue
      fi
      remove_work "$old" || true
    done
}

# remove_work <folder>: the mark goes last. A removal that is cut off, which takes a while for
# 1.8 GB, leaves a folder that the next sweep still knows.
remove_work() {
  find "$1" -mindepth 1 -maxdepth 1 ! -name .run -exec rm -rf {} +
  rm -rf "$1"
}

# new_work <name>: makes $work, <temp dir>/<name>.XXXXXX.
new_work() {
  work=$(mktemp -d "$work_temp/$1.XXXXXX")
  work_mark="made by work-dir.sh for $1, process $$"
  echo "$work_mark" >"$work/.run"
}

# keep_logs: copies the end of each *.log of $work to $work.logs, and says where they are.
# Everything else goes first, so that a full disk has room for them. All of them share
# work_logs_max. One that cannot be copied is left out.
keep_logs() {
  local file most kept=0 logs=()
  find "$work" -mindepth 1 -maxdepth 1 ! -name .run ! \( -type f -name '*.log' \) -exec rm -rf {} +
  for file in "$work"/*.log; do [ ! -f "$file" ] || logs+=("$file"); done
  [ ${#logs[@]} != 0 ] || return 0
  # Made here and only for this user: logs may hold what the folder kept to itself.
  (umask 077; mkdir "$work.logs" && echo "$work_mark" >"$work.logs/.run") 2>/dev/null || { echo "the logs could not be kept" >&2; return 1; }
  most=$((work_logs_max / ${#logs[@]}))
  [ $most -le 200000 ] || most=200000
  for file in "${logs[@]}"; do
    if (umask 077 && tail -c $most "$file" >"$work.logs/${file##*/}") 2>/dev/null; then kept=1; else rm -f "$work.logs/${file##*/}"; fi
  done
  [ $kept = 1 ] || { rm -rf "$work.logs"; echo "the logs could not be kept" >&2; return 1; }
  echo "logs in $work.logs"
}
