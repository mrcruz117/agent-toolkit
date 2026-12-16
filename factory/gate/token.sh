#!/usr/bin/env bash
set -euo pipefail
[ $# -eq 3 ] || { echo "usage: token.sh <owner/repo> <app-id> <key.pem>" >&2; exit 2; }
REPO=$1 APP_ID=$2 KEY=$3
b64() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }
now=$(date +%s)
head=$(printf '{"alg":"RS256","typ":"JWT"}' | b64)
body=$(printf '{"iat":%d,"exp":%d,"iss":"%s"}' $((now - 60)) $((now + 540)) "$APP_ID" | b64)
sig=$(printf '%s.%s' "$head" "$body" | openssl dgst -sha256 -sign "$KEY" -binary | b64)
jwt="$head.$body.$sig"
call() { timeout 30 curl -fsS -H "Authorization: Bearer $jwt" -H "Accept: application/vnd.github+json" "$@"; }
inst=$(call "https://api.github.com/repos/$REPO/installation" | jq -r .id)
call -X POST "https://api.github.com/app/installations/$inst/access_tokens" | jq -r .token
