---
name: upgrading-asura
description: Upgrades a running Asura installation to the latest or a given release, with a backup, a check afterwards and a way back. Use when asked to upgrade, update or roll back Asura on a server.
---

# Upgrading Asura

Run these steps in order on the server, from its checkout of `y0f/asura`. A Docker installation can have none: then read the documentation from a clone in a temporary directory, and run `docker compose` where its `docker-compose.yml` is. Stop and ask when one fails.

## 1. Look

| Installation | How to tell | Version |
| --- | --- | --- |
| Linux service | `systemctl cat asura` works | `asura --version` |
| Docker | `docker compose ps asura` lists it | `docker compose exec asura ./asura --version` |

Find the database with `sudo grep -E '^ *(driver|path):' /etc/asura/config.yaml`, or the `config.yaml` next to `docker-compose.yml` for Docker. `driver: postgres` means PostgreSQL, anything else SQLite. Do not open the file, because it holds secrets.

`git status` must be clean. A local change there is the administrator's, so ask before touching it.

## 2. Read what changed

The target is the release the user named, or the latest:

```sh
git fetch --tags
version=$(curl -fsSL https://api.github.com/repos/y0f/asura/releases/latest | grep -oP '"tag_name": *"\K[^"]+')
git show "$version:docs/upgrade.md"
```

Read every section under "What changed" newer than the installed version, oldest first. Check each row against this installation, and tell the user which apply.

## 3. Back up

Follow `git show "$version:docs/backup.md"`: the database, `config.yaml` with its environment file, and the encryption key, copied without printing them. Check that the copy exists, is not empty and, for SQLite, that `sqlite3 <copy> 'PRAGMA integrity_check'` says `ok`. Keep it outside the directories that Asura writes to.

Without a good backup there is no way back: a migration cannot be undone.

## 4. Upgrade

Tell the user what will happen and get a yes: monitoring pauses until Asura is back. Note the old version.

```sh
git checkout "$version"

# Linux service with SQLite
sudo bash install.sh

# Docker, built from the checkout
VERSION="$version" docker compose up -d --build
```

- **Published Docker image** (`docker-compose.yml` names `ghcr.io/y0f/asura` and there is no checkout): leave out the commands above. Set `ASURA_VERSION` in `.env` to the version without the `v`, then `docker compose pull` and `docker compose up -d`.
- **PostgreSQL:** do not run `install.sh`, which installs a build with SQLite only. Run `make build-postgres`, replace the binary that the service starts with `asura-postgres`, and restart the service.

Leave `config.yaml` alone, except for a change from step 2 that the user agreed to.

## 5. Check

- `curl --fail http://127.0.0.1:8090/api/v1/health` answers. Use the configured port, and the `base_path` if there is one.
- The version is the new one.
- The log (`journalctl -u asura -n 100` or `docker compose logs --tail 100 asura`) has no errors, now and after a minute.
- Ask the user to sign in and confirm that monitors have fresh checks.

Then upgrade the agents one by one.

## 6. Roll back

If a check fails, show the user the log and offer to go back. A rollback loses everything since the backup, so it needs their yes: stop Asura, restore the backup as in `docs/backup.md` **without starting Asura**, which would upgrade the database again, then repeat step 4 with the old version.

## 7. Report

The old and new version, where the backup is, which changes applied, and the result of each check.
