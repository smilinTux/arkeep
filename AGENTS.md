# AGENTS.md (skbackup, a fork of Arkeep)

A Go server, a Go agent and a Vue GUI that run restic backups for many machines. Read [README.md](README.md) for the overview and [SOP.md](SOP.md) for operations. To operate a running server with an AI agent instead, see [docs/ai-agents.md](docs/ai-agents.md). Standard: [AGENT_INSTRUCTIONS_STANDARD](https://github.com/smilinTux/sk-standards/blob/main/standards/AGENT_INSTRUCTIONS_STANDARD.md).

## Source of truth and invariants

- The restic repositories are the data. The database is configuration and history.
- `docs/adr/` holds the decisions. Read the ones your change touches before writing code. A change that sets or reverses a rule brings a new ADR (`docs/adr/template.md`).
- Repositories stay plain restic: nothing may be needed to restore except restic and the password.
- Hooks and command sources run commands on agents and are admin only (ADR 0009).
- Credentials are encrypted at rest (`db.EncryptedString`, ADR 0007) and never returned by the API. Environment variables of a destination pass a fixed allowlist (`agent/internal/restic/env.go`).
- Delete rights stay on the maintenance agent (ADR 0031).
- Upstream's files in `server/internal/db/migrations/` are never changed here. Our schema goes in `server/internal/db/migrations_sk/`, numbered on its own.
- API: answers are `{"data": ...}`, errors `{"error": {"message", "code"}}`. Writes are admin only at the router. Token scopes are decided per route in `Authenticate` (ADR 0030).

## Commands

```bash
# install: restic and rclone for the agent, packages for the GUI
(cd agent && go run ./scripts/download_deps.go)
(cd gui && pnpm install --frozen-lockfile)
# test
for m in shared agent server; do (cd $m && go test -race -count=1 -timeout 40m ./...) || break; done
(cd gui && pnpm build && pnpm test)        # pnpm build runs vue-tsc
# lint (golangci-lint v2.14.0), pins
for m in shared agent server; do (cd $m && golangci-lint run ./...) || break; done
bash scripts/check-pins.sh
# docs gate, with a checkout of smilinTux/sk-standards next to this one
python3 ../sk-standards/scripts/docs_check.py --repo .
# server with the GUI inside; do not commit the copied files
cp -r gui/dist/. server/cmd/server/dist/ && (cd server && go build ./cmd/server)
```

`Taskfile.yml` has the same as tasks (`task run:server`, `task run:gui`, `task run:agent`). Go follows `go.work`, Node `.nvmrc`, pnpm `gui/package.json`.

## Start here

See [SOP, section 2](SOP.md#2-architecture). For the GUI: `gui/src/router/`, then the page in `gui/src/pages/`.

## Rules

- **Writing style:** no em dashes (U+2014) and no en dashes (U+2013) in anything we write: code, comments, docs, commits, PR bodies. Leave upstream's text as it is.
- **Branch and commit:** never commit to `main` or a release branch. Branch, commit as soon as a fast check passes and before any long test run, then open a PR. Conventional Commits.
- **For upstream:** branch from upstream's `develop`, one topic per branch, an issue first unless it is trivial. Nothing of this fork's docs, `deploy/skbackup/` or `migrations_sk/` goes along.
- **Attribution:** a `Co-Authored-By` trailer names the agent that did the work, or is left out.
- **Generated files:** `shared/proto/*.pb.go` comes from `agent.proto`. Regenerate with protoc 29.3 and the plugin versions in `tools/go.mod`. Screenshots in `docs/skbackup/images/` come from a demo, never from a real server.
- **Migrations:** `.up.sql` and `.down.sql`, both. SQLite and PostgreSQL must both work. SQLite runs without a surrounding transaction: see CONTRIBUTING.md for table rebuilds, and add a test for anything that moves data.
- **Go:** `uuid.NewV7()` for ids, no `gorm.Preload`, no soft delete on new models, lowercase error strings, table tests with the standard library, databases from `dbtest.New(t)`.
- **GUI:** `<script setup>`, typed code, `api<T>()` for HTTP, vee-validate `useField()` with zod, Tailwind classes only. Every text goes through `t()`, in both `en.ts` and `zh-CN.ts` (ADR 0029). Tests sit next to the component.
- **A new endpoint** also goes into `server/internal/api/agentdocs/` (`llms.txt`, `openapi.json`) when it is one they describe. The tests fail on a route that does not exist and on OpenAPI fields that differ from the handler's JSON. A new route that changes something needs a `write` token unless it is in `apiTokenOperateRoutes`.

## Privacy

Never put these in code, docs, tests, screenshots or commits: host names, IP addresses, domain names or people of a real installation, credentials, repository contents. Use `backup.example.com`, `web-01`, `db-01`. Enforced by review only.

**Weaknesses are never described in public**, not in an issue, a PR, a commit message or a branch name. See [SECURITY.md](SECURITY.md).

## Hazards

- **Losing the database copy before an upgrade:** an older version cannot open an upgraded database. Copy first.
- **A new upstream migration rebuilds a table** and drops our columns. `forkColumns` in `server/internal/db/fork_migrations.go` catches it at start. Never add a column newer than fork migration 6 to that list.
- **Numbers taken twice:** our capabilities and job types in `agent.proto` start at 100, our ADRs at 0100. Never take upstream's next free number. Older agents of this fork did: `server/internal/grpc/fork_agents.go` translates for them, keep it until none is left.
- **An agent in a container** sees the container's disk, not the host's. It refuses a local repository there on purpose.
- **Migration tests need minutes under `-race`.** Keep the 40 minute limit.

## See also

- [arkeep-io/arkeep](https://github.com/arkeep-io/arkeep): upstream, and its [CONTRIBUTING.md](CONTRIBUTING.md).
- [skstacks, skbackup role](https://github.com/smilinTux/skstacks/tree/main/v1/ansible/optional/skbackup): the storage host's own backups.
- [SK_REPO_DOC_STANDARD](https://github.com/smilinTux/sk-standards/blob/main/standards/SK_REPO_DOC_STANDARD.md), [DOCS_FRESHNESS_STANDARD](https://github.com/smilinTux/sk-standards/blob/main/standards/DOCS_FRESHNESS_STANDARD.md)
