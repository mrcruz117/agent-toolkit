#!/usr/bin/env bash
set -uo pipefail

[ $# -eq 1 ] || { echo "usage: gemini.sh <repo-name>" >&2; exit 2; }
NAME=$1
FACTORY=$(cd "$(dirname "$0")/.." && pwd)
DIR=$HOME/.factory
. "$DIR/$NAME.env"
: "${REPO:?}" "${INTEGRATION:?}" "${LINEAR_API_KEY:?}" "${LINEAR_TEAM:?}"
MODEL=${GEMINI_MODEL:-gemini-4-neon-high}
LABEL=${GEMINI_LABEL:-gemini}
AGENTAPI=${AGENTAPI:-$HOME/.gemini/antigravity/bin/agentapi}
BRAIN=$HOME/.gemini/antigravity/brain
WORK=${GEMINI_WORK:-$HOME/factory-work}/$NAME
STATE=$DIR/gemini-$NAME.tsv
LOG=$DIR/gemini-$NAME.log
LOCK=$DIR/gemini-$NAME.lock

log() { printf '%s %s\n' "$(date -u +%FT%TZ)" "$*" >> "$LOG"; }

if ! mkdir "$LOCK" 2>/dev/null; then
  [ -n "$(find "$LOCK" -maxdepth 0 -mmin +30 2>/dev/null)" ] || exit 0
  log "stale lock removed"; rmdir "$LOCK"; mkdir "$LOCK"
fi
trap 'rmdir "$LOCK"' EXIT
touch "$STATE"

pid=$(pgrep -f 'sidecar_sdk/register' | head -1)
[ -n "$pid" ] || { log "Antigravity is not running"; exit 0; }
eval "$(ps eww -o command= -p "$pid" | tr ' ' '\n' |
  grep -E '^(ANTIGRAVITY_CSRF_TOKEN|ANTIGRAVITY_LS_ADDRESS)=[A-Za-z0-9:._-]+$' | sed 's/^/export /')"
: "${ANTIGRAVITY_CSRF_TOKEN:?}" "${ANTIGRAVITY_LS_ADDRESS:?}"

linear() {
  local v=${2:-'{}'}
  jq -n --arg q "$1" --argjson v "$v" '{query: $q, variables: $v}' |
    timeout 60 curl -fsS https://api.linear.app/graphql -H "Authorization: $LINEAR_API_KEY" \
      -H 'Content-Type: application/json' --data-binary @-
}

issue_text() {
  linear 'query($id: String!) { issue(id: $id) { identifier title description } }' "{\"id\":\"$1\"}" |
    jq -er '.data.issue | select(.) | "\(.identifier) \(.title)\n\n\(.description // "")"'
}

open_blockers() {
  linear 'query($id: String!) { issue(id: $id) { description inverseRelations { nodes { type issue { identifier state { type } } } } } }' "{\"id\":\"$1\"}" |
    jq -r '.data.issue as $i |
      [$i.inverseRelations.nodes[] | select(.type == "blocks" and (.issue.state.type | IN("completed", "canceled") | not)) | .issue.identifier] +
      [($i.description // "") | capture("Blocked by:(?<b>[^\n]*)").b // "" | scan("[A-Z][A-Z0-9]*-[0-9]+")] | unique | .[]' |
    while read -r ref; do
      linear 'query($id: String!) { issue(id: $id) { identifier state { type } } }' "{\"id\":\"$ref\"}" |
        jq -r '.data.issue | select(.state.type | IN("completed", "canceled") | not) | .identifier'
    done
}

start_state() {
  linear 'query($t: String!) { workflowStates(filter: { team: { key: { eq: $t } }, type: { eq: "started" } }) { nodes { id name position } } }' "{\"t\":\"$LINEAR_TEAM\"}" |
    jq -r '.data.workflowStates.nodes | sort_by(.position) | .[0].id'
}

prompt() {
  local id=$1 dir=$2 branch=$3 tbody spec sbody skill
  skill=$(sed '1,/^---$/{/^---$/!d;};1,/^---$/d' "$FACTORY/skills/implement/SKILL.md")
  tbody=$(issue_text "$id")
  spec=$(grep -oE 'Spec:[^A-Z]*[A-Z][A-Z0-9]*-[0-9]+' <<<"$tbody" | grep -oE '[A-Z][A-Z0-9]*-[0-9]+$' | head -1)
  sbody=none
  [ -n "$spec" ] && sbody=$(issue_text "$spec")
  printf '%s\n\n' \
    "You are the builder for ticket $id. Work only in $dir, a clone of $REPO, on branch $branch (already checked out from origin/$INTEGRATION). Follow these instructions (the implement skill):" \
    "$skill" \
    "Factory specifics (these override the PR and Report sections above):
- You have no GitHub access. Commit on $branch; never push. The worker that started you pushes and opens the PR.
- Write the PR body to $dir/.git/factory-pr.md (not committed): what changed, then the commands you ran and their results.
- When the work is committed, end your turn with one line: \"READY\". If only a human can unblock you: \"STUCK: <reason>\".
- Review findings arrive as new messages in this conversation. Fix them with new commits on $branch, then end with READY again.
- Never change files under .claude/, .agents/, AGENTS.md or CLAUDE.md.${GEMINI_NOTES:+
- $GEMINI_NOTES}" \
    "The ticket, from the tracker (the contract):" "$tbody" \
    "Its spec:" "$sbody"
}

tokens() {
  local f=$BRAIN/$1/.system_generated/logs/transcript_full.jsonl
  [ -f "$f" ] || { echo "in=? out=?"; return; }
  jq -rs '[.[] | select(.type == "PLANNER_RESPONSE")] |
    "steps=\(length) in=\(map(.input_tokens // 0 | tonumber) | add // 0) cached=\(map(.cache_read_tokens // 0 | tonumber) | add // 0) out=\(map(.output_tokens // 0 | tonumber) | add // 0) model=\(last.model // "?")"' "$f"
}

pickup() {
  local id dir branch conv state
  linear 'query($t: String!, $l: String!) { issues(filter: { team: { key: { eq: $t } }, labels: { name: { eqIgnoreCase: $l } }, state: { type: { eq: "unstarted" } } }, first: 20) { nodes { identifier } } }' \
    "{\"t\":\"$LINEAR_TEAM\",\"l\":\"$LABEL\"}" | jq -r '.data.issues.nodes[].identifier' |
  while read -r id; do
    grep -q "^$id	" "$STATE" && continue
    [ -z "$(open_blockers "$id")" ] || continue
    dir=$WORK/$id branch=gemini/$(tr A-Z a-z <<<"$id")
    rm -rf "$dir"; mkdir -p "$WORK"
    if ! { git clone -q "https://github.com/$REPO" "$dir" &&
           git -C "$dir" checkout -q -b "$branch" "origin/$INTEGRATION" &&
           git -C "$dir" config user.name "${GIT_NAME:-mrcruz117}" &&
           git -C "$dir" config user.email "${GIT_EMAIL:-mrcruz117@users.noreply.github.com}"; }; then
      log "$id clone failed"; continue
    fi
    conv=$(prompt "$id" "$dir" "$branch" | { p=$(cat); timeout 120 "$AGENTAPI" new-conversation --model="$MODEL" --title="$id" "$p"; } |
      jq -r '.response.newConversation.conversationId // empty')
    [ -n "$conv" ] || { log "$id start failed"; continue; }
    state=$(start_state)
    linear 'mutation($id: String!, $s: String!) { issueUpdate(id: $id, input: { stateId: $s }) { success } }' \
      "{\"id\":\"$id\",\"s\":\"$state\"}" >/dev/null
    printf '%s\t%s\t%s\t%s\t%s\n' "$id" "$conv" "$branch" "$(date +%s)" 0 >> "$STATE"
    log "$id start conv=$conv model=$MODEL skill=$(git -C "$FACTORY" log -1 --format=%h -- skills/implement/SKILL.md)$(git -C "$FACTORY" diff --quiet -- skills/implement/SKILL.md || echo +dirty)"
  done
}

last_reply() {
  local f=$BRAIN/$1/.system_generated/logs/transcript_full.jsonl
  [ -f "$f" ] && jq -rs '[.[] | select(.type == "PLANNER_RESPONSE" and (.tool_calls // "") == "")] | last | .content // ""' "$f" | tail -1
}

publish() {
  local id=$1 dir=$2 branch=$3 n=$4 head body
  head=$(git -C "$dir" rev-parse HEAD)
  [ "$head" != "$(git -C "$dir" rev-parse "origin/$INTEGRATION")" ] || return 1
  [ "$head" != "$(git -C "$dir" rev-parse -q --verify "origin/$branch" 2>/dev/null)" ] || return 1
  git -C "$dir" push -q -f origin "$branch" || { log "$id push failed"; return 1; }
  log "$id pushed ${head:0:7}"
  [ -n "$n" ] && return 0
  body="Closes $id

$(cat "$dir/.git/factory-pr.md" 2>/dev/null)"
  timeout 60 gh pr create -R "$REPO" --base "$INTEGRATION" --head "$branch" \
    --title "$(git -C "$dir" log -1 --format=%s "$branch") ($id)" --body "$body" >/dev/null &&
    log "$id pr opened" || log "$id pr create failed"
}

follow() {
  local id conv branch started seen pr review n st held tmp reply dir
  tmp=$(mktemp)
  while IFS=$'\t' read -r id conv branch started seen; do
    dir=$WORK/$id
    n= st= held=
    pr=$(timeout 60 gh pr list -R "$REPO" --head "$branch" --state all --json number,state,labels \
      --jq '.[0] | select(.) | "\(.number) \(.state) \([.labels[].name] | index("needs-human") != null)"')
    read -r n st held <<<"$pr"
    if [ "${st:-}" = MERGED ]; then
      log "$id merged #$n after $(( $(date +%s) - started ))s conv=$conv $(tokens "$conv")"
      continue
    fi
    reply=$(last_reply "$conv")
    case $reply in
      READY*) [ "$seen" = stuck ] && seen=0; publish "$id" "$dir" "$branch" "$n" ;;
      STUCK*) [ "$seen" = stuck ] || { log "$id stuck: ${reply#STUCK: }"; seen=stuck; } ;;
    esac
    if [ -n "${n:-}" ] && [ "$st" = OPEN ] && [ "$held" = false ] && [ "$seen" != stuck ]; then
      review=$(timeout 60 gh api "repos/$REPO/pulls/$n/reviews?per_page=100" \
        --jq "[.[] | select(.id > ${seen:-0}) | select(.body | startswith(\"**Codex review**\")) | select(.body | rtrimstr(\"\\n\") | endswith(\"VERDICT: FAIL\"))] | last | select(.) | \"\\(.id)\\t\\(.body | @base64)\"")
      if [ -n "$review" ]; then
        seen=${review%%$'\t'*}
        git -C "$dir" fetch -q origin "$branch" && git -C "$dir" merge -q --ff-only "origin/$branch" 2>/dev/null
        timeout 120 "$AGENTAPI" send-message "$conv" "Review of PR #$n failed. Fix each finding or dismiss it with proof, commit, then end with READY:

$(printf '%s' "${review#*$'\t'}" | openssl base64 -d -A)" >/dev/null &&
          log "$id review $seen sent to conv=$conv"
      fi
    fi
    printf '%s\t%s\t%s\t%s\t%s\n' "$id" "$conv" "$branch" "$started" "$seen" >> "$tmp"
  done < "$STATE"
  mv "$tmp" "$STATE"
}
follow
pickup
