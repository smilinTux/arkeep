# Operating Arkeep with an AI agent

Arkeep needs no plugin or MCP server for an AI agent to work with it. Every
Arkeep server describes its own API in two documents that any agent able to
make HTTP requests can read:

- **`/llms.txt`**, for example `https://backup.example.com/llms.txt`: a plain
  text guide in the [llms.txt](https://llmstxt.org) format. It explains how to
  authenticate, which credential each task needs, the main endpoints with
  examples, step by step recipes (add a destination, create a policy, run a
  backup and follow the job, list snapshots, restore a file), the error format
  and the safety rules an agent must follow.
- **`/api/v1/openapi.json`**: an OpenAPI 3.1 description of the same
  endpoints, for tools that generate clients or validate requests.

Both are static: they describe the API of the running version and contain no
data about your server, so they are served without authentication.

## Getting started

1. In Arkeep, open your profile (or, as an admin, Settings > API Tokens) and
   find **Use with an AI agent**. Copy the starter prompt: it already holds
   this server's address.
2. Create an API token in the API tokens section of your profile, and give it
   to the agent the way it keeps secrets (an environment variable, a secret
   store). Never paste it into a shared chat.
3. Give the agent the starter prompt. It reads `/llms.txt` and starts from
   there.

## What a token allows

An API token is read-only (see
[ADR 0027](adr/0027-read-only-api-tokens-for-programs-that-read-the-api.md)).
With it an agent can read agents, destinations, policies, jobs, job logs,
snapshots and the dashboard, which covers monitoring and reporting: "which
backups failed this week", "when did this policy last succeed", "how much
space does this destination use".

Configuring Arkeep or starting work (creating a destination or a policy,
running a backup, restoring) needs a session of an admin account, obtained by
logging in with a password. `/llms.txt` explains how. Give an agent admin
access only for the task at hand, and prefer reviewing its plan first.

## Safety

`/llms.txt` tells agents to:

- prefer the read-only token, and ask before any change;
- check which snapshots a retention rule would remove before enabling or
  tightening it, since retention cannot be undone;
- never delete a destination that policies still use, and never delete
  snapshots, policies or destinations, or restore in place, unless asked;
- never print credentials, repository passwords or tokens.

These rules are guidance for the agent, not a security boundary. The
boundary is the credential you hand it: a read-only token cannot change
anything, whatever the agent does.

## Keeping the description accurate

The files live in `server/internal/api/agentdocs/`. A test walks the server's
routes and fails when either document names an endpoint that does not exist,
so a change to the API that breaks the guide fails the build.
