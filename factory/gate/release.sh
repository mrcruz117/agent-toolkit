#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
root=$(git rev-parse --show-toplevel)
[ -z "$(git -C "$root" status --porcelain -- factory/gate factory/skills/review)" ] || { echo "commit factory/gate and the review skill first" >&2; exit 1; }
commit=$(git -C "$root" rev-parse --short HEAD)
skill=$(git -C "$root" log -1 --format=%h -- factory/skills/review/SKILL.md)
version=$(date +%Y%m%d-%H%M%S)-$commit
dir=$HOME/.factory/releases/$version
mkdir -p "$dir/gate" "$dir/skills/review"
go vet ./... && go test ./...
go build -o "$dir/gate/gate" .
cp agy-remote.sh agy-local.sh archive.sh gemini-waiting.sh "$dir/gate/"
cp "$root/factory/skills/review/SKILL.md" "$dir/skills/review/"
printf 'commit=%s\nskill=%s\n' "$commit" "$skill" > "$dir/VERSION"
echo "$dir"
