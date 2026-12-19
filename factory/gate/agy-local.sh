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
{ gh repo clone "$1" repo -- --quiet && cd repo &&
  "$AGY" -p "\$(cat ../prompt)" --dangerously-skip-permissions; echo "exit \$?"; } > "$3" 2>&1
cd "$work" && rm -rf repo
EOF
env -i HOME="$HOME" USER="$USER" PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin" TERM=xterm-256color LANG=en_US.UTF-8 \
  "$T" -L factory-local new-session -d -s "$id" "bash $work/run.sh"
echo "$id"
