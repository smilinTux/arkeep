# Crypto inventory

`Maturity-tier:` T0, classical · `Status:` checked against the code on 2026-12-31 · `Standard:` [CRYPTOGRAPHY_STANDARD](https://github.com/smilinTux/sk-standards/blob/main/standards/CRYPTOGRAPHY_STANDARD.md)

What protects what, and where to check it. The program uses the Go standard library, `golang.org/x/crypto`, `filippo.io/age` and restic. It has no cryptography of its own.

| Surface | Algorithm | Source |
|---|---|---|
| Backup data at rest | restic: AES-256-CTR with Poly1305-AES, key from scrypt. Encrypted on the backed-up machine. | [restic design](https://restic.readthedocs.io/en/stable/100_references.html#design) |
| Stored credentials and repository passwords | AES-256-GCM, key `ARKEEP_SECRET_KEY` | `server/internal/db/encrypt.go`, [ADR 0007](adr/0007-encrypt-credentials-at-rest.md) |
| Agent to server (gRPC, port 9090) | TLS 1.2 or later with client certificates, ECDSA P-256, from the server's own CA | `server/internal/grpc/certs.go`, [ADR 0023](adr/0023-auto-pki-per-agent-mtls-and-enrollment-authenticated-with-the-agent-secret.md) |
| Browser and API (port 8080) | TLS of your reverse proxy. The server itself speaks plain HTTP. | [setup](skbackup/setup.md#1-the-server) |
| Sessions | JWT signed with RSA, RS256 | `server/internal/auth/jwt.go`, [ADR 0008](adr/0008-short-lived-jwt-and-refresh-cookie-sessions.md) |
| Passwords | Argon2id, 64 MiB, 2 passes, 2 threads | `server/internal/auth/local.go` |
| Server self-backup archive | age, to a key pair of the server | `server/internal/selfbackup/`, [ADR 0033](adr/0033-back-up-the-server-through-a-maintenance-agent-and-export-a-passphrase-encrypted-recovery-kit.md) |
| Recovery kit | age with a passphrase | `server/internal/recoverykit/` |

## What this means

- **No post-quantum protection** on any surface. The symmetric parts use 256-bit keys.
- **The server is the thing to protect.** It holds every repository password, encrypted with one key. Keep `ARKEEP_SECRET_KEY` outside the server too.
- **A backed-up machine knows its own repository password** while a backup runs. Machines that share a repository can read each other's backups. Give a machine its own destination if that matters. Separate maintenance keys stop it from deleting, not from reading.

There is no suite negotiation to report: each surface has exactly one scheme, fixed in the code named above.
