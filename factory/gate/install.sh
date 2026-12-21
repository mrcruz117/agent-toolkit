#!/usr/bin/env bash
set -euo pipefail
[ $# -ge 1 ] && [ $# -le 3 ] || { echo "usage: install.sh <repo-name> [--go [release-dir]]   (no --go: the shell gate)" >&2; exit 2; }
NAME=$1
HERE=$(cd "$(dirname "$0")" && pwd)
DIR=$HOME/.factory
LABEL=com.factory.$NAME
PLIST=$HOME/Library/LaunchAgents/$LABEL.plist
LINK=$DIR/gate-$NAME
[ -f "$DIR/$NAME.env" ] || { echo "missing $DIR/$NAME.env" >&2; exit 1; }
[ -f "$DIR/gate-app.pem" ] || { echo "missing $DIR/gate-app.pem" >&2; exit 1; }
chmod 600 "$DIR/gate-app.pem"
CODEX=$(sed -n 's/^CODEX=//p' "$DIR/$NAME.env" | tail -1 | sed -E "s/^\"(.*)\"$/\1/; s/^'(.*)'$/\1/")
for bin in gh jq openssl curl git timeout "${CODEX:-codex}"; do command -v "$bin" >/dev/null || { echo "missing $bin on PATH" >&2; exit 1; }; done
path=$(for bin in gh jq openssl curl git timeout "${CODEX:-codex}"; do dirname "$(command -v "$bin")"; done | awk '!seen[$0]++' | paste -sd: -):/usr/bin:/bin

plist() {
  local label=$1 file=$2 interval=$3 out=$4; shift 4
  local args=""
  for a in "$@"; do args="$args<string>$a</string>"; done
  mkdir -p "$(dirname "$file")"
  cat > "$file" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$label</string>
  <key>ProgramArguments</key><array>$args</array>
  <key>EnvironmentVariables</key><dict><key>PATH</key><string>$path</string></dict>
  <key>StartInterval</key><integer>$interval</integer>
  <key>RunAtLoad</key><true/>
  <key>StandardOutPath</key><string>$DIR/$out.out</string>
  <key>StandardErrorPath</key><string>$DIR/$out.err</string>
</dict>
</plist>
PLIST
  launchctl bootout "gui/$(id -u)/$label" 2>/dev/null || true
  launchctl bootstrap "gui/$(id -u)" "$file"
}

if [ "${2:-}" = --go ]; then
  release=${3:-$(ls -d "$DIR"/releases/*/ 2>/dev/null | sort | tail -1)}
  release=${release%/}
  [ -x "$release/gate/gate" ] || { echo "no release at ${release:-$DIR/releases}; run release.sh" >&2; exit 1; }
  ln -sfn "$release" "$LINK"
  plist "$LABEL" "$PLIST" 60 "factory-$NAME" "$LINK/gate/gate" "$NAME"
  plist com.factory.watchdog "$HOME/Library/LaunchAgents/com.factory.watchdog.plist" 300 watchdog "$LINK/gate/gate" watchdog
  echo "installed $LABEL on $(basename "$release"); log: $DIR/factory-$NAME.log"
  exit 0
fi
[ $# -eq 1 ] || { echo "usage: install.sh <repo-name> [--go [release-dir]]" >&2; exit 2; }
rm -f "$LINK"
plist "$LABEL" "$PLIST" 60 "factory-$NAME" /bin/bash "$HERE/factory.sh" "$NAME"
echo "installed $LABEL (shell gate); log: $DIR/factory-$NAME.log"
