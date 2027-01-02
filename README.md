# skbackup

**One place to see, run and restore the backups of every machine you own.** skbackup is the SKWorld build of [Arkeep](https://github.com/arkeep-io/arkeep): a central server and a small agent per machine, on top of plain [restic](https://restic.net/) and [rclone](https://rclone.org/).
**Maturity tier:** T0, classical cryptography ([inventory](docs/crypto-architecture.md)) · **Version phase:** Active · **Current branch:** `sk/release-9` · **Base:** Arkeep v0.14.1 plus upstream's `develop`
**Status:** in daily use on our own machines since December 2026 (our server runs `sk/release-7`; `sk/release-9` goes live after the full live test).

![Dashboard: fleet health, what needs attention, and the backup calendar](docs/skbackup/images/dashboard-light.png)

<sub>Every screenshot here comes from a demo with invented machines and random files.</sub>

## What it does

| Question | Where you see it |
|---|---|
| Is every machine backed up right now? | [Dashboard](docs/skbackup/features.md#1-the-dashboard): one line per machine, worst first |
| Which backup did not run at all? | [Overdue alerts](docs/skbackup/features.md#2-alerts-for-what-did-not-happen), by mail, chat, webhook or Healthchecks |
| Did something encrypt or empty my files? | [Unusual backup alarm](docs/skbackup/features.md#3-unusual-backups): retention stops until you have looked |
| Can a hacked machine delete its backups? | [Separate keys](docs/skbackup/features.md#4-keys-that-cannot-delete) and a [destination test](docs/skbackup/features.md#5-test-a-destination) that shows what a key can do |
| How do I get a file back? | [Browse, compare versions, restore](docs/skbackup/features.md#6-find-and-restore) with a preview first |
| Can I really restore it? | [Automatic restore tests](docs/skbackup/features.md#restore-tests) on a schedule |
| What if the backup server itself is gone? | [Self-backup and recovery kit](docs/skbackup/features.md#8-the-server-itself): opens every repository without Arkeep |
| Can my AI agent run it? | [Yes](docs/ai-agents.md): `/llms.txt`, an OpenAPI document and tokens that read, operate or write |

Your repositories stay normal restic repositories. Stop using skbackup tomorrow and `restic restore` still works.

## Quickstart

One server and one agent, on a Linux machine with Docker:

```bash
git clone -b sk/release-9 https://github.com/smilinTux/arkeep.git && cd arkeep
scripts/build-skbackup-images.sh .          # images skbackup:<commit>-server and -agent
```

Then follow [docs/skbackup/setup.md](docs/skbackup/setup.md): server, first agent, first destination, first backup, first restore. There are no published images of this build, you build your own. For published images and packages, use [upstream Arkeep](https://arkeep.io/docs/quickstart/).

## Honest claims

- **Encryption:** restic encrypts on the machine being backed up, so storage providers only hold ciphertext. The server holds the repository passwords, encrypted with its master key. Whoever has the server and that key can read the backups.
- **Not post-quantum.** Agent connections use classical TLS (ECDSA P-256 certificates). See the [inventory](docs/crypto-architecture.md).
- **Restore tests:** a policy can restore a random sample on a schedule and check it ([how](docs/skbackup/features.md#restore-tests)). New policies do it weekly, older ones when you turn it on. It tests a sample, not the whole backup. Built with upstream ([#503](https://github.com/arkeep-io/arkeep/issues/503)), and new here: not live on our own server yet.
- **Tested how:** unit and race tests in each Go module, GUI tests, and a 223-check run against a live server with real agents before a release goes live ([SOP, section 4](SOP.md#4-test)).

## Docs

| Document | For |
|---|---|
| [docs/skbackup/features.md](docs/skbackup/features.md) | A tour with screenshots |
| [docs/skbackup/setup.md](docs/skbackup/setup.md) | How we set it up, with files to copy, and what we learned |
| [docs/skbackup/upstream.md](docs/skbackup/upstream.md) | What we added, what Arkeep merged, what is still only here |
| [SOP.md](SOP.md) | Architecture, build, test, deploy, settings, troubleshooting |
| [docs/crypto-architecture.md](docs/crypto-architecture.md) | What is encrypted with what |
| [docs/operations/backup-recovery.md](docs/operations/backup-recovery.md) | Losing the server, and getting it back |
| [docs/ai-agents.md](docs/ai-agents.md) | Operating it with an AI agent |
| [docs/adr/](docs/adr/README.md) | Why it is built this way |
| [CHANGELOG.md](CHANGELOG.md) · [SECURITY.md](SECURITY.md) · [CONTRIBUTING.md](CONTRIBUTING.md) · [AGENTS.md](AGENTS.md) | The rest |

## Credit

Arkeep is made by [Filippo Crotti](https://github.com/arkeep-io) and its contributors, who did the hard part: the agents behind NAT, mutual TLS, scheduling, locks and restore. We offer everything we build back to them, and most of our fixes are already in the official release ([list](docs/skbackup/upstream.md)). If it helps you, [sponsor Arkeep](https://github.com/sponsors/arkeep-io).

The program, its settings and its file paths keep the name Arkeep, so its documentation at [arkeep.io/docs](https://arkeep.io/docs/) applies here too.

## Related projects / See also

- ⬆️ **Depends on:** [arkeep](https://github.com/arkeep-io/arkeep), the project this is a fork of, and [arkeep-website](https://github.com/arkeep-io/arkeep-website), its documentation.
- ↔️ **Sibling:** [skstacks, skbackup role](https://github.com/smilinTux/skstacks/tree/main/v1/ansible/optional/skbackup), ZFS snapshots and offsite copies on the storage host itself. That part keeps working when this server is down.
- ⬇️ **Used by:** [skbackup.skworld.io](https://skbackup.skworld.io), the product page ([source](https://github.com/smilinTux/skbackup-skworld-io)).
- 📐 **Standards:** [sk-standards](https://github.com/smilinTux/sk-standards): repository docs, docs freshness, backup and retention.

*License: [Apache-2.0](LICENSE), like Arkeep. Copyright 2026 Filippo Crotti and Arkeep contributors, with changes by smilinTux.*
