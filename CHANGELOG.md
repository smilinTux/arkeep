# Changelog

What this fork adds to Arkeep, release by release. Arkeep's own changes are in its [releases](https://github.com/arkeep-io/arkeep/releases). Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Versions are upstream's [SemVer](https://semver.org/) plus our commit, each on its own branch `sk/release-N`.

Work that upstream has merged is listed in [docs/skbackup/upstream.md](docs/skbackup/upstream.md).

## [Unreleased]

### Added
- Documentation of this fork: README, SOP, features with screenshots, setup guide, upstream status, crypto inventory.
- `deploy/skbackup/`: Swarm stack, settings example, read-only agent unit, `sqlite-stream`.
- `scripts/build-skbackup-images.sh` and a docs gate in CI.

## [0.14.1+develop.0e55f7fb] - 2027-01-01 (`sk/release-9`)

Based on Arkeep v0.14.1 plus upstream's `develop` up to `0e55f7fb`. Not live on our own server yet.

### Added
- Automatic restore tests. On a schedule, the agent restores a random sample of a policy's newest snapshots to a temporary folder, reads it back and deletes it. The result is on the dashboard, the policy and the job page, and a failed or incomplete test sends an alert. New policies start with a weekly test, existing ones stay off.
- The AI agent documents describe every field of the routes they cover. A test compares them with the code.

### Changed
- Upstream's reviewed versions replace ours: rolling check, delete guard, snapshot sources, status colours, provider presets, date and size formats, AI agent guide. The coverage of a rolling check starts over when the repository is replaced.
- Our own numbers in the agent protocol now start at 100, and our decision records at 0100, so that upstream's next ones never collide with ours. The server still understands agents of `sk/release` to `sk/release-8`. It offers them no restore tests until they are updated.
- **Update the server first, then the agents.** Copy the database before: older versions cannot open it afterwards.

### Fixed
- "60m ago" and "24h ago" are now "1h ago" and "1d ago".
- Colours, borders and focus rings meet WCAG AA contrast on our own pages too.

## [0.14.1+sk9333258] - 2026-12-29 (`sk/release-8`)

Based on Arkeep v0.14.1. Not live on our own server yet.

### Added
- Alarm for an unusual backup: files missing, size dropped, or mostly new data. Retention waits until an admin has looked.
- Pin a snapshot with a note, so that retention never removes it.
- The dashboard says when a failing policy is being backed up again.

### Fixed
- A snapshot records only the sources it holds.
- Canceled page loads are no longer logged as errors.

## [0.14.0+sk5ec1e7a] - 2026-12-28 (`sk/release-7`)

Based on Arkeep v0.14.0, which contains the first seven features we sent upstream.

### Added
- A warning when integrity checks are on without a schedule.

### Changed
- Our database changes moved to their own folder and version table. The first start converts an older database. **Copy the database first: older versions cannot open it afterwards.**

### Fixed
- Progress of a server self-backup is shown to admins only.

## [0.13.2+skddd7265] - 2026-12-04 (`sk/release-6`)

### Fixed
- Restoring the server on PostgreSQL from the recovery kit.
- Server backup jobs are hidden from everyone but admins.

## [0.13.2+sk225910e] - 2026-12-04 (`sk/release-5`)

### Added
- Scheduled, encrypted backup of the server itself, and a passphrase-encrypted recovery kit.

## [0.13.2+sk64bccd4] - 2026-12-04 (`sk/release-4`)

### Added
- The agent as a Windows service.
- Upload estimate of a throttled backup while it still reads.

## [0.13.2+sk407cc8a] - 2026-12-03 (`sk/release-3`)

### Added
- `/llms.txt`, an OpenAPI document and a guide for AI agents.
- Overdue retention and checks in fleet health.

### Fixed
- SFTP and rclone destinations on Windows agents.
- Several backups starting one new repository at the same time.

## [0.13.2+skdb4bc7a] - 2026-12-03 (`sk/release-2`)

### Added
- Error messages listed at the top of a form.

### Fixed
- Overdue limits, partial results and live logs on the dashboard and job page.

## [0.13.2+sk7cf6311] - 2026-12-03 (`sk/release`)

### Added
- Fleet health, backup calendar, activity charts and a getting-started list on the dashboard.
- Restore wizard with a dry run, file versions, and a comparison of two snapshots.
- Storage and deduplication figures, snapshot groups with a timeline, job filters, live progress.
- Add-agent dialog, command palette, notification centre, toasts, tabs, and phone layouts.

## [0.13.2+sk11aa439] - 2026-12-03 (`sk/develop`)

### Added
- Overdue alerts, separate maintenance keys, upload limits, scoped API tokens, retention for imported snapshots, metrics per policy.
- Destination test, S3 provider presets, rolling integrity check, alert for vanished snapshots, keep-within and keep-tag rules, separate prune schedule.

[Unreleased]: https://github.com/smilinTux/arkeep/tree/sk/release-9
[0.14.1+develop.0e55f7fb]: https://github.com/smilinTux/arkeep/tree/sk/release-9
[0.14.1+sk9333258]: https://github.com/smilinTux/arkeep/commit/93332586
[0.14.0+sk5ec1e7a]: https://github.com/smilinTux/arkeep/tree/sk/release-7
[0.13.2+skddd7265]: https://github.com/smilinTux/arkeep/tree/sk/release-6
[0.13.2+sk225910e]: https://github.com/smilinTux/arkeep/tree/sk/release-5
[0.13.2+sk64bccd4]: https://github.com/smilinTux/arkeep/tree/sk/release-4
[0.13.2+sk407cc8a]: https://github.com/smilinTux/arkeep/tree/sk/release-3
[0.13.2+skdb4bc7a]: https://github.com/smilinTux/arkeep/tree/sk/release-2
[0.13.2+sk7cf6311]: https://github.com/smilinTux/arkeep/tree/sk/release
[0.13.2+sk11aa439]: https://github.com/smilinTux/arkeep/tree/sk/develop
