#!/usr/bin/env bash
# Prints the logo and a version's section of CHANGELOG.md. A prerelease without
# its own section uses that of the version it leads to.
set -euo pipefail

tag=${1:?usage: release-notes.sh <tag>}
changelog=${CHANGELOG:-"$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)/CHANGELOG.md"}

section() {
    awk -v heading="## $1" '
        $0 == heading { found = 1; next }
        found && /^## / { exit }
        found && (NF || started) { started = 1; print }
    ' "$changelog"
}

notes=$(section "$tag")
[[ -n $notes ]] || notes=$(section "${tag%%[-+]*}")
if [[ -z $notes ]]; then
    echo "CHANGELOG.md has no section for $tag" >&2
    exit 1
fi
cat <<EOF
<p align="center"><picture><source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/y0f/asura/$tag/docs/assets/wordmark-dark.svg"><img src="https://raw.githubusercontent.com/y0f/asura/$tag/docs/assets/wordmark.svg" alt="Asura" width="208"></picture></p>

$notes
EOF
