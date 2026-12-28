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
  <key>StartCalendarInterval</key><dict><key>Hour</key><integer>1</integer><key>Minute</key><integer>0</integer></dict>
  <key>StandardOutPath</key><string>$RUNS/$NAME.out</string>
  <key>StandardErrorPath</key><string>$RUNS/$NAME.err</string>
</dict>
</plist>
PLIST
  launchctl bootout "gui/$(id -u)/$LABEL" 2>/dev/null || true
  launchctl bootstrap "gui/$(id -u)" "$PLIST"
  echo "installed $LABEL (daily 01:00, near the end of the Antigravity day so builds get its cloud time first)"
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
    "$(jq -nc --arg t "$TEAM" '{i: {teamId: $t, title: "upkeep", description: "Daily upkeep. Covers both the report from each scheduled upkeep run (one comment per run) and the small PRs that run opens.\n\nIn scope for upkeep PRs, one concern each: fixing review findings on open upkeep PRs; speed-ups that keep behaviour the same; lint and type fixes; fixing failing or flaky tests; removing dead code. The upkeep skill in .agents/skills/upkeep/SKILL.md defines the work. New features and design changes are out of scope."}}')" | jq -r .issueCreate.issue.identifier)
fi

PROMPT="First: for each open PR in this repo whose body has 'Ticket: $TICKET' and whose latest Codex review says VERDICT: FAIL, fix the findings and push to that PR. Then run the upkeep skill in .agents/skills/upkeep/SKILL.md for this repo ($REPO). PRs: small, one concern each, base branch ${INTEGRATION:-dev}, and the body must include the line 'Ticket: $TICKET'. Report: one comment for this run on Linear issue $TICKET; if you cannot reach Linear, comment on the pinned GitHub issue titled 'upkeep' in this repo (create and pin it if missing). Work unattended; do not wait for replies."
start_run() {
  date +%s > "$RUNS/$NAME.started"
  printf '%s' "$PROMPT" > "${LOG%.log}.prompt"
  GEMINI_MODEL=$MODEL AGY=$AGY "$(dirname "$0")/agy-remote.sh" "$REPO" "${LOG%.log}.prompt" "$LOG"
}
# Antigravity caps Gemini's cloud machine time per day. If builds used it up, run right after the reset (midnight Pacific).
# It also caps how many machines run at once; then try again after 20 minutes.
LOG=$RUNS/$NAME-$(date +%Y%m%d-%H%M).log
if ! CONV=$(start_run); then
  grep -q resource_exhausted "$LOG" || exit 1
  rm -f "$RUNS/$NAME.started"
  if grep -q 'running environments' "$LOG"; then
    until=$(( $(date +%s) + 1200 )) why="too many of Gemini's cloud machines are running"
  else
    until=$(TZ=America/Los_Angeles date -j -f '%Y-%m-%d %H:%M' "$(TZ=America/Los_Angeles date -v+1d +%Y-%m-%d) 00:05" +%s) why="Gemini's daily cloud time is used up"
  fi
  echo "$NAME upkeep: $why; starting at $(date -r "$until" '+%H:%M %Z')"
  sleep $(( until - $(date +%s) ))
  LOG=$RUNS/$NAME-$(date +%Y%m%d-%H%M).log
  CONV=$(start_run)
fi
echo "started $NAME upkeep ($TICKET): conversation $CONV, log $LOG"
