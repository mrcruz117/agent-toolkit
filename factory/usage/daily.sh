#!/usr/bin/env bash
set -euo pipefail
usage() { echo "usage: daily.sh [install | claude-plan [<repo-name>...] | --post <repo-name> <rows.json> | <repo-name>...]   (no names: every ~/.factory/*.env with USAGE_CHANNEL)" >&2; exit 2; }
DIR=$HOME/.factory
OUT=$DIR/usage
HERE=$(cd "$(dirname "$0")" && pwd)
LABEL=com.factory.usage
PLIST=$HOME/Library/LaunchAgents/$LABEL.plist
mkdir -p "$OUT"

if [ "${1:-}" = install ]; then
  cat > "$PLIST" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$LABEL</string>
  <key>ProgramArguments</key><array><string>/bin/bash</string><string>$HERE/daily.sh</string></array>
  <key>EnvironmentVariables</key><dict><key>PATH</key><string>$PATH</string></dict>
  <key>StartCalendarInterval</key><dict><key>Hour</key><integer>8</integer><key>Minute</key><integer>30</integer></dict>
  <key>StandardOutPath</key><string>$OUT/daily.out</string>
  <key>StandardErrorPath</key><string>$OUT/daily.err</string>
</dict>
</plist>
PLIST
  launchctl bootout "gui/$(id -u)/$LABEL" 2>/dev/null || true
  launchctl bootstrap "gui/$(id -u)" "$PLIST"
  echo "installed $LABEL (daily 08:30)"
  exit 0
fi
if [ "${1:-}" = claude-plan ]; then
  shift; names=("$@")
  if [ ${#names[@]} -eq 0 ]; then
    for f in "$DIR"/*.env; do grep -q '^USAGE_CHANNEL=' "$f" && names+=("$(basename "$f" .env)"); done
  fi
  file=factory-usage-claude-$(date +%Y%m%d).json
  printf '(() => { window.__usageDone = null; (async () => { const r = {};\n'
  for n in "${names[@]}"; do
    ( . "$DIR/$n.env"
      node "$HERE/collect.mjs" "$n" --since "$(date -u -v-48H +%Y-%m-%dT%H:%M:%SZ)" --channel "${USAGE_CHANNEL:?}" \
        --prefixes "${USAGE_PREFIXES:-$LINEAR_TEAM}" --plan | jq -r --arg n "$n" '"r[\($n | tojson)] = await \(.claude.expression);"' )
  done
  printf 'r._limits = { claude: await (%s)().catch(() => null) };\n' "$(cat "$HERE/page/claude-limit.js")"
  printf '%s\n' "const a = document.createElement(\"a\"); a.href = URL.createObjectURL(new Blob([JSON.stringify(r)], { type: \"application/json\" })); a.download = \"$file\"; a.click();" \
    'return Object.entries(r).map(([k, v]) => k + " " + Object.keys(v).length).join(", "); })().then(m => { window.__usageDone = "saved: " + m }, e => { window.__usageDone = "error: " + e }); return "started" })()'
  exit 0
fi
if [ "${1:-}" = --post ]; then
  [ $# -eq 3 ] || usage
  POST_ONLY=1
fi
case "${1:-}" in --post) ;; -*) usage ;; esac

names=()
[ -n "${POST_ONLY:-}" ] || names=("$@")
if [ ${#names[@]} -eq 0 ]; then
  for f in "$DIR"/*.env; do grep -q '^USAGE_CHANNEL=' "$f" && names+=("$(basename "$f" .env)"); done
fi
[ ${#names[@]} -gt 0 ] || [ -n "${POST_ONLY:-}" ] || { echo "no repo env has USAGE_CHANNEL" >&2; exit 1; }

dl=$(ls -t "$HOME"/Downloads/factory-usage-claude-$(date +%Y%m%d)*.json 2>/dev/null | head -1 || true)
[ -n "$dl" ] && mv "$dl" "$OUT/claude-$(date +%Y%m%d).json" && rm -f "$HOME"/Downloads/factory-usage-claude-*.json
UNTIL=$(date -u +%Y-%m-%dT%H:%M:%SZ)
SINCE=$(date -u -v-48H +%Y-%m-%dT%H:%M:%SZ)
FAILED=0

env_of() { . "$DIR/$1.env"; : "${LINEAR_TEAM:?}" "${LINEAR_API_KEY:?}" "${USAGE_CHANNEL:?}"; }

collect() (
  set -euo pipefail
  NAME=$1
  env_of "$NAME"
  json=$OUT/$NAME-$(date +%Y%m%d).json
  cl=$OUT/$NAME-claude-$(date +%Y%m%d).json claude=()
  [ -s "$OUT/claude-$(date +%Y%m%d).json" ] && jq -e --arg n "$NAME" '.[$n] // empty' "$OUT/claude-$(date +%Y%m%d).json" > "$cl" && claude=(--claude "$cl")
  timeout 900 node "$HERE/collect.mjs" "$NAME" --since "$SINCE" --until "$UNTIL" --channel "$USAGE_CHANNEL" \
    --prefixes "${USAGE_PREFIXES:-$LINEAR_TEAM}" ${claude[@]+"${claude[@]}"} --json --show > "$json.tmp"
  mv "$json.tmp" "$json"
)

card() {
  local all=()
  for f in "$DIR"/*.env; do grep -q '^USAGE_CHANNEL=' "$f" && all+=("$(basename "$f" .env)=$(sed -n 's/^PROJECT_NAME=//p' "$f" | tr -d '"')"); done
  PNG=$OUT/card-$(date +%Y%m%d).png
  rm -f "$PNG"
  timeout 300 node "$HERE/card.mjs" "$PNG" "${all[@]}" || { echo "$(date -u +%FT%TZ) card failed; posting raw data only" >&2; PNG=; FAILED=1; }
}

post() (
  set -euo pipefail
  NAME=$1 json=$2
  env_of "$NAME"
  linear() {
    jq -n --arg q "$1" --argjson v "$2" '{query: $q, variables: $v}' |
      timeout 60 curl -fsS https://api.linear.app/graphql -H "Authorization: $LINEAR_API_KEY" \
        -H 'Content-Type: application/json' --data-binary @- | jq -e 'if .errors then error(.errors[0].message) else .data end'
  }
  issue=$(linear 'query($k: String!) { issues(filter: {team: {key: {eq: $k}}, title: {eq: "usage"}, state: {type: {nin: ["completed", "canceled"]}}}) { nodes { id } } }' \
    "$(jq -nc --arg k "$LINEAR_TEAM" '{k: $k}')" | jq -r '.issues.nodes[0].id // empty')
  [ -n "$issue" ] || { echo "$NAME: no open Linear issue 'usage' in $LINEAR_TEAM (run setup.sh)" >&2; exit 1; }
  img=
  if [ -n "$PNG" ]; then
    up=$(linear 'mutation($s: Int!, $f: String!) { fileUpload(contentType: "image/png", filename: $f, size: $s) { uploadFile { uploadUrl assetUrl headers { key value } } } }' \
      "$(jq -nc --argjson s "$(stat -f%z "$PNG")" --arg f "usage-$(date +%Y%m%d).png" '{s: $s, f: $f}')")
    h=()
    while IFS= read -r kv; do h+=(-H "$kv"); done < <(jq -r '.fileUpload.uploadFile.headers[] | "\(.key): \(.value)"' <<<"$up")
    timeout 60 curl -fsS -X PUT "$(jq -r '.fileUpload.uploadFile.uploadUrl' <<<"$up")" -H 'Content-Type: image/png' \
      -H 'Cache-Control: public, max-age=31536000' ${h[@]+"${h[@]}"} --data-binary @"$PNG" >/dev/null
    img=$(jq -r '.fileUpload.uploadFile.assetUrl' <<<"$up")
  fi
  body=$(jq -r --arg img "$img" -f "$HERE/comment.jq" "$json")
  linear 'mutation($i: CommentCreateInput!) { commentCreate(input: $i) { success } }' \
    "$(jq -nc --arg id "$issue" --arg b "$body" '{i: {issueId: $id, body: $b}}')" >/dev/null || exit 1
  echo "$(date -u +%FT%TZ) $NAME: $(jq '.rows | length' "$json") rows posted${img:+ with card}"
)

if [ -n "${POST_ONLY:-}" ]; then card; post "$2" "$3"; exit; fi
ok=()
for n in "${names[@]}"; do collect "$n" && ok+=("$n") || { echo "$(date -u +%FT%TZ) $n: collect failed" >&2; FAILED=1; }; done
card
for n in ${ok[@]+"${ok[@]}"}; do post "$n" "$OUT/$n-$(date +%Y%m%d).json" || { echo "$(date -u +%FT%TZ) $n: post failed" >&2; FAILED=1; }; done
exit $FAILED
