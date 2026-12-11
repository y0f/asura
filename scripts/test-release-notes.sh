#!/usr/bin/env bash
set -euo pipefail
script="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/release-notes.sh"
CHANGELOG=$(mktemp)
export CHANGELOG
trap 'rm -f "$CHANGELOG"' EXIT
printf '# Changelog\n\n## v4.1.0\n\nNew.\n\n- One\n\n## v4.0.0\n\nOld.\n\n## v3.9.9\n' > "$CHANGELOG"

expect() {
    local got
    got=$(bash "$script" "$1")
    [[ $got == *"/$1/docs/assets/wordmark.svg"*$'\n\n'"$2" ]] || { echo "Wrong notes for $1: $got" >&2; exit 1; }
}
expect v4.1.0 $'New.\n\n- One'
expect v4.0.0 'Old.'
expect v4.1.0-rc.1 $'New.\n\n- One'

for tag in v4.1 v4.1.1 v4x0.0 v3.9.9; do
    if bash "$script" "$tag" >/dev/null 2>&1; then
        echo "Notes found for $tag" >&2; exit 1
    fi
done
echo "release notes checks passed"
