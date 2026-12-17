#!/usr/bin/env bash
set -euo pipefail

usage() { echo "usage: new.sh [--check] [--codex-env <id>] <owner/repo> [linear-team-key]" >&2; exit 2; }
CHECK_ONLY=0
CODEX_ID=
REPO=
KEY=
while [ $# -gt 0 ]; do
  case $1 in
    --check) CHECK_ONLY=1 ;;
    --codex-env) [ $# -ge 2 ] || usage; CODEX_ID=$2; shift ;;
    -*) usage ;;
    *) if [ -z "$REPO" ]; then REPO=$1; elif [ -z "$KEY" ]; then KEY=$1; else usage; fi ;;
  esac
  shift
done
case $REPO in */*) ;; *) usage ;; esac
NAME=${REPO#*/}
FACTORY=$(cd "$(dirname "$0")" && pwd)
DIR=$HOME/.factory
ENV_FILE=$DIR/$NAME.env
CHECKOUT=$HOME/$NAME
LABEL=com.factory.$NAME
FAILED=0
DRIFT=0

say() { printf '%-8s %s\n' "$1" "$2"; }
ok() { say OK "$1"; }
fail() { say FAIL "$1"; FAILED=1; }
changed() {
  if [ $CHECK_ONLY = 1 ]; then say DRIFT "$1"; DRIFT=1; return 1; fi
  say CHANGED "$1"
}
getv() { sed -n "s/^$1=//p" "$2" 2>/dev/null | tail -1 || true; }
setv() {
  local rest
  rest=$(grep -v "^$1=" "$ENV_FILE" || true)
  printf '%s\n%s=%s\n' "$rest" "$1" "$2" | sed '/^$/d' > "$ENV_FILE.tmp"
  cat "$ENV_FILE.tmp" > "$ENV_FILE"; rm -f "$ENV_FILE.tmp"
}
linear() {
  local vars=${2:-'{}'}
  jq -n --arg q "$1" --argjson v "$vars" '{query: $q, variables: $v}' |
    timeout 60 curl -fsS https://api.linear.app/graphql -H "Authorization: $LINEAR_API_KEY" \
      -H 'Content-Type: application/json' --data-binary @- | jq -e 'if .errors then error(.errors[0].message) else .data end'
}

KEY=${KEY:-$(getv LINEAR_TEAM "$ENV_FILE")}
KEY=$(printf '%s' "${KEY:-$(printf '%s' "$NAME" | tr -cd 'A-Za-z' | cut -c1-3)}" | tr a-z A-Z)
case $KEY in ""|*[!A-Z0-9]*) echo "cannot derive a Linear team key from $NAME; pass one" >&2; exit 2 ;; esac
LINEAR_API_KEY=$(grep -h '^LINEAR_API_KEY=' "$DIR"/*.env 2>/dev/null | head -1 | cut -d= -f2- | sed -E "s/^\"(.*)\"$/\1/; s/^'(.*)'$/\1/" || true)
[ -n "$LINEAR_API_KEY" ] || { echo "FAIL no LINEAR_API_KEY in $DIR/*.env"; exit 1; }

step_repo() {
  timeout 60 gh api "repos/$REPO" --silent || { fail "repo $REPO not found"; exit 1; }
  if [ -d "$CHECKOUT/.git" ]; then ok "clone $CHECKOUT"
  elif changed "clone $REPO to $CHECKOUT"; then timeout 120 gh repo clone "$REPO" "$CHECKOUT" -- -q 2>/dev/null || { fail "clone"; exit 1; }
  fi
  if [ "$(timeout 60 gh api "repos/$REPO/branches" --jq length)" != 0 ]; then ok "initial commit"; return; fi
  changed "initial commit on main" || return 0
  printf '# %s\n' "$NAME" > "$CHECKOUT/README.md"
  git -C "$CHECKOUT" symbolic-ref HEAD refs/heads/main
  git -C "$CHECKOUT" add README.md
  git -C "$CHECKOUT" commit -q -m "Initial commit"
  timeout 120 git -C "$CHECKOUT" push -q -u origin main || { fail "push initial commit"; exit 1; }
}

step_linear() {
  local id
  id=$(linear 'query($k: String!) { teams(filter: {key: {eq: $k}}) { nodes { id } } }' "{\"k\": \"$KEY\"}" |
    jq -r '.teams.nodes[0].id // empty') || { fail "linear teams"; return; }
  [ -n "$id" ] && { ok "linear team $KEY"; return; }
  changed "linear team $KEY ($NAME)" || return 0
  linear 'mutation($n: String!, $k: String!) { teamCreate(input: {name: $n, key: $k}) { success } }' \
    "$(jq -nc --arg n "$NAME" --arg k "$KEY" '{n: $n, k: $k}')" >/dev/null || fail "linear teamCreate"
}

step_env() {
  local kv k v
  if [ -f "$ENV_FILE" ]; then ok "env $ENV_FILE"
  else
    changed "create $ENV_FILE from setup-lab.env" || return 0
    (umask 077; cp "$DIR/setup-lab.env" "$ENV_FILE")
    setv CODEX_ENV ""
  fi
  for kv in "REPO=$REPO" "LINEAR_TEAM=$KEY" ${CODEX_ID:+"CODEX_ENV=$CODEX_ID"}; do
    k=${kv%%=*} v=${kv#*=}
    if [ "$(getv "$k" "$ENV_FILE")" = "$v" ]; then ok "env $k"
    elif changed "env $k=$v"; then setv "$k" "$v"
    fi
  done
  if [ "$(ls -l "$ENV_FILE" | cut -c1-10)" = -rw------- ]; then ok "env mode 600"
  elif changed "chmod 600 $ENV_FILE"; then chmod 600 "$ENV_FILE"
  fi
}

step_app() {
  local app_id
  app_id=$(getv APP_ID "$ENV_FILE"); app_id=${app_id:-$(getv APP_ID "$DIR/setup-lab.env")}
  if "$FACTORY/gate/token.sh" "$REPO" "$app_id" "$DIR/gate-app.pem" >/dev/null 2>&1; then ok "github app access"; return; fi
  echo "Add $REPO at https://github.com/settings/installations/193490246 (or set the app to All repositories once)"
  exit 1
}

step_setup() {
  [ -d "$CHECKOUT/.git" ] && [ -f "$ENV_FILE" ] || { say SKIP "setup.sh (needs clone and env)"; return; }
  if [ $CHECK_ONLY = 1 ]; then "$FACTORY/setup.sh" --check "$REPO" "$CHECKOUT" || DRIFT=1
  else "$FACTORY/setup.sh" "$REPO" "$CHECKOUT" || fail "setup.sh"
  fi
}

step_gate() {
  local codex=${CODEX_ID:-$(getv CODEX_ENV "$ENV_FILE")}
  if [ -z "$codex" ]; then
    say MANUAL "Codex cloud environment for $REPO is needed: a Claude session creates it in the ChatGPT web UI (copy setup-lab's settings), then run: new.sh --codex-env <id> $REPO"
    say SKIP "gate install (needs CODEX_ENV)"
    return
  fi
  if launchctl print "gui/$(id -u)/$LABEL" >/dev/null 2>&1; then ok "gate $LABEL"; return; fi
  changed "install gate $LABEL" || return 0
  "$FACTORY/gate/install.sh" "$NAME" || fail "gate install"
}

step_upkeep() {
  [ -f "$ENV_FILE" ] || { say SKIP "upkeep (needs env)"; return; }
  if launchctl print "gui/$(id -u)/$LABEL-upkeep" >/dev/null 2>&1; then ok "upkeep $LABEL-upkeep"; return; fi
  changed "install upkeep $LABEL-upkeep (daily Gemini run)" || return 0
  "$FACTORY/gate/upkeep.sh" "$NAME" install || fail "upkeep install"
}

step_repo
step_linear
step_env
step_app
step_setup
step_gate
step_upkeep

if [ $FAILED = 1 ]; then echo "new: FAILED"; exit 1; fi
if [ $DRIFT = 1 ]; then echo "new: drift (run without --check to fix)"; exit 1; fi
echo "new: clean"
