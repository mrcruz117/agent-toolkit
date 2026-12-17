#!/usr/bin/env bash
set -euo pipefail
usage() { echo "usage: upkeep.sh <repo-name> [install]   (no install: start a run now)" >&2; exit 2; }
[ $# -ge 1 ] || usage
NAME=$1
DIR=$HOME/.factory
. "$DIR/$NAME.env"
: "${REPO:?}" "${LINEAR_TEAM:?}" "${LINEAR_API_KEY:?}"
LABEL=com.factory.$NAME-upkeep
RUNS=$DIR/upkeep
PLIST=$HOME/Library/LaunchAgents/$LABEL.plist
AGY=${AGY:-$HOME/.local/bin/agy}
MODEL=${GEMINI_MODEL:-gemini-4-neon-high}
mkdir -p "$RUNS"

if [ "${2:-}" = install ]; then
  cat > "$PLIST" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$LABEL</string>
  <key>ProgramArguments</key><array><string>/bin/bash</string><string>$(cd "$(dirname "$0")" && pwd)/upkeep.sh</string><string>$NAME</string></array>
  <key>EnvironmentVariables</key><dict><key>PATH</key><string>$PATH</string></dict>
  <key>StartCalendarInterval</key><dict><key>Hour</key><integer>9</integer><key>Minute</key><integer>0</integer></dict>
  <key>StandardOutPath</key><string>$RUNS/$NAME.out</string>
  <key>StandardErrorPath</key><string>$RUNS/$NAME.err</string>
</dict>
</plist>
PLIST
  launchctl bootout "gui/$(id -u)/$LABEL" 2>/dev/null || true
  launchctl bootstrap "gui/$(id -u)" "$PLIST"
  echo "installed $LABEL (daily 09:00)"
  exit 0
fi
[ $# -eq 1 ] || usage

linear() {
  jq -n --arg q "$1" --argjson v "$2" '{query: $q, variables: $v}' |
    timeout 60 curl -fsS https://api.linear.app/graphql -H "Authorization: $LINEAR_API_KEY" \
      -H 'Content-Type: application/json' --data-binary @- | jq -e 'if .errors then error(.errors[0].message) else .data end'
}
read -r TEAM TICKET <<<"$(linear 'query($k: String!) { teams(filter: {key: {eq: $k}}) { nodes { id issues(filter: {title: {eq: "upkeep"}}) { nodes { identifier } } } } }' \
  "$(jq -nc --arg k "$LINEAR_TEAM" '{k: $k}')" | jq -r '.teams.nodes[0] // empty | "\(.id) \(.issues.nodes[0].identifier // "-")"')"
[ -n "$TEAM" ] || { echo "no Linear team $LINEAR_TEAM" >&2; exit 1; }
if [ "$TICKET" = - ]; then
  TICKET=$(linear 'mutation($i: IssueCreateInput!) { issueCreate(input: $i) { issue { identifier } } }' \
    "$(jq -nc --arg t "$TEAM" '{i: {teamId: $t, title: "upkeep", description: "Daily upkeep reports, one comment per run."}}')" | jq -r .issueCreate.issue.identifier)
fi

PROMPT="First: for each open PR in this repo whose body has 'Ticket: $TICKET' and whose latest Codex review says VERDICT: FAIL, fix the findings and push to that PR. Then run the upkeep skill in .agents/skills/upkeep/SKILL.md for this repo ($REPO). PRs: small, one concern each, base branch ${INTEGRATION:-lab}, and the body must include the line 'Ticket: $TICKET'. Report: one comment for this run on Linear issue $TICKET; if you cannot reach Linear, comment on the pinned GitHub issue titled 'upkeep' in this repo (create and pin it if missing). Work unattended; do not wait for replies."
LOG=$RUNS/$NAME-$(date +%Y%m%d-%H%M).log
date +%s > "$RUNS/$NAME.started"
cd "$RUNS"
expect -f - "$AGY" "$PROMPT" "$LOG" "$REPO" "$MODEL" <<'EXP'
set agy [lindex $argv 0]
set prompt [lindex $argv 1]
log_user 0
log_file -noappend [lindex $argv 2]
set env(TERM) xterm-256color
spawn -noecho $agy --remote-agent --project [lindex $argv 3] --model [lindex $argv 4] --effort high --dangerously-skip-permissions -i $prompt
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
echo "started $NAME upkeep ($TICKET): $LOG"
