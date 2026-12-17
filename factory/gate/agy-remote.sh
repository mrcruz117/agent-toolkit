#!/usr/bin/env bash
set -euo pipefail
[ $# -eq 3 ] || { echo "usage: agy-remote.sh <owner/repo> <prompt-file> <cli-log>   (prints the conversation id)" >&2; exit 2; }
AGY=${AGY:-$HOME/.local/bin/agy}
MODEL=${GEMINI_MODEL:-gemini-4-neon-high}
cd "$(dirname "$3")"
expect -f - "$AGY" "$(cat "$2")" "$3" "$1" "$MODEL" <<'EXP' >&2
set agy [lindex $argv 0]
set prompt [lindex $argv 1]
log_user 0
set env(TERM) xterm-256color
spawn -noecho $agy --remote-agent --project [lindex $argv 3] --model [lindex $argv 4] --effort high --dangerously-skip-permissions --log-file [lindex $argv 2] -i $prompt
stty rows 50 columns 160 < $spawn_out(slave,name)
set timeout 90
expect {
  "trust this folder" { send "\r"; exp_continue }
  "Project Not Found" { puts "project not found"; exit 1 }
  eof { puts "agy exited early"; exit 1 }
  timeout {}
}
exec kill [exp_pid]
EXP
grep -oE 'Created conversation [0-9a-f-]+' "$3" | head -1 | cut -d' ' -f3 | grep . || { echo "no conversation id in $3" >&2; exit 1; }
