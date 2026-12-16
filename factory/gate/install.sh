#!/usr/bin/env bash
set -euo pipefail
[ $# -ge 1 ] || { echo "usage: install.sh <repo-name> [gate|gemini]" >&2; exit 2; }
NAME=$1
WORKER=${2:-gate}
GATE=$(cd "$(dirname "$0")" && pwd)/$WORKER.sh
DIR=$HOME/.factory
LABEL=com.factory.$WORKER.$NAME
PLIST=$HOME/Library/LaunchAgents/$LABEL.plist
[ -f "$DIR/$NAME.env" ] || { echo "missing $DIR/$NAME.env" >&2; exit 1; }
[ -f "$DIR/gate-app.pem" ] || { echo "missing $DIR/gate-app.pem" >&2; exit 1; }
chmod 600 "$DIR/gate-app.pem"
for bin in gh jq openssl curl git; do command -v "$bin" >/dev/null || { echo "missing $bin on PATH" >&2; exit 1; }; done
path=$(for bin in gh jq openssl curl git; do dirname "$(command -v "$bin")"; done | awk '!seen[$0]++' | paste -sd: -):/usr/bin:/bin
mkdir -p "$(dirname "$PLIST")"
cat > "$PLIST" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$LABEL</string>
  <key>ProgramArguments</key><array><string>/bin/bash</string><string>$GATE</string><string>$NAME</string></array>
  <key>EnvironmentVariables</key><dict><key>PATH</key><string>$path</string></dict>
  <key>StartInterval</key><integer>60</integer>
  <key>RunAtLoad</key><true/>
  <key>StandardOutPath</key><string>$DIR/$WORKER-$NAME.out</string>
  <key>StandardErrorPath</key><string>$DIR/$WORKER-$NAME.err</string>
</dict>
</plist>
PLIST
launchctl bootout "gui/$(id -u)/$LABEL" 2>/dev/null || true
launchctl bootstrap "gui/$(id -u)" "$PLIST"
echo "installed $LABEL; log: $DIR/$WORKER-$NAME.log"
