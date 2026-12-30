---
name: releasing
description: Prepares an Asura release, with its changelog, version and tag. Use when asked to release or to write release notes.
---

# Releasing

Pushing a tag publishes the release for everyone, so do it only when a maintainer asks for the release itself. Never move a tag: people may already have it.

1. Check that CI is green on `main`.
2. Give the version a `## vX.Y.Z` section in `CHANGELOG.md`, from what is under `## Unreleased`. It becomes the release notes. A prerelease such as `v4.1.0-rc.1` uses the section of `v4.1.0`.
3. If an upgrade can need action, add the version to "What changed" in `docs/upgrade.md`.
4. Except for a prerelease, put the new version in the commands of `docs/getting-started.md` and `docs/upgrade.md`, and in `.github/ISSUE_TEMPLATE/bug_report.yml`.
5. For a new major version, change the module path in `go.mod` and every import, and the versions in `scripts/test-release-tag.sh`. The tag must match `go.mod`.
6. Merge. If `docs/` changed, wait until its Pages run has succeeded, because the release notes link to the upgrade guide. Tag right after that, because the commands in the guide need the tag. Name the release commit, since `main` may have moved on: `git fetch origin && git tag vX.Y.Z <commit> && git push origin vX.Y.Z`.
7. Watch the run with `gh run watch`. If it fails for a reason outside the repository, rerun the failed jobs. Otherwise delete the draft, fix it on `main` and release the next patch version.

## Changelog

Write for someone who runs Asura and wonders whether to upgrade: what is new, then what was fixed. One short line per change, as the user notices it. No commit names, no internals.

```markdown
- A slow or rate-limited channel no longer holds up the others
```

Preview the notes with `bash scripts/release-notes.sh vX.Y.Z`. The script adds the logo.
