#!/usr/bin/env bash
# Start a Gemini run on this machine, for when Antigravity's daily cloud time is used up.
# Runs detached in its own tmux server with a clean environment (no factory keys), in a fresh clone.
set -euo pipefail
[ $# -eq 3 ] || { echo "usage: agy-local.sh <owner/repo> <prompt-file> <log>   (prints the run id)" >&2; exit 2; }
AGY=${AGY:-$HOME/.local/bin/agy}
T=${TMUX_BIN:-/opt/homebrew/bin/tmux}
id=local-$(date +%Y%m%d-%H%M%S)-$$
work=$HOME/.factory/local/$id
branch=unfinished/$(basename "$3" .log)
mkdir -p "$work"
cp "$2" "$work/prompt"
cat > "$work/run.sh" <<EOF
cd "$work" || exit 1
kids() { local c; for c in \$(pgrep -P "\$1"); do echo "\$c"; kids "\$c"; done; }
# A run can hang on something it opened, like a game window, so the limit stops everything under it.
{ sleep ${GEMINI_LOCAL_LIMIT:-3600}
  touch "$work/capped"
  all=\$(for p in \$(pgrep -P \$\$ -f -- "$AGY|gh repo clone"); do echo "\$p"; kids "\$p"; done)
  kill \$all; sleep 10; kill -9 \$all; } >/dev/null 2>&1 &
limit=\$!
{ gh repo clone "$1" repo -- --quiet --filter=blob:none --reference-if-able "$HOME/.factory/catchup/$(basename "$1").git" && cd repo &&
  "$AGY" -p "\$(cat ../prompt)" --dangerously-skip-permissions --log-file "$work/agy.log"; echo "exit \$?"; } > "$3" 2>&1
save() {
  cd "$work/repo" 2>/dev/null || return 0
  rm -f .git/index.lock
  if [ -n "\$(git status --porcelain)" ]; then git add -A && git commit -q --no-verify -m "Unfinished: stopped at the time limit" || return 1; fi
  [ -n "\$(git branch -r --contains HEAD)" ] && return 0
  git push -q --no-verify origin "HEAD:refs/heads/$branch" && echo "$branch" > "$work/saved" && echo "unfinished work saved to $branch"
}
if [ -e "$work/capped" ]; then
  echo "stopped at the time limit" >> "$3"; wait \$limit
  save >> "$3" 2>&1 || { echo "could not save the unfinished work; it is in $work/repo" >> "$3"; exit 1; }
else kill \$(kids \$limit) \$limit 2>/dev/null; fi
cd "$work" && rm -rf repo
EOF
env -i HOME="$HOME" USER="$USER" PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin" TERM=xterm-256color LANG=en_US.UTF-8 \
  "$T" -L factory-local new-session -d -s "$id" "bash $work/run.sh"
echo "$id"
