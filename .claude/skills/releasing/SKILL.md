---
name: releasing
description: Prepares an Asura release - changelog, version and tag. Use when asked to release or to write release notes.
---

# Releasing

Pushing a tag publishes the release for everyone. Do it only when a maintainer asks.

1. Check that CI is green on `main`.
2. Add a `## vX.Y.Z` section to `CHANGELOG.md`. It becomes the release notes.
3. If an upgrade can need action, add the version to "What changed" in `docs/upgrade.md`.
4. For a new major version, change the module path in `go.mod` and every import, and the version in `scripts/test-release-tag.sh`. The tag must match it.
5. Merge, then `git checkout main && git pull && git tag vX.Y.Z && git push origin vX.Y.Z`.
6. Watch the run: `gh run watch`. If it fails for a reason outside the repository, rerun the failed jobs. Otherwise delete the draft, fix it on `main` and release the next patch version. Never move a tag.

## Changelog

Write for someone who runs Asura and wonders whether to upgrade: what is new, then what was fixed. One short line per change, as the user notices it. No commit names, no internals. Anything that needs action goes in `docs/upgrade.md`.

```markdown
- A slow or rate-limited channel no longer holds up the others
```

Preview it with `bash scripts/release-notes.sh vX.Y.Z`. The script adds the logo.
