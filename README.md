# Nova

Nova is an end-to-end encrypted (E2EE) messaging platform combined with a social network.
Web, iOS, Android, and an admin panel share one Go modular-monolith API.

The authoritative build specification is [`NOVA_BUILD_SPEC.md`](./NOVA_BUILD_SPEC.md).
Progress is tracked in [`docs/PROGRESS.md`](./docs/PROGRESS.md).

## Repository layout

| Path                  | Contents                                           |
| --------------------- | -------------------------------------------------- |
| `apps/api`            | Go API + worker (`cmd/api`, `cmd/worker`)          |
| `apps/web`            | Next.js web client (P5)                            |
| `apps/admin`          | Next.js admin app (P11)                            |
| `apps/mobile`         | Expo mobile client (P6)                            |
| `packages/crypto`     | `E2EEEngine` interface + development crypto engine |
| `packages/api-client` | Typed API client used by the clients               |
| `packages/ui-tokens`  | Design tokens (Section 12.1 of the spec)           |
| `deploy`              | Local docker-compose stack, Kubernetes, Terraform  |
| `docs`                | Progress, decisions, threat model                  |

## Prerequisites

- Go (latest stable)
- Node.js >= 22 and pnpm 12
- Docker (with Compose)
- GNU Make

## Quick start

```sh
cp .env.example .env
make up          # postgres, redis, minio, mailpit
make migrate-up  # apply database migrations
make dev-api     # run the API on :8080
```

Local service UIs:

- Mailpit: <http://localhost:8025>
- MinIO console: <http://localhost:9001> (`minioadmin` / `minioadmin`)
- Postgres: `localhost:5432` (`nova` / `nova_dev` / db `nova`)
- Redis: `localhost:6379`

## Common commands

```sh
make help       # list targets
make lint       # golangci-lint + ESLint + Prettier + tsc --noEmit
make test       # Go tests + pnpm tests
make e2e        # Playwright (P5+)
```

## Security model (short version)

- Private messages, group messages, and attachments are encrypted and decrypted on client
  devices only. The server stores ciphertext envelopes and public keys; it never has private
  keys or plaintext message content.
- Social content (profiles, public posts, comments, public stories) is stored server-side in
  plaintext according to the author's visibility settings.
- During P3–P11 the API and clients use the development-only `DevStaticEcdhEngine`
  (`NOVA_CRYPTO_ENGINE=dev-static-ecdh`). It has **no forward secrecy** and must never be
  shipped to production. Production builds refuse to start with it; P12 replaces it with an
  audited Signal-protocol engine.

See [`docs/THREAT_MODEL.md`](./docs/THREAT_MODEL.md) and [`docs/DECISIONS.md`](./docs/DECISIONS.md).
