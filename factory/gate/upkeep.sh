#!/usr/bin/env bash
set -euo pipefail
LABEL=com.factory.triage-upkeep
DIR=$HOME/.factory/upkeep
PLIST=$HOME/Library/LaunchAgents/$LABEL.plist
AGY=${AGY:-$HOME/.local/bin/agy}
mkdir -p "$DIR"

if [ "${1:-}" = install ]; then
  cat > "$PLIST" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$LABEL</string>
  <key>ProgramArguments</key><array><string>/bin/bash</string><string>$(cd "$(dirname "$0")" && pwd)/upkeep.sh</string></array>
  <key>StartCalendarInterval</key><dict><key>Hour</key><integer>9</integer><key>Minute</key><integer>0</integer></dict>
  <key>StandardOutPath</key><string>$DIR/launchd.out</string>
  <key>StandardErrorPath</key><string>$DIR/launchd.err</string>
</dict>
</plist>
PLIST
  launchctl bootout "gui/$(id -u)/$LABEL" 2>/dev/null || true
  launchctl bootstrap "gui/$(id -u)" "$PLIST"
  echo "installed $LABEL"
  exit 0
fi

PROMPT="First: for each open PR in this repo whose body has 'Ticket: TRI-1' and whose latest Codex review says VERDICT: FAIL, fix the findings and push to that PR. Then run the upkeep skill in .agents/skills/upkeep/SKILL.md for this repo (mrcruz117/triage). PRs: small, one concern each, base branch lab, and the body must include the line 'Ticket: TRI-1'. Report: one comment for this run on Linear issue TRI-1; if you cannot reach Linear, comment on the pinned GitHub issue titled 'upkeep' in this repo (create and pin it if missing). Work unattended; do not wait for replies."
LOG=$DIR/run-$(date +%Y%m%d-%H%M).log
cd "$DIR"
expect -f - "$AGY" "$PROMPT" "$LOG" <<'EXP'
set agy [lindex $argv 0]
set prompt [lindex $argv 1]
log_user 0
log_file -noappend [lindex $argv 2]
set env(TERM) xterm-256color
spawn -noecho $agy --remote-agent --project mrcruz117/triage --model gemini-4-neon-high --effort high --dangerously-skip-permissions -i $prompt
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
echo "started: $LOG"
