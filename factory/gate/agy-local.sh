#!/usr/bin/env bash
# Start a Gemini run on this machine, for when Antigravity's daily cloud time is used up.
# Runs detached in its own tmux server with a clean environment (no factory keys), in a fresh clone.
set -euo pipefail
[ $# -eq 3 ] || { echo "usage: agy-local.sh <owner/repo> <prompt-file> <log>   (prints the run id)" >&2; exit 2; }
AGY=${AGY:-$HOME/.local/bin/agy}
T=${TMUX_BIN:-/opt/homebrew/bin/tmux}
id=local-$(date +%Y%m%d-%H%M%S)-$$
work=$HOME/.factory/local/$id
mkdir -p "$work"
cp "$2" "$work/prompt"
cat > "$work/run.sh" <<EOF
cd "$work" || exit 1
kids() { local c; for c in \$(pgrep -P "\$1"); do echo "\$c"; kids "\$c"; done; }
# A run can hang on something it opened, like a game window, so the limit stops everything under it.
{ sleep ${GEMINI_LOCAL_LIMIT:-3600}
  touch "$work/capped"
  all=\$(for p in \$(pgrep -P \$\$ -f -- "$AGY"); do echo "\$p"; kids "\$p"; done)
  kill \$all; sleep 10; kill -9 \$all; } >/dev/null 2>&1 &
limit=\$!
{ gh repo clone "$1" repo -- --quiet && cd repo &&
  "$AGY" -p "\$(cat ../prompt)" --dangerously-skip-permissions --log-file "$work/agy.log"; echo "exit \$?"; } > "$3" 2>&1
if [ -e "$work/capped" ]; then echo "stopped at the time limit" >> "$3"; wait \$limit
else kill \$(kids \$limit) \$limit 2>/dev/null; fi
cd "$work" && rm -rf repo
EOF
env -i HOME="$HOME" USER="$USER" PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin" TERM=xterm-256color LANG=en_US.UTF-8 \
  "$T" -L factory-local new-session -d -s "$id" "bash $work/run.sh"
echo "$id"
