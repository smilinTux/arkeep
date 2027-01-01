# What you get, in pictures

`Applies to:` `sk/release-8` · Every picture comes from a demo with invented machines and random files.

Contents: [1. The dashboard](#1-the-dashboard) · [2. Alerts](#2-alerts-for-what-did-not-happen) · [3. Unusual backups](#3-unusual-backups) · [4. Keys](#4-keys-that-cannot-delete) · [5. Test a destination](#5-test-a-destination) · [6. Find and restore](#6-find-and-restore) · [7. Every day](#7-every-day) · [8. The server itself](#8-the-server-itself) · [9. AI agents](#9-ai-agents-and-scripts) · [10. On a phone](#10-on-a-phone)

## 1. The dashboard

The top answers one question: is everything backed up? Machines that need you come first, with the reason and a link. Below it, every day of the last months as a square, so a gap is easy to see.

| Light | Dark |
|---|---|
| ![Dashboard, light](images/dashboard-light.png) | ![Dashboard, dark](images/dashboard-dark.png) |

A backup that reached one destination but not the other is shown as **partial**, apart from a failure: a copy exists.

## 2. Alerts for what did not happen

A failed backup tells you. A backup that never started does not: the laptop was off, the schedule was wrong, the job waited forever. The server checks every 5 minutes what should have happened by now, and tells you once when it is late and once when it is fine again. This covers backups, retention and integrity checks.

![Notification centre](images/notifications.png)

Alerts go out by mail, webhook, chat or push service. Each policy can also ping Healthchecks, and `/metrics` feeds Prometheus.

## 3. Unusual backups

Every new snapshot is compared with the last 14 of the same folders. Three things raise the alarm:

| Sign | Typical cause |
|---|---|
| 30 % or more of the files are gone | a disk was not mounted, a folder was deleted |
| The size halved | a database dump came out empty |
| Much more new data than usual | files were encrypted by malware |

The backup itself is kept. **Retention stops for that policy** until an admin has looked, so good old snapshots are not replaced by bad new ones.

![What changed in an unusual backup: every file modified, none added](images/unusual.png)

You can also **pin** a snapshot, with a note. Retention never removes it.

## 4. Keys that cannot delete

Whoever takes over a machine also gets the storage key its backups use. So a destination can have two keys. The machines get one that is enough to back up. Only one trusted machine, the maintenance agent, gets the one that may delete. It does the cleaning up and the checking.

![Destination overview with maintenance agent and retention](images/destination.png)

The server refuses to save the same key twice.

Retention can keep by count, by age or by tag, with a preview of what it would remove. Pruning has its own schedule. The **rolling check** reads a part of the data each time, so that everything was read once per cycle, and shows the date it was last read in full.

## 5. Test a destination

Press a button, and the chosen machine tries what the key can do: list, read, write, delete, and whether the bucket keeps old versions or locks objects. You see the truth instead of trusting the provider's settings page.

![Result of a destination test](images/destination-test.png)

## 6. Find and restore

Open a snapshot at the folder that was backed up, not at `/`:

![Snapshot browser](images/browse.png)

Every version of one file, across all snapshots:

![File versions](images/versions.png)

What changed between two snapshots:

![Comparison of two snapshots](images/compare.png)

The restore wizard shows what it would do before it does it, and can check the files after writing:

![Restore wizard, review step](images/restore.png)

## 7. Every day

Snapshots are grouped by policy and machine:

![Snapshots](images/snapshots.png)

Jobs can be filtered by status, type, machine, destination and day. A running job shows its progress, speed and time left:

![A job](images/job.png)

`Ctrl+K` opens a search for everything:

![Command palette](images/palette.png)

How much space a destination takes, how well deduplication works, and how fast it grows:

![Storage and deduplication](images/storage.png)

## 8. The server itself

The server knows every repository password. So it backs itself up, encrypted, to one of your destinations, and gives you a **recovery kit**: one passphrase-protected file that opens every repository with plain restic, without skbackup.

![Server backup settings](images/server-backup.png)

How to use it: [backup-recovery.md](../operations/backup-recovery.md).

## 9. AI agents and scripts

The server explains itself at `/llms.txt` and `/api/v1/openapi.json`. Give your agent a token that reads, operates or writes, and it can work without a plugin. Every change it makes is in the audit log, with the name of the token.

![API tokens and the starter prompt for an AI agent](images/ai-agent.png)

More: [ai-agents.md](../ai-agents.md).

## 10. On a phone

Lists become cards, and nothing needs sideways scrolling.

| Dashboard | Policy | Snapshots |
|---|---|---|
| ![Dashboard on a phone](images/phone-dashboard.png) | ![Policy on a phone](images/phone-policy.png) | ![Snapshots on a phone](images/phone-snapshots.png) |
