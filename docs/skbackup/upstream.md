# What we added, and where it stands upstream

`Status:` current on 2027-01-01 · `Base:` Arkeep v0.14.1 plus `develop` at `0e55f7fb` · `Branch:` `sk/release-9`

Everything here is offered to Arkeep, one pull request per topic. What they merge comes back to this fork through the next upstream release, and our own copy of it goes away.

## Merged into Arkeep

| What | Pull request | Released in |
|---|---|---|
| Exclude caches, exclude if a file is present, stay on one file system | [#557](https://github.com/arkeep-io/arkeep/pull/557) | v0.14.0 |
| Upload and download limits, per agent and per policy | [#560](https://github.com/arkeep-io/arkeep/pull/560) | v0.14.0 |
| API tokens that read, operate or write | [#563](https://github.com/arkeep-io/arkeep/pull/563) | v0.14.0 |
| Separate maintenance keys, so a backed-up machine cannot delete its backups | [#564](https://github.com/arkeep-io/arkeep/pull/564) | v0.14.0 |
| Alerts when backups, retention or checks stop happening | [#566](https://github.com/arkeep-io/arkeep/pull/566) | v0.14.0 |
| Prometheus metrics per policy and destination | [#567](https://github.com/arkeep-io/arkeep/pull/567) | v0.14.0 |
| Retention for a whole imported repository, after a dry run | [#568](https://github.com/arkeep-io/arkeep/pull/568) | v0.14.0 |
| Two backups starting a new repository at the same moment no longer damage it | [#605](https://github.com/arkeep-io/arkeep/pull/605) | v0.14.1 |
| SFTP with a pinned host key | [#607](https://github.com/arkeep-io/arkeep/pull/607) | v0.14.1 |
| SQLite restore steps, asset caching, and five smaller fixes | [#603](https://github.com/arkeep-io/arkeep/pull/603), [#609](https://github.com/arkeep-io/arkeep/pull/609), [#611](https://github.com/arkeep-io/arkeep/pull/611), [#613](https://github.com/arkeep-io/arkeep/pull/613), [#615](https://github.com/arkeep-io/arkeep/pull/615), [#617](https://github.com/arkeep-io/arkeep/pull/617), [#619](https://github.com/arkeep-io/arkeep/pull/619) | v0.14.1 |
| A destination in use can no longer be deleted by accident | [#628](https://github.com/arkeep-io/arkeep/pull/628) | next |
| Canceled page loads no longer fill the error log | [#638](https://github.com/arkeep-io/arkeep/pull/638), from our #630 | next |
| A snapshot records only the sources it holds | [#632](https://github.com/arkeep-io/arkeep/pull/632) | next |
| Rolling integrity check that reads every pack over a number of runs | [#637](https://github.com/arkeep-io/arkeep/pull/637), from our #634 | next |
| One set of status colours and badges | [#636](https://github.com/arkeep-io/arkeep/pull/636) | next |

## Waiting for review

| What | Pull request | In this branch |
|---|---|---|
| S3 provider presets and advanced S3 options | [#643](https://github.com/arkeep-io/arkeep/pull/643) | yes |
| Automatic restore tests, part 1 of 3 (agent) | [#641](https://github.com/arkeep-io/arkeep/pull/641) | yes, with parts 2 and 3 (server, GUI), which follow |
| Colours that meet WCAG AA contrast | [#645](https://github.com/arkeep-io/arkeep/pull/645) | yes |
| Dates, durations and sizes formatted in one place | [#647](https://github.com/arkeep-io/arkeep/pull/647) | yes |
| `/llms.txt`, OpenAPI document, AI agent guide | [#649](https://github.com/arkeep-io/arkeep/pull/649) | yes |

## Only here so far

Each one will be offered in turn.

| Area | What |
|---|---|
| Safety | Unusual backup alarm · alert when snapshots vanish outside Arkeep · pin a snapshot · destination test |
| The server | Scheduled self-backup · passphrase-encrypted recovery kit |
| Retention | Keep-within and keep-tag rules · separate prune schedule |
| Restore | Wizard with dry run, overwrite modes, exact match and verify · file versions · compare two snapshots · browser that opens where the data is |
| Overview | Fleet health · backup calendar · activity charts · storage and deduplication · partial success shown apart from failure |
| Everyday use | Live progress · add-agent dialog · getting-started list · command palette · notification centre · job filters · tabs, sections and phone layouts |
| Windows | The agent as a Windows service, with an install script |

## How the fork stays close

- Our database changes live in `server/internal/db/migrations_sk/`, with their own numbers and their own version table (`schema_migrations_sk`). Upstream's migrations stay untouched, so an upstream release never collides with ours.
- Our capabilities and job types in `shared/proto/agent.proto` start at 100, our decision records at 0100. Before `sk/release-9` they took upstream's next free numbers. The server recognises such an older agent and translates (`server/internal/grpc/fork_agents.go`).
- Each release branch is one upstream release, or a later state of its `develop`, plus our features. We merge upstream in, never the other way around.
- Names, settings and file paths are not renamed. That would make every merge harder and help nobody.
