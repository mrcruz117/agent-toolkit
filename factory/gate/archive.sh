#!/usr/bin/env bash
# Archive the Codex and Gemini sessions the gate started, once their PR is merged or closed,
# and upkeep sessions once they are a day old.
# Both CLIs only archive from their session lists, so this drives those screens in a hidden tmux.
# Restore: Codex, open the session and press U. Antigravity, its archived list.
set -uo pipefail
case "${1:-}" in "") DRY= ;; --dry-run) DRY=1 ;; *) echo "usage: archive.sh [--dry-run]" >&2; exit 2 ;; esac
DIR=$HOME/.factory
DONE=$DIR/archived
STOP=$DIR/archive-stopped
AGY=${AGY:-$HOME/.local/bin/agy}
T="${TMUX_BIN:-/opt/homebrew/bin/tmux} -L factory-archive-ui"
touch "$DONE"
cd "$DIR/runs" || exit 1

log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*" >>"$DIR/archive.log"; }
screen() { $T capture-pane -p -t ui 2>/dev/null; }
wait_for() { local i; for i in $(seq 150); do screen | grep -qE "$1" && return; sleep 0.2; done; return 1; }
open() { $T kill-server 2>/dev/null; $T new-session -d -s ui -x 220 -y 50 "$@"; }

codex_state() {
  open "$CODEX" resume --cloud "$1"
  wait_for 'This thread was archived|for agents' || return 2
  screen | grep -q 'This thread was archived'
}

# 0 archived, 1 could not, 2 pressed archive but this session is still active (so another may have been hit)
codex_archive() {
  local i
  codex_state "$1"
  case $? in 0) return 0 ;; 2) return 1 ;; esac
  $T send-keys -t ui Left
  wait_for '^ +› ○' || return 1
  $T send-keys -t ui a
  wait_for '2\. Archive task' || return 1
  $T send-keys -t ui 2
  for i in $(seq 50); do screen | grep -q 'Archive task' || break; sleep 0.2; done
  sleep 1
  for i in 1 2 3; do
    codex_state "$1"
    case $? in 0) return 0 ;; 1) return 2 ;; esac
  done
  return 1
}

agy_rename() {
  open "$AGY" --conversation "$1"
  wait_for 'for shortcuts' || return 1
  $T send-keys -t ui -l "/rename $2"
  wait_for "/rename $2" || return 1
  $T send-keys -t ui Enter
  wait_for "renamed to: $2"
}

agy_archive() {
  open "$AGY" agentview "$1" ${2:-}
  wait_for "^  .*$1" || return 1
  [ "$(screen | sed '1,2d;s/│.*//' | grep -c "$1")" = 1 ] || return 1
  $T send-keys -t ui Down
  wait_for "^› .*$1" || return 1
  $T send-keys -t ui F3
  wait_for 'Archived'
}

# Lines of: vendor, session id, run log name, PR. A build belongs to its ticket's next reviewed PR.
sessions() {
  awk '
    / review start / { t = $NF; n[t]++; at[t, n[t]] = $1; pr[t, n[t]] = substr($2, 2) }
    / review meta / { split($6, a, "="); if (a[2] == "") next
      if ($NF == "by=gemini") print "gemini", a[2], "review-" substr(a[2], 1, 8), substr($2, 2)
      else print "codex", a[2], "-", substr($2, 2) }
    / dispatched run=/ {
      match($0, /run=[^ ]+/); id = substr($0, RSTART + 4, RLENGTH - 4)
      l = match($0, /log=[^ ]+/) ? substr($0, RSTART + 4, RLENGTH - 4) : id
      v = ($0 ~ / codex dispatched /) ? "codex" : "gemini"
      if ($3 ~ /^#/) print v, id, l, substr($3, 2)
      else { b++; bt[b] = $2; bat[b] = $1; line[b] = v " " id " " l }
    }
    END {
      for (i = 1; i <= b; i++) for (k = 1; k <= n[bt[i]]; k++)
        if (at[bt[i], k] > bat[i]) { print line[i], pr[bt[i], k]; break }
    }' "$1"
}

upkeep_sessions() {
  local f id
  find "$DIR/upkeep" -name "$1-2*.log" -mmin +1440 | sort | while read -r f; do
    grep -q resource_exhausted "$f" && continue
    id=$(grep -oE -m1 'Created conversation [0-9a-f-]+' "$f" | cut -d' ' -f3)
    [ -n "$id" ] && echo "gemini $id $(basename "$f" .log) upkeep"
  done
}

trap '$T kill-server 2>/dev/null' EXIT
for f in "$DIR"/factory-*.log; do
  [ -e "$STOP" ] && exit 1
  name=$(basename "$f" .log); name=${name#factory-}
  [ -f "$DIR/$name.env" ] || continue
  CODEX=codex
  eval "$(grep -E '^(REPO|CODEX)=' "$DIR/$name.env")"
  list=$(sessions "$f"; upkeep_sessions "$name")
  open_prs=$(timeout 60 gh api "repos/$REPO/pulls?state=open&per_page=100" --paginate --jq '.[].number') ||
    { log "$name: cannot list PRs"; continue; }
  while read -r v id l pr <&3; do
    case $pr in upkeep) ;; ""|*[!0-9]*) continue ;; esac
    grep -qx "$pr" <<<"$open_prs" && continue
    grep -qF "$id" "$DONE" && continue
    [ -n "$DRY" ] && { echo "$name #$pr $v $id $l"; continue; }
    case $v:$id in
      codex:*) codex_archive "$id" ;;
      gemini:local-*)
        c=$(grep -oE -m1 'Created conversation [0-9a-f-]+' "$DIR/local/$id/agy.log" 2>/dev/null | cut -d' ' -f3)
        [ -n "$c" ] && agy_rename "$c" "$l" && agy_archive "$l" ;;
      gemini:*)
        case $l in
          review-*) agy_rename "$id" "$l" && agy_archive "$l" ;;
          *) agy_archive "$l" --remote-agent ;;
        esac ;;
    esac
    case $? in
      0) echo "$id" >>"$DONE"; log "$name #$pr $v $id archived" ;;
      2) log "$name #$pr $v $id still active after archiving; stopped"; touch "$STOP"
        printf '%s archive failed: %s stayed active, another session may have been archived; stopped until %s is removed\n' \
          "$(date -u +%FT%TZ)" "$id" "$STOP" >>"$f"
        exit 1 ;;
      *) log "$name #$pr $v $id could not archive"
        [ "$(grep -cF "$id could not archive" "$DIR/archive.log")" -ge 3 ] && echo "$id gave up" >>"$DONE" ;;
    esac
  done 3<<<"$list"
done
