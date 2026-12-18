#!/usr/bin/env bash
# Find this repo's remote Gemini runs that wait on a question or a permission prompt, and post each one to Linear once.
# Antigravity only reports a run as waiting once a client opens it, so this opens each recent run in agentview.
set -uo pipefail
NAME=$1
DIR=$HOME/.factory
. "$DIR/$NAME.env"
: "${REPO:?}" "${LINEAR_TEAM:?}" "${LINEAR_API_KEY:?}"
T=${TMUX_BIN:-/opt/homebrew/bin/tmux}
AGY=${AGY:-$HOME/.local/bin/agy}
LOG=$DIR/factory-$NAME.log
SEEN=$DIR/gemini-waiting-$NAME.seen
S=gw-$NAME
log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*" >> "$LOG"; }
linear() {
  jq -n --arg q "$1" --argjson v "$2" '{query: $q, variables: $v}' |
    timeout 60 curl -fsS https://api.linear.app/graphql -H "Authorization: $LINEAR_API_KEY" \
      -H 'Content-Type: application/json' --data-binary @- | jq -e 'if .errors then error(.errors[0].message) else .data end'
}
cap() { $T capture-pane -p -t "$S"; }
row() { cap | grep -m1 '›' | sed 's/│.*//' | tr -s ' '; }
pane() { cap | sed 's/^[^│]*│//'; }
WAIT_RE='Question [0-9]+/[0-9]+:|Allow [a-z ]*access|Yes, allow this time|Waiting for user input'

alert() {  # title, screen text
  local title=$1 text=$2 key ticket q body id
  key=$(printf '%s\n%s' "$title" "$(grep -E "$WAIT_RE" <<<"$text" | head -3)" | shasum | cut -c1-16)
  grep -qx "$key" "$SEEN" 2>/dev/null && return
  q=$(grep -v '^ *$' <<<"$text" | grep -vE '│|[▀▄]' | grep -vE '^ *(─|esc to cancel|↑/↓|\? for shortcuts)' | tail -10 | sed 's/ *$//')
  ticket=$( { printf "%s\n" "$title"; grep -oE "Ticket: $LINEAR_TEAM-[0-9]+" <<<"$text"; } | grep -oE "\b$LINEAR_TEAM-[0-9]+\b" | head -1)
  body=$(printf 'A Gemini run is waiting for an answer and will not continue on its own.\n\nRun: %s\n\n```\n%s\n```\n\nAnswer it in Antigravity (`agy agentview --remote-agent`), or stop it.' "$title" "$q")
  if [ -n "$ticket" ]; then
    id=$(linear 'query($i: String!) { issue(id: $i) { id } }' "$(jq -nc --arg i "$ticket" '{i: $i}')" | jq -r '.issue.id // empty')
    [ -n "$id" ] && linear 'mutation($i: CommentCreateInput!) { commentCreate(input: $i) { success } }' \
      "$(jq -nc --arg id "$id" --arg b "$body" '{i: {issueId: $id, body: $b}}')" >/dev/null || { log "gemini waiting: comment on $ticket failed"; return; }
    log "gemini waiting: $title, posted on $ticket"
  else
    linear 'mutation($i: IssueCreateInput!) { issueCreate(input: $i) { issue { identifier } } }' \
      "$(linear 'query($k: String!) { teams(filter: {key: {eq: $k}}) { nodes { id labels(filter: {name: {eq: "health"}}) { nodes { id } } } } }' "$(jq -nc --arg k "$LINEAR_TEAM" '{k: $k}')" |
        jq -c --arg ti "gemini run waiting: $title" --arg d "$body" '.teams.nodes[0] | {i: {teamId: .id, title: $ti, description: $d, labelIds: [.labels.nodes[0].id // empty]}}')" >/dev/null ||
      { log "gemini waiting: alert for $title failed"; return; }
    log "gemini waiting: $title, alert filed"
  fi
  echo "$key" >> "$SEEN"
}

cd "$HOME" || exit 1
$T kill-session -t "$S" 2>/dev/null
$T new-session -d -s "$S" -x 200 -y 60 "$AGY agentview --remote-agent"
trap '$T kill-session -t "$S" 2>/dev/null' EXIT
sleep 20
cap | grep -q 'trust this folder' && { $T send-keys -t "$S" Enter; sleep 10; }
$T send-keys -t "$S" Escape
opened=""
for _ in $(seq 1 40); do
  $T send-keys -t "$S" Down; sleep 0.5
  r=$(row)
  case "$r" in *"Show more"*|*older*|"") break ;; esac
  age=$(grep -oE '[0-9]+[mhd] *$' <<<"$r" | tr -d ' ')
  case "$age" in *m|[1-5]h) ;; *) continue ;; esac
  title=$(sed -E 's/^ *› *[●◆]? *//; s/ *[0-9]+[mhd] *$//' <<<"$r")
  case "$opened" in *"|$title|"*) continue ;; esac
  opened="$opened|$title|"
  $T send-keys -t "$S" Enter; sleep 10
  text=$(pane)
  if grep -q "remote · $REPO " <<<"$text" && grep -qE "$WAIT_RE" <<<"$text"; then alert "$title" "$text"; fi
  $T send-keys -t "$S" M-[; sleep 1
  row | grep -q '›' || { log "gemini waiting: lost the agent list, stopped"; break; }
done
