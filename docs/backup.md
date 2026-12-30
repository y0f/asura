---
title: "Backup and restore"
description: "Back up and restore Asura safely. Preserve the database, configuration and encryption key, and understand configuration export limits."
permalink: "/backup.html"
---

<span id="backup-restore"></span>

# Backup and restore {#backup-and-restore}

<span id="best-practices"></span>

Back up three things:

1. **The database**, which holds monitors, history and everything else you see in Asura.
2. **`config.yaml`** and the environment or `.env` file it uses.
3. **The encryption key**, kept apart from the database. Without it, stored credentials cannot be recovered.

Note the Asura version too: restore with the same one.

A backup holds private data, such as monitor addresses and subscribers, and without an encryption key also passwords. Keep other users from reading it.

## Back up SQLite {#back-up-the-database-and-configuration}

Use SQLite's own backup, which is safe while Asura runs. On a Linux service, with `sqlite3` installed:

```sh
sudo install -d -m 700 /backup
sudo sqlite3 /var/lib/asura/asura.db ".backup '/backup/asura.db'"
```

In Docker, stop Asura and copy the volume:

```sh
docker compose stop asura
docker compose cp asura:/app/data/. ./asura-backup
docker compose start asura
```

Do not copy the database file itself while Asura runs. Recent changes are in a second file next to it.
{: .warning}

## Back up PostgreSQL {#postgresql-backups}

Use your usual PostgreSQL backups, or `pg_dump`:

```sh
umask 077    # only you can read the dump
pg_dump --dbname=service=asura --format=custom --file=/backup/asura.dump
```

To restore, stop Asura and load the dump into an empty database as its owner:

```sh
pg_restore --dbname=service=asura-restore --single-transaction --no-owner --no-privileges /backup/asura.dump
```

`service=` names an entry in a [connection service file](https://www.postgresql.org/docs/current/libpq-pgservice.html), which keeps the password off the command line.

## Restore {#verify-and-restore}

1. Stop Asura.
2. Move the old database out of the way, with the `-wal` and `-shm` files next to it.
3. Put the backup, `config.yaml` and the encryption key in place. The database must belong to Asura's user.
4. Start the version of Asura that made the backup.

On a Linux service:

```sh
sudo systemctl stop asura
sudo sh -c 'mkdir -p /var/lib/asura/old && mv /var/lib/asura/asura.db* /var/lib/asura/old/'
sudo install -o asura -g asura -m 600 /backup/asura.db /var/lib/asura/asura.db
sudo systemctl start asura    # only if this version made the backup
```

In Docker, this replaces the current database:

```sh
docker compose stop asura
docker compose run --rm --no-deps --user root --entrypoint sh -v ./asura-backup:/backup:ro asura \
  -c 'rm -f data/asura.db* && install -o asura -g asura -m 600 /backup/asura.db data/asura.db'
docker compose start asura    # only if this version made the backup
```

Alerts that were waiting when the backup was made, and are less than a day old, are sent after a restore.

Practise a restore before you need one, on a machine that cannot reach your services: a restored copy runs checks and sends real alerts.
{: .warning}

<span id="export"></span>

## Move a configuration {#json-configuration-export}

**Settings** can export your configuration to a file and import it elsewhere. **It is not a backup:** it has no history.

| Included | Left out |
| --- | --- |
| Monitors, groups, tags, channels, proxies | Check history, incidents, the audit log |
| Escalation policies, on-call rotations, maintenance windows | Status page subscribers |
| Status pages | API keys, roles and the rest of `config.yaml` |
| | Agents and heartbeat ping tokens |

Exporting and importing need a [super administrator](access-control.html#privileged-configuration-and-credentials).

An export contains passwords and tokens.
{: .warning}

A redacted export leaves them out. It is for sharing and cannot be imported. Read through it before you share it, because names and descriptions stay in.

<span id="import"></span>

### Import {#json-configuration-import}

| Mode | Does |
| --- | --- |
| Merge | Adds what is missing. Anything with the same name, or the same slug for a status page, is left as it is. Two things of one kind must not share a name |
| Replace | **Deletes** the current configuration, with its history and subscribers, then adds the file. Back up first |

If anything fails, nothing changes.

<span id="heartbeat-enrollment"></span><span id="agent-references"></span>

Afterwards:

- Give your jobs the new heartbeat URLs, which are shown once.
- Check which agents run each monitor. An agent is matched by name, so create agents with the same names before importing.

[The API](api-guide.html#export-import) can do this from a script.
