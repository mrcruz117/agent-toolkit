#!/usr/bin/env bash
set -euo pipefail
[ $# -eq 3 ] || { echo "usage: agy-remote.sh <owner/repo> <prompt-file> <cli-log>   (prints the conversation id)" >&2; exit 2; }
AGY=${AGY:-$HOME/.local/bin/agy}
MODEL=${GEMINI_MODEL:-gemini-4-neon-high}
cd "$(dirname "$3")"
# Antigravity sometimes answers "Project Not Found" for a project that exists; it clears within a minute.
for try in 1 2 3; do
set +e
expect -f - "$AGY" "$(cat "$2")" "$3" "$1" "$MODEL" <<'EXP' >&2
set agy [lindex $argv 0]
set prompt [lindex $argv 1]
log_user 0
set env(TERM) xterm-256color
spawn -noecho $agy --remote-agent --project [lindex $argv 3] --model [lindex $argv 4] --dangerously-skip-permissions --log-file [lindex $argv 2] -i $prompt
stty rows 50 columns 160 < $spawn_out(slave,name)
set timeout 90
expect {
  "trust this folder" { send "\r"; exp_continue }
  "Project Not Found" { puts "project not found"; exit 3 }
  eof { puts "agy exited early"; exit 1 }
  timeout {}
}
# The run's log name as its title is how archive.sh finds the session later.
send "/rename [file rootname [file tail [lindex $argv 2]]]"
sleep 1
send "\r"
expect -timeout 10 "renamed to"
exec kill [exp_pid]
EXP
rc=$?; set -e
[ $rc = 3 ] && [ $try -lt 3 ] && { sleep 60; continue; }
[ $rc = 0 ] || exit 1
break
done
err=$(grep -m1 -oE 'SendUserMessage failed: .*' "$3") && { echo "Antigravity refused the run: ${err#SendUserMessage failed: }" >&2; exit 1; }
grep -oE 'Created conversation [0-9a-f-]+' "$3" | head -1 | cut -d' ' -f3 | grep . || { echo "no conversation id in $3" >&2; exit 1; }
